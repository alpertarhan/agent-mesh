package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const maxRemotePath = 107

// Only plain path components: neither sh quoting nor OpenSSH's -L grammar
// (including colons, brackets and backslash escapes) can change the path.
var plainPath = regexp.MustCompile(`^/[A-Za-z0-9_./+-]+$`)

func validRemotePath(p string) bool {
	return len(p) <= maxRemotePath && plainPath.MatchString(p) && path.Clean(p) == p
}

func parsePreflight(out []byte) (string, error) {
	p, ok := strings.CutSuffix(string(out), "\n")
	if !ok || !validRemotePath(p) {
		return "", errors.New("expected one clean absolute socket path from remote agm preflight")
	}
	return p, nil
}

func sshOptions() []string {
	return []string{
		"-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes",
		"-o", "ConnectTimeout=10", "-o", "ConnectionAttempts=1",
		"-o", "ClearAllForwardings=yes",
		"-o", "ForwardAgent=no", "-o", "ForwardX11=no",
		"-o", "ForkAfterAuthentication=no", "-o", "PermitLocalCommand=no", "-o", "Tunnel=no",
	}
}

func preflightArgs(c config) ([]string, error) {
	// OpenSSH passes a single command to the remote login shell. Only a
	// validated override can enter that command, as a positional argument.
	command := `sh -c 'set -eu
sock=${1:-${AGM_SOCKET:-$HOME/.agent-mesh/agm.sock}}
case "$sock" in
  /*) ;;
  *) sock="$PWD/${sock#./}" ;;
esac
AGM_SOCKET="$sock" agm list >/dev/null
printf "%s\n" "$sock"' agm-bridge`
	if c.RemoteSocket != "" {
		if !validRemotePath(c.RemoteSocket) {
			return nil, errors.New("invalid remote socket path")
		}
		command += " '" + c.RemoteSocket + "'"
	}
	return append(sshOptions(), "-o", "ControlMaster=no", "-o", "ControlPath=none", c.Target, command), nil
}

func preflight(ctx context.Context, c config) (string, error) {
	args, err := preflightArgs(c)
	if err != nil {
		return "", err
	}
	data, err := sshOutput(ctx, c.sshBin, args, maxRemotePath+1)
	if err != nil {
		return "", fmt.Errorf("ssh preflight: %w", err)
	}
	return parsePreflight(data)
}

func sshOutput(ctx context.Context, bin string, args []string, limit int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(out, int64(limit)+1))
	if len(data) > limit {
		err = errors.New("ssh output too long")
	}
	if err != nil {
		cancel()
	}
	return data, errors.Join(err, cmd.Wait())
}

// Clear the alias's forwards in the actual master. A command-line -L
// would be cleared too, so request it later through the private mux.
func masterArgs(target, control string) []string {
	return append(sshOptions(), "-N", "-o", "ControlMaster=yes", "-o", "ControlPath="+control,
		"-o", "ControlPersist=no", "-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
		"-o", "StreamLocalBindUnlink=no", "-o", "StreamLocalBindMask=0177", target)
}

func controlArgs(target, control string, request ...string) []string {
	args := []string{"-F", "/dev/null", "-o", "ControlPath=" + control, "-O"}
	args = append(args, request...)
	return append(args, target)
}

func waitSocket(ctx context.Context, socket string, ready func() error) error {
	for {
		err := checkSocket(socket)
		if err == nil {
			if ready == nil || ready() == nil {
				return nil
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait for %s: %w", socket, context.Cause(ctx))
		case <-time.After(25 * time.Millisecond):
		}
	}
}

func openForward(ctx context.Context, c config, control, listener string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := waitSocket(ctx, control, func() error {
		args := controlArgs(c.Target, control, "check")
		return exec.CommandContext(ctx, c.sshBin, args...).Run()
	}); err != nil {
		return err
	}
	args := controlArgs(c.Target, control, "forward", "-L", listener+":"+c.RemoteSocket)
	cmd := exec.CommandContext(ctx, c.sshBin, args...)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("ssh -O forward: %w", err)
	}
	if err := waitSocket(ctx, listener, nil); err != nil {
		return err
	}
	if err := os.Remove(control); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func tunnel(ctx context.Context, c config, s *store) (bool, error) {
	if err := trustedComponents("/tmp", false); err != nil {
		return false, err
	}
	dir, err := os.MkdirTemp("/tmp", "agm-")
	if err != nil {
		return false, err
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			log.Printf("remove tunnel directory: %v", err)
		}
	}()
	if err := trustedDir(dir, false); err != nil {
		return false, err
	}
	control := filepath.Join(dir, "ctl.sock")
	listener := filepath.Join(dir, "remote.sock")
	c.RemoteSocket = s.Endpoints.RemoteSocket
	args := masterArgs(c.Target, control)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	cmd := exec.CommandContext(ctx, c.sshBin, args...)
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		return false, err
	}
	done := make(chan struct{})
	go func() {
		err := cmd.Wait()
		if err == nil {
			err = errors.New("ssh tunnel closed")
		}
		cancel(fmt.Errorf("ssh: %w", err))
		close(done)
	}()
	defer func() { cancel(nil); <-done }()
	if err := openForward(ctx, c, control, listener); err != nil {
		return false, err
	}
	// runSession probes both control connections before touching any proxies.
	healthy, err := runSession(ctx, s, listener, c.poll)
	if ctx.Err() != nil {
		return healthy, context.Cause(ctx)
	}
	return healthy, err
}

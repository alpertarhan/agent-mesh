// Command agm-bridge connects two local agm daemons through OpenSSH.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

var version = "dev"

type config struct {
	endpoints
	dir, sshBin string
	poll        time.Duration
	showVersion bool
}

var labelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,14}[a-z0-9])?$`)

func hostLabel(host string) string {
	short, _, _ := strings.Cut(host, ".")
	short = regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(short), "-")
	short = strings.Trim(short, "-")
	return strings.TrimRight(short[:min(len(short), 16)], "-")
}

func parseConfig(args []string) (config, error) {
	var c config
	host, _ := os.Hostname()
	home, err := os.UserHomeDir()
	if err != nil {
		return c, err
	}
	sock := os.Getenv("AGM_SOCKET")
	if sock == "" {
		sock = filepath.Join(home, ".agent-mesh", "agm.sock")
	}
	fs := flag.NewFlagSet("agm-bridge", flag.ContinueOnError)
	fs.Usage = func() {
		_, _ = fmt.Fprintln(fs.Output(), "Usage: agm-bridge [flags] <remote-label> <ssh-target>")
		fs.PrintDefaults()
	}
	fs.StringVar(&c.LocalLabel, "local-label", hostLabel(host), "local machine label")
	fs.StringVar(&c.LocalSocket, "local-socket", sock, "local agm socket")
	fs.StringVar(&c.RemoteSocket, "remote-socket", "",
		"absolute remote agm socket (default: remote AGM_SOCKET or ~/.agent-mesh/agm.sock)")
	fs.StringVar(&c.dir, "state-dir", "", "private state directory (default: ~/.agent-mesh-bridge/<remote-label>)")
	fs.DurationVar(&c.poll, "poll", time.Second, "pause between cycles")
	fs.StringVar(&c.sshBin, "ssh-bin", "ssh", "OpenSSH executable")
	fs.BoolVar(&c.showVersion, "version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	if c.showVersion {
		return c, nil
	}
	if fs.NArg() != 2 {
		fs.Usage()
		return c, errors.New("expected remote label and SSH target")
	}
	c.RemoteLabel, c.Target = fs.Arg(0), fs.Arg(1)
	if !labelPattern.MatchString(c.LocalLabel) || !labelPattern.MatchString(c.RemoteLabel) || c.LocalLabel == c.RemoteLabel {
		return c, errors.New("choose distinct lowercase DNS labels of 1 to 16 characters")
	}
	if c.Target == "" || strings.HasPrefix(c.Target, "-") || !utf8.ValidString(c.Target) ||
		strings.ContainsFunc(c.Target, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return c, errors.New("expected one SSH target without options, spaces or controls")
	}
	// The target is part of the persistent endpoint identity.
	if user, _, ok := strings.Cut(strings.TrimPrefix(c.Target, "ssh://"), "@"); ok && strings.Contains(user, ":") {
		return c, errors.New("do not embed credentials in the SSH target")
	}
	if c.RemoteSocket != "" && !validRemotePath(c.RemoteSocket) {
		return c, errors.New("invalid remote socket path")
	}
	if c.poll <= 0 || c.sshBin == "" || c.LocalSocket == "" {
		return c, errors.New("poll must be positive and ssh-bin and local-socket nonempty")
	}
	if c.dir == "" {
		c.dir = filepath.Join(home, ".agent-mesh-bridge", c.RemoteLabel)
	}
	c.LocalSocket, err = filepath.Abs(c.LocalSocket)
	if err != nil {
		return c, err
	}
	c.dir, err = filepath.Abs(c.dir)
	return c, err
}

// For teardown only. Writes, syncs and the journal close are checked by their callers.
func closeResource(c io.Closer) {
	if err := c.Close(); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, os.ErrClosed) {
		log.Printf("close: %v", err)
	}
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("agm-bridge: ")
	c, err := parseConfig(os.Args[1:])
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	if c.showVersion {
		fmt.Println(version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	err = supervise(ctx, c)
	stop()
	if err != nil {
		log.Fatal(err)
	}
}

func ensureLocal(ctx context.Context, sock string) error {
	try := func() error {
		if err := trustedDir(filepath.Dir(sock), false); err != nil {
			return err
		}
		if err := checkSocket(sock); err != nil {
			return err
		}
		c, err := dial(sock)
		if err != nil {
			return err
		}
		defer closeResource(c)
		return c.probe()
	}
	err := try()
	if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED) {
		return err
	}
	if errors.Is(err, os.ErrNotExist) {
		if err := trustedDir(filepath.Dir(sock), true); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "agm", "list")
	cmd.Env = append(os.Environ(), "AGM_SOCKET="+sock)
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("agm list: %w", err)
	}
	for range 40 {
		err = try()
		if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, syscall.ECONNREFUSED) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(25 * time.Millisecond):
		}
	}
	return err
}

func supervise(ctx context.Context, c config) error {
	lock, err := lockDir(c.dir)
	if err != nil {
		return err
	}
	defer closeResource(lock)
	// Reject known mismatches before starting a daemon or contacting a host.
	// openStore checks again with the socket resolved by the remote shell.
	if _, err := readState(c.dir, c.endpoints); err != nil {
		return err
	}
	backoff := time.Second
	for ctx.Err() == nil {
		ep := c.endpoints
		healthy := false
		err = ensureLocal(ctx, c.LocalSocket)
		if err == nil {
			ep.RemoteSocket, err = preflight(ctx, c)
		}
		if err == nil {
			s, storeErr := openStore(c.dir, ep)
			if storeErr != nil {
				return storeErr
			}
			healthy, err = tunnel(ctx, c, s)
			if closeErr := s.journal.Close(); closeErr != nil {
				return closeErr
			}
		}
		if ctx.Err() != nil {
			break
		}
		if isRPC(err, 5) {
			return err
		}
		if healthy {
			backoff = time.Second
		}
		log.Printf("%v; retrying in %s", err, backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(2*backoff, time.Minute)
	}
	return nil
}

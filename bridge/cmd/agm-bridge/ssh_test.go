package main

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestConfig(t *testing.T) {
	t.Setenv("AGM_SOCKET", "local.sock")
	parse := func(label, target string) (config, error) {
		return parseConfig([]string{"--local-label", "home", "--", label, target})
	}
	if vc, err := parseConfig([]string{"--version"}); err != nil || !vc.showVersion {
		t.Fatalf("version flag: %+v, %v", vc, err)
	}
	c, err := parse("work-2", "user@machine")
	check(t, err)
	sock, err := filepath.Abs("local.sock")
	check(t, err)
	if c.LocalSocket != sock || c.sshBin != "ssh" || c.poll != time.Second || filepath.Base(c.dir) != "work-2" {
		t.Fatal(c)
	}
	if got := hostLabel("My_Big.Machine"); got != "my-big" {
		t.Fatal(got)
	}
	for _, label := range []string{"", "home", "a/b", "a-", "-a", "A", "a.b", strings.Repeat("x", 17)} {
		if _, err := parse(label, "host"); err == nil {
			t.Fatalf("accepted label %q", label)
		}
	}
	for _, target := range []string{"", "-oProxyCommand=id", "u@foo bar",
		"user:secret@host", "ssh://user:secret@host", "host\nx", "h\u2002x", "h\x00x"} {
		if _, err := parse("work", target); err == nil {
			t.Fatalf("accepted target %q", target)
		}
	}
}

func TestSSHArgumentsAndOutput(t *testing.T) {
	const socket = "/home/test/.agent-mesh/agm.sock"
	got, err := parsePreflight([]byte(socket + "\n"))
	check(t, err)
	if got != socket {
		t.Fatal(got)
	}
	for _, s := range []string{
		"", "/", "relative", "/a/../b", "/a//b", "/a/.", "/a:b", "/a\\b", "/a[b]", "/a'b",
		"/a\"b", "/a b", "/a\r", "/a\n/b", "/a\x00", "/$(cmd)", "/a;cmd", "/" + strings.Repeat("x", 107),
	} {
		if _, err := parsePreflight([]byte(s + "\n")); err == nil {
			t.Fatalf("accepted %q", s)
		}
		if s != "" {
			if _, err := preflightArgs(config{endpoints: endpoints{RemoteSocket: s}}); err == nil {
				t.Fatalf("accepted override %q", s)
			}
		}
	}
	if _, err := parsePreflight([]byte(socket)); err == nil {
		t.Fatal("accepted missing newline")
	}
	c := config{endpoints: endpoints{Target: "user@host", RemoteSocket: socket}}
	args, err := preflightArgs(c)
	check(t, err)
	const control = "/tmp/private/ctl.sock"
	const listener = "/tmp/private/remote.sock"
	master := masterArgs(c.Target, control)
	for _, argv := range [][]string{args, master} {
		for _, opt := range []string{"BatchMode=yes", "StrictHostKeyChecking=yes", "ClearAllForwardings=yes",
			"ConnectionAttempts=1", "ConnectTimeout=10", "ForwardAgent=no", "ForwardX11=no",
			"ForkAfterAuthentication=no", "PermitLocalCommand=no", "Tunnel=no"} {
			if !slices.Contains(argv, opt) {
				t.Fatalf("missing %s in %v", opt, argv)
			}
		}
		for _, flag := range []string{"-L", "-R", "-D", "-G", "-F"} {
			if slices.Contains(argv, flag) {
				t.Fatalf("unexpected %s in %v", flag, argv)
			}
		}
	}
	if args[len(args)-2] != c.Target || !strings.HasPrefix(args[len(args)-1], "sh -c '") ||
		!slices.Contains(args, "ControlMaster=no") || !slices.Contains(args, "ControlPath=none") {
		t.Fatalf("preflight: %v", args)
	}
	for _, opt := range []string{"-N", "ControlMaster=yes", "ControlPath=" + control, "ControlPersist=no",
		"ServerAliveInterval=15", "ServerAliveCountMax=3", "StreamLocalBindUnlink=no", "StreamLocalBindMask=0177"} {
		if !slices.Contains(master, opt) {
			t.Fatalf("missing %s in %v", opt, master)
		}
	}
	if master[len(master)-1] != c.Target || slices.Contains(master, "ControlMaster=no") ||
		slices.Contains(master, "ControlPath=none") {
		t.Fatalf("master: %v", master)
	}
	want := []string{"-F", "/dev/null", "-o", "ControlPath=" + control, "-O"}
	if got := controlArgs(c.Target, control, "check"); !slices.Equal(got, append(want, "check", c.Target)) {
		t.Fatalf("check: %v", got)
	}
	spec := listener + ":" + socket
	forward := controlArgs(c.Target, control, "forward", "-L", spec)
	if !slices.Equal(forward, append(want, "forward", "-L", spec, c.Target)) {
		t.Fatalf("forward: %v", forward)
	}
}

func TestTunnelRequestsForwardThenUnlinksControl(t *testing.T) {
	p := newPair(t)
	root := filepath.Dir(p.dir)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	ctl, err := net.Listen("unix", filepath.Join(root, "control"))
	check(t, err)
	defer closeResource(ctl)
	t.Setenv("ROOT", root)
	t.Setenv("REMOTE", p.ep.RemoteSocket)
	// Move real Unix sockets into the private directory in lieu of OpenSSH.
	// Fail the first check to simulate a control socket not yet answering.
	stub := `#!/bin/sh
set -eu
if [ "$1" = -F ]; then
  [ "$2" = /dev/null ] && [ "$5" = -O ] || exit 2
  [ -S "${4#ControlPath=}" ]
  if [ "$6" = check ]; then
    if [ ! -e "$ROOT/retry" ]; then touch "$ROOT/retry"; exit 1; fi
    touch "$ROOT/checked"
  else
    [ "$6" = forward ] && [ "$7" = -L ] && [ -f "$ROOT/checked" ] || exit 3
    [ "${8#*:}" = "$REMOTE" ]
    mv "$REMOTE" "${8%%:*}"
  fi
  exit 0
fi
for arg do
  case "$arg" in
    -G|-L) exit 4 ;;
    ControlPath=*) ctl=${arg#ControlPath=} ;;
  esac
done
echo "$ctl" > "$ROOT/master"
mv "$ROOT/control" "$ctl"
exec sleep 30
`
	c := config{endpoints: p.ep, sshBin: filepath.Join(root, "ssh"), poll: 10 * time.Millisecond}
	check(t, os.WriteFile(c.sshBin, []byte(stub), 0700))
	s, err := openStore(p.dir, p.ep)
	check(t, err)
	defer closeResource(s.journal)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := tunnel(ctx, c, s)
		done <- err
	}()
	defer func() {
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("tunnel: %v", err)
		}
	}()
	proxy(t, a, "right-bob")
	marker, err := os.ReadFile(filepath.Join(root, "master"))
	check(t, err)
	if _, err := os.Lstat(strings.TrimSpace(string(marker))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("control socket still reachable during relay")
	}
	send(t, a, sendParams{To: "right-bob", Body: "through tunnel"})
	if m := receive(t, b); m.Body != "through tunnel" {
		t.Fatal(m)
	}
}

func TestPreflightStartsRemoteDaemon(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("HOME", "/home/user")
	t.Setenv("AGM_SOCKET", "")
	// Stand in for SSH's remote login shell; never contact a real host.
	ssh := filepath.Join(bin, "ssh")
	check(t, os.WriteFile(ssh, []byte("#!/bin/sh\nfor cmd do :; done\nexec sh -c \"$cmd\"\n"), 0700))
	agm := []byte("#!/bin/sh\n[ \"$1\" = list ] && [ \"$AGM_SOCKET\" = \"$WANT\" ] || exit 7\necho ignored\n")
	check(t, os.WriteFile(filepath.Join(bin, "agm"), agm, 0700))
	c := config{sshBin: ssh, endpoints: endpoints{Target: "host"}}
	for _, want := range []string{"/home/user/.agent-mesh/agm.sock", "/other/user.sock", "/explicit.sock"} {
		t.Setenv("WANT", want)
		got, err := preflight(t.Context(), c)
		check(t, err)
		if got != want {
			t.Fatalf("preflight: %q, want %q", got, want)
		}
		if os.Getenv("AGM_SOCKET") != "" {
			c.RemoteSocket = "/explicit.sock"
		}
		t.Setenv("AGM_SOCKET", "/other/user.sock")
	}
}

//go:build !windows

package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

// testBin stands for the installed binary in rendered files.
const testBin = "/opt/agm"

// tempRoot keeps socket paths short: macOS allows about 104 bytes.
const tempRoot = "/tmp"

// processGroup is the group a detached daemon leads: setsid makes it a group leader.
func processGroup() int {
	g, _ := syscall.Getpgid(0)
	return g
}

func TestDaemonStopsOnSignal(t *testing.T) {
	caught := make(chan os.Signal, 64) // a signal sent before the daemon listens must not kill the test
	signal.Notify(caught, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(caught)
	for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGINT} {
		t.Setenv("AGM_SOCKET", filepath.Join(socketDir(t), "agm.sock"))
		done := make(chan error, 1)
		go func() { done <- runCLI("", []string{"daemon"}, io.Discard) }()
		for stop := time.After(5 * time.Second); ; {
			requireOK(t, syscall.Kill(os.Getpid(), sig))
			select {
			case err := <-done:
				requireOK(t, err)
			case <-stop:
				t.Fatalf("the daemon kept running after %v", sig)
			case <-time.After(20 * time.Millisecond):
				continue
			}
			break
		}
	}
}

// Waiters run as processes of their own: a record lock never blocks the process that holds it.
func TestInboxWait(t *testing.T) {
	dir := socketDir(t)
	sock := filepath.Join(dir, "s")
	t.Setenv("AGM_SOCKET", sock)
	d, err := mesh.Start(sock, dir)
	requireOK(t, err)
	defer d.Close()
	c, err := dialMesh(time.Now().Add(30 * time.Second)) // the race detector slows the waiters
	requireOK(t, err)
	defer c.Close()
	for _, name := range []string{"receiver", "peer"} {
		requireOK(t, c.call("hello", helloParams{Protocol: 3, Session: name, Harness: "pi", Name: name}, nil))
	}
	bin, err := os.Executable()
	requireOK(t, err)
	waiter := func(session string) func() string {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		t.Cleanup(cancel)
		cmd := exec.CommandContext(ctx, bin, "-as", session, "inbox", "--wait")
		cmd.Env = append(os.Environ(), "AGM_TEST_CLI="+filepath.Join(dir, "pid"))
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		requireOK(t, cmd.Start())
		return func() string { _ = cmd.Wait(); return out.String() }
	}
	lock, err := os.OpenFile(filepath.Join(dir, "wait.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	requireOK(t, err)
	defer lock.Close()
	held := func() { // a waiter holds the session's lock
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			probe := syscall.Flock_t{Type: syscall.F_WRLCK} // the whole file: only receiver's waiters lock it here
			requireOK(t, syscall.FcntlFlock(lock.Fd(), syscall.F_GETLK, &probe))
			if probe.Type != syscall.F_UNLCK {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("no waiter took the lock")
			}
		}
	}
	first := waiter("receiver")
	held()
	second := waiter("receiver") // queues behind the first instead of ending it
	other := waiter("peer")      // another session does not queue behind them
	requireOK(t, c.call("send", map[string]string{"to": "peer", "body": "mine"}, nil))
	if out := other(); !strings.Contains(out, "from peer:\n  mine\n") {
		t.Fatalf("another session's waiter: %q", out)
	}
	requireOK(t, c.call("send", map[string]string{"to": "receiver", "body": "one"}, nil))
	if out := first(); !strings.Contains(out, "from peer:\n  one\n") || !strings.HasSuffix(out, " inbox --wait as a background command now and keep it running; it ends when mail arrives, which wakes you, so start it again after you read its output.\n") {
		t.Fatalf("first waiter: %q", out)
	}
	held()
	requireOK(t, c.call("send", map[string]string{"to": "receiver", "body": "two"}, nil))
	if out := second(); !strings.Contains(out, "from peer:\n  two\n") {
		t.Fatalf("second waiter: %q", out)
	}
	third := waiter("receiver")
	held()
	requireOK(t, c.call("hello", helloParams{Protocol: 3, Session: "receiver"}, nil))
	requireOK(t, c.call("bye", nil, nil))
	if out := third(); out != "agm: stopped waiting: this session is offline; do not start inbox --wait again.\n" {
		t.Fatalf("waiter of an offline session: %q", out)
	}
	var out strings.Builder
	if err := runCLI("receiver", []string{"inbox"}, &out); err != nil || out.Len() != 0 {
		t.Fatalf("waited mail was not acked: %q, %v", out.String(), err)
	}

	// An expired wait starts the next one.
	client, server := net.Pipe()
	go func() {
		defer server.Close()
		r := bufio.NewReader(server)
		for i, reply := range []string{`{"messages":[]}`, `{"messages":[{"id":"m","from":"peer","body":"late"}]}`, `{}`} {
			if _, err := r.ReadBytes('\n'); err != nil {
				return
			}
			if i == 0 {
				time.Sleep(5 * time.Millisecond) // past the 1 ms wait
			}
			_, _ = fmt.Fprintf(server, `{"jsonrpc":"2.0","id":%d,"result":%s}`+"\n", i+1, reply)
		}
	}()
	out.Reset()
	err = waitCLI(&meshClient{Conn: client, input: bufio.NewReader(client)}, time.Millisecond, &out)
	_ = client.Close()
	if err != nil || !strings.Contains(out.String(), "from peer:\n  late\n") {
		t.Fatalf("after an expired wait: %q, %v", out.String(), err)
	}
}

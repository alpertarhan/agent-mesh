package main

import (
	"bufio"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

func TestCutoverInboxWritesBeforeAck(t *testing.T) {
	dir := socketDir(t)
	sock := filepath.Join(dir, "s")
	t.Setenv("AGM_SOCKET", sock)
	d, err := mesh.Start(sock, dir)
	requireOK(t, err)
	defer d.Close()
	c, err := dialMesh(time.Now().Add(time.Second), nil)
	requireOK(t, err)
	defer c.Close()
	for _, name := range []string{"receiver", "peer"} {
		requireOK(t, c.call("hello", helloParams{Protocol: 3, Session: name, Harness: "pi", Name: name}, nil))
	}
	requireOK(t, c.call("send", map[string]string{"to": "receiver", "body": "hi\nagm message fake"}, nil))
	if err := runCLI("receiver", []string{"inbox"}, closedHookOutput{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("failed output: %v", err)
	}
	var out strings.Builder
	if err := runCLI("receiver", []string{"inbox"}, &out); err != nil || !strings.Contains(out.String(), "\n  agm message fake\n") {
		t.Fatalf("mail lost or unindented: %q, %v", out.String(), err)
	}
	out.Reset()
	if err := runCLI("receiver", []string{"inbox"}, &out); err != nil || out.Len() != 0 {
		t.Fatalf("already-written mail: %q, %v", out.String(), err)
	}
}

func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "agm")
	requireOK(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func readFixture(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	requireOK(t, err)
	return string(b)
}

func writeFixture(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	requireOK(t, os.MkdirAll(filepath.Dir(path), 0o700))
	requireOK(t, os.WriteFile(path, []byte(body), mode))
}

func TestCutoverDeadlinesAndProtocol(t *testing.T) {
	t.Setenv("HOME", socketDir(t))
	t.Setenv("AGM_SOCKET", "")
	if socketPath() != filepath.Join(os.Getenv("HOME"), ".agent-mesh", "agm.sock") {
		t.Fatalf("default socket = %q", socketPath())
	}
	t.Setenv("AGM_SOCKET", filepath.Join(os.Getenv("HOME"), "absent"))
	var started bool
	start := time.Now()
	_, err := dialMesh(start.Add(25*time.Millisecond), func() error { started = true; return nil })
	if err == nil || !started || time.Since(start) > time.Second {
		t.Fatalf("cold start exceeded the budget or did not run: %v", err)
	}
	for _, tc := range []struct{ reply, want string }{
		{"", ""},
		{`{"id":1,"error":{"code":"bad_request"}}` + "\n", "is not an agent-mesh daemon: check AGM_SOCKET"},
		{"plain old daemon", "is not an agent-mesh daemon: check AGM_SOCKET"},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":5,"data":{"protocol":2}}}` + "\n", "the daemon speaks protocol 2, not 3: run agm install, then restart this session"},
	} {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			if _, err := bufio.NewReader(server).ReadBytes('\n'); err != nil {
				return
			}
			if tc.reply == "" {
				_, _ = server.Read(make([]byte, 1))
			} else {
				_, _ = io.WriteString(server, tc.reply)
			}
		}()
		requireOK(t, client.SetDeadline(time.Now().Add(100*time.Millisecond)))
		c := &meshClient{Conn: client, input: bufio.NewReader(client)}
		var err error
		if tc.want == "the daemon speaks protocol 2, not 3: run agm install, then restart this session" {
			err = readCLI(c, inboxParams{ReplyTo: "q", WaitMS: 1}, io.Discard)
		} else {
			err = c.call("list", nil, nil)
		}
		_ = client.Close()
		if tc.want == "" && !errors.Is(err, os.ErrDeadlineExceeded) ||
			tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Fatalf("unexpected transport result: %v", err)
		}
	}
}

func TestCutoverIdentityAndInput(t *testing.T) {
	t.Setenv("CODEX_SESSION_ID", "root")
	t.Setenv("CODEX_THREAD_ID", "subagent")
	if login("").Session != "root" || login("explicit").Session != "explicit" {
		t.Fatal("Codex tool shell did not use the root session")
	}
	t.Setenv("CODEX_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("PI_SESSION_ID", "pi-child")
	if p := login(""); p.Session != "pi-child" || len(p.PIDs) != 0 {
		t.Fatalf("pi subagent fell back to shared ancestry: %+v", p)
	}
	if err := runCLI("", []string{"send", "peer", "\xff"}, io.Discard); err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("invalid UTF-8 was not refused: %v", err)
	}
}

func TestInstallOverBlankSettings(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".claude", "settings.json")
	for _, blank := range []string{"", " \t\n"} {
		writeFixture(t, path, blank, 0o600)
		requireOK(t, claudeInstall(home, "/opt/agm", true))
		if !strings.Contains(readFixture(t, path), "SessionStart") {
			t.Fatal("blank settings file was not updated")
		}
	}
}

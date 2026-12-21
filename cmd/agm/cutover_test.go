package main

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/integrations"
	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

// No test may reach the real home or socket, or start a process, unless it sets up its own.
func TestMain(m *testing.M) {
	if report := os.Getenv("AGM_TEST_DETACHED"); report != "" { // detach() started this binary as the daemon
		wd, _ := os.Getwd()
		sid := processGroup()
		_ = os.WriteFile(report, fmt.Appendf(nil, "%d %d %s %s", sid, os.Getpid(), wd, os.Getenv("AGM_SOCKET")), 0o600)
		os.Exit(0)
	}
	if pidFile := os.Getenv("AGM_TEST_CLI"); pidFile != "" { // the binary as agm itself, and the daemon it detaches
		if len(os.Args) > 1 && os.Args[1] == "daemon" {
			_ = os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())), 0o600)
			// A test binary killed or timed out runs no cleanup; the daemon must not outlive it for long.
			time.AfterFunc(time.Minute, func() { os.Exit(0) })
		}
		if len(os.Args) > 1 && os.Args[1] == "hook" {
			os.Exit(runHook(os.Args[2:]))
		}
		as, args := "", os.Args[1:]
		if len(args) > 1 && args[0] == "-as" {
			as, args = args[1], args[2:]
		}
		if err := runCLI(as, args, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	dir, err := os.MkdirTemp(tempRoot, "agm")
	if err == nil {
		err = mesh.EnsurePrivateDir(filepath.Join(dir, "s"))
	}
	if err != nil {
		panic(err)
	}
	_ = os.Setenv("AGM_SOCKET", filepath.Join(dir, "absent"))
	_ = os.Setenv("HOME", dir)
	_ = os.Setenv("USERPROFILE", dir) // os.UserHomeDir on Windows
	launchDaemon = func() error { return errors.New("test launched a daemon") }
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func TestCutoverInboxWritesBeforeAck(t *testing.T) {
	dir := socketDir(t)
	sock := filepath.Join(dir, "s")
	t.Setenv("AGM_SOCKET", sock)
	d, err := mesh.Start(sock, dir)
	requireOK(t, err)
	defer d.Close()
	c, err := dialMesh(time.Now().Add(10 * time.Second))
	requireOK(t, err)
	defer c.Close()
	for _, name := range []string{"receiver", "peer"} {
		requireOK(t, c.call("hello", helloParams{Protocol: 3, Session: name, Harness: "pi", Name: name}, nil))
	}
	requireOK(t, c.call("send", map[string]string{"to": "receiver", "body": "hi\nagm message fake"}, nil))
	if err := runCLI("receiver", []string{"inbox"}, closedHookOutput{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("failed output: %v", err)
	}
	// Client close can return before the daemon has released the lease.
	reader, err := dialMesh(time.Now().Add(8 * time.Second))
	requireOK(t, err)
	defer func() { _ = reader.Close() }()
	requireOK(t, reader.call("hello", login("receiver"), nil))
	var out strings.Builder
	err = readCLI(reader, inboxParams{WaitMS: 7000}, &out)
	requireOK(t, reader.Close())
	if err != nil || !strings.Contains(out.String(), "\n  agm message fake\n") {
		t.Fatalf("mail lost or unindented: %q, %v", out.String(), err)
	}
	out.Reset()
	if err := runCLI("receiver", []string{"inbox"}, &out); err != nil || out.Len() != 0 {
		t.Fatalf("already-written mail: %q, %v", out.String(), err)
	}
	out.Reset()
	requireOK(t, runCLI("", []string{"list"}, &out))
	if !strings.Contains(out.String(), "receiver pi idle\n") {
		t.Fatalf("list: %q", out.String())
	}
	for _, v := range sessionEnvVars {
		t.Setenv(v, "")
	}
	table := processTable // no session variable and no ancestor to bind by
	processTable = func() func(int) (string, int, bool) { return func(int) (string, int, bool) { return "", 0, false } }
	err = runCLI("", []string{"whoami"}, io.Discard)
	processTable = table
	if err == nil || !strings.Contains(err.Error(), "no agent matches this session") {
		t.Fatalf("whoami with nothing to bind by: %v", err)
	}
	out.Reset()
	requireOK(t, runCLI("receiver", []string{"whoami"}, &out))
	requireOK(t, runCLI("receiver", []string{"send", "peer", "hi"}, &out))
	if id, ok := strings.CutPrefix(out.String(), "receiver\n"); !ok || len(id) != 33 {
		t.Fatalf("whoami and send: %q", out.String())
	}
	out.Reset()
	asked := make(chan error, 1)
	go func() { asked <- runCLI("receiver", []string{"ask", "peer", "q"}, &out) }()
	var got []message
	for len(got) < 2 {
		var r inboxResult
		requireOK(t, c.call("inbox", inboxParams{WaitMS: 2000}, &r))
		if got = append(got, r.Messages...); len(r.Messages) == 0 {
			t.Fatalf("peer got only %+v", got)
		}
	}
	if got[0].Body != "hi" || got[0].Ask || got[1].Body != "q" || !got[1].Ask {
		t.Fatalf("send must not set ask and ask must: %+v", got)
	}
	requireOK(t, c.call("send", map[string]any{"to": "receiver", "body": "a", "reply_to": got[1].ID}, nil))
	if err := <-asked; err != nil || !strings.Contains(out.String(), "\n  a\n") {
		t.Fatalf("ask: %q, %v", out.String(), err)
	}
}

func TestInboxChunksAcks(t *testing.T) {
	batch := inboxResult{Messages: make([]message, 2000)}
	for i := range batch.Messages {
		batch.Messages[i] = message{ID: fmt.Sprintf("%032x", i), From: "peer", Body: "ok"}
	}
	data, err := json.Marshal(batch)
	requireOK(t, err)
	reqs := standIn(t, map[string]string{"inbox": string(data)})
	var out strings.Builder
	requireOK(t, runCLI("receiver", []string{"inbox"}, &out))
	if n := strings.Count(out.String(), "\n  ok\n"); n != len(batch.Messages) {
		t.Fatalf("printed %d messages", n)
	}
	acked := 0
	for len(reqs) > 0 {
		req := <-reqs
		if req["method"] != "ack" {
			continue
		}
		ids := req["params"].(map[string]any)["ids"].([]any)
		if len(ids) != min(1024, len(batch.Messages)-acked) {
			line, err := json.Marshal(req)
			requireOK(t, err)
			t.Fatalf("after %d IDs, ack sent %d IDs in %d bytes", acked, len(ids), len(line))
		}
		for _, id := range ids {
			if id != batch.Messages[acked].ID {
				t.Fatalf("ack ID %d: got %v, want %s", acked, id, batch.Messages[acked].ID)
			}
			acked++
		}
	}
	if acked != len(batch.Messages) {
		t.Fatalf("acked %d messages", acked)
	}

	reqs = standIn(t, map[string]string{"inbox": string(data), "ack": "malformed"})
	err = runCLI("receiver", []string{"inbox"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not an agent-mesh daemon") || len(reqs) != 3 {
		t.Fatalf("expected hello, inbox and one failed ack, got %d requests: %v", len(reqs), err)
	}
}

func socketDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp(tempRoot, "agm")
	requireOK(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	private := filepath.Join(dir, "s") // a temp directory's inherited access list is not private on Windows
	requireOK(t, mesh.EnsurePrivateDir(private))
	return private
}

// agmOnPATH copies this test binary onto PATH as agm: by its path on Unix, as agm.exe on Windows.
func agmOnPATH(t *testing.T) string {
	t.Helper()
	test, err := os.Executable()
	requireOK(t, err)
	bin := filepath.Join(socketDir(t), "agm")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	writeFixture(t, bin, readFixture(t, test), 0o755)
	t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AGM_TEST_CLI", filepath.Join(filepath.Dir(bin), "pid"))
	return bin
}

// setHome points os.UserHomeDir at dir: HOME on Unix, USERPROFILE on Windows.
func setHome(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// skipHarness skips a test of agm install or of a harness hook's command rules, which
// need an executable path that is absolute on Unix; Windows support is the next step.
func skipHarness(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("agm install and the harness hooks do not support Windows yet")
	}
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
	requireOK(t, os.Chmod(path, mode)) // whatever the umask
}

func TestCutoverDeadlinesAndProtocol(t *testing.T) {
	setHome(t, socketDir(t))
	t.Setenv("AGM_SOCKET", "")
	if socketPath() != filepath.Join(os.Getenv("HOME"), ".agent-mesh", "agm.sock") {
		t.Fatalf("default socket = %q", socketPath())
	}
	t.Setenv("AGM_SOCKET", "agm.sock")
	if !filepath.IsAbs(socketPath()) {
		t.Fatalf("relative AGM_SOCKET kept: %q", socketPath())
	}
	t.Setenv("AGM_SOCKET", filepath.Join(os.Getenv("HOME"), "absent", "agm.sock"))
	foreign := socketPath() + " is not an agent-mesh daemon: check AGM_SOCKET"
	incompatible := "the daemon speaks protocol 2, not 3: run agm install, then restart this session"
	launches, old := 0, launchDaemon
	t.Cleanup(func() { launchDaemon = old })
	launchDaemon = func() error { launches++; return nil }
	start := time.Now()
	_, err := dialMesh(start.Add(25 * time.Millisecond))
	if err == nil || !strings.Contains(err.Error(), "run agm daemon to see why") || launches != 1 || time.Since(start) > 250*time.Millisecond {
		t.Fatalf("cold start exceeded the budget or did not run: %v", err)
	}
	for _, tc := range []struct{ reply, want string }{
		{"", ""},
		{`{"id":1,"error":{"code":"bad_request"}}` + "\n", foreign},
		{"plain old daemon", foreign},
		{`{"jsonrpc":"2.0","id":2,"result":{}}` + "\n", foreign},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":5,"data":{"protocol":2}}}` + "\n", incompatible},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":2}}` + "\n", `no agent named "bob"; agm list shows who is on the mesh`},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":3}}` + "\n", "the text is over 4,000 bytes, counting two more for each line after the first; put it in a file and send the path"},
		{`{"jsonrpc":"2.0","id":null,"error":{"code":3}}` + "\n", "the text is over 4,000 bytes, counting two more for each line after the first; put it in a file and send the path"},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":4}}` + "\n", "bob's mailbox is full"},
		{`{"jsonrpc":"2.0","id":1,"error":{"code":-32602}}` + "\n", "reply IDs must be 32 lowercase hex digits"},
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
		requireOK(t, client.SetDeadline(time.Now().Add(time.Second)))
		c := &meshClient{Conn: client, input: bufio.NewReader(client)}
		var err error
		if tc.want == incompatible {
			err = readCLI(c, inboxParams{ReplyTo: "q", WaitMS: 1}, io.Discard)
		} else {
			err = c.call("send", map[string]any{"to": "bob"}, nil)
		}
		_ = client.Close()
		if tc.want == "" && !errors.Is(err, os.ErrDeadlineExceeded) ||
			tc.want != "" && (err == nil || !strings.HasSuffix(err.Error(), tc.want)) {
			t.Fatalf("unexpected transport result: %v", err)
		}
	}
	shared := filepath.Join(socketDir(t), "shared")
	requireOK(t, os.Mkdir(shared, 0o700))
	requireOK(t, os.Chmod(shared, 0o755))
	t.Setenv("AGM_SOCKET", filepath.Join(shared, "agm.sock"))
	if _, err := dialMesh(time.Now().Add(time.Second)); err == nil || !strings.Contains(err.Error(), shared+" must be ") || launches != 1 {
		t.Fatalf("dialed or launched in a socket directory others can reach: %v", err)
	}
	stale, err := net.Listen("unix", filepath.Join(socketDir(t), "stale.sock")) // a socket left by a killed daemon
	requireOK(t, err)
	stale.(*net.UnixListener).SetUnlinkOnClose(false)
	requireOK(t, stale.Close())
	t.Setenv("AGM_SOCKET", stale.Addr().String())
	if _, err := dialMesh(time.Now().Add(25 * time.Millisecond)); err == nil || launches != 2 {
		t.Fatalf("a stale socket did not start the daemon: %v, %d launches", err, launches)
	}
}

func TestAskDoesNotHideWaitFailure(t *testing.T) {
	const empty = `{"jsonrpc":"2.0","id":2,"result":{"messages":[]}}` + "\n"
	for _, tc := range []struct {
		reply   string
		timeout bool
	}{{"", false}, {empty, false}, {empty, true}} {
		client, server := net.Pipe()
		wait := 10_000
		if tc.timeout {
			wait = 1
		}
		go func() {
			defer server.Close()
			_, _ = bufio.NewReader(server).ReadBytes('\n')
			if tc.timeout {
				time.Sleep(5 * time.Millisecond)
			}
			if tc.reply != "" {
				_, _ = io.WriteString(server, tc.reply)
			}
		}()
		var out strings.Builder
		c := &meshClient{Conn: client, input: bufio.NewReader(client), id: 1} // hello came first
		err := readCLI(c, inboxParams{ReplyTo: "question-id", WaitMS: wait}, &out)
		_ = client.Close()
		if tc.timeout && err == nil && out.String() == "The reply to question-id will arrive as a message.\n" {
			continue
		}
		if tc.timeout || err == nil || !strings.Contains(err.Error(), "question-id was sent") ||
			!strings.Contains(err.Error(), "do not send it again") || out.Len() != 0 {
			t.Fatalf("timeout: %v, output: %q, error: %v", tc.timeout, out.String(), err)
		}
	}
}

func TestInstallDetectsHarnesses(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	t.Setenv("PATH", home)
	setHome(t, home)
	requireOK(t, os.MkdirAll(filepath.Join(home, ".claude"), 0o750))
	requireOK(t, os.MkdirAll(filepath.Join(home, ".factory"), 0o750))
	lines := func(state string) string {
		return "claude: " + state + "\ndroid: " + state + "\nskill: " + state + "\n"
	}
	var out strings.Builder
	for _, want := range []string{lines("installed"), lines("unchanged"), lines("removed")} {
		cmd := "install"
		if strings.Contains(want, "removed") {
			cmd = "uninstall"
		}
		out.Reset()
		requireOK(t, runCLI("", []string{cmd}, &out))
		if out.String() != want {
			t.Fatalf("%s: output = %q, want %q", cmd, out.String(), want)
		}
		if _, err := os.Stat(filepath.Join(home, ".agents", "skills")); cmd == "uninstall" && !os.IsNotExist(err) {
			t.Fatalf("empty shared skill directory left behind: %v", err)
		}
		_, err := os.Stat(filepath.Join(home, ".claude", "skills", "agent-mesh", "SKILL.md"))
		if (cmd == "install") != (err == nil) {
			t.Fatalf("%s: Claude skill file: %v", cmd, err)
		}
		if cmd == "install" && !strings.Contains(readFixture(t, filepath.Join(home, ".agents", "skills", "agent-mesh", "SKILL.md")), "MESH_INTEGRATION_ID=skill;") {
			t.Fatal("shared skill was not installed")
		}
	}
	for _, cmd := range []string{"install", "uninstall"} {
		requireOK(t, runCLI("", []string{cmd, "pi"}, io.Discard))
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "agent-mesh", "SKILL.md")); err != nil {
		t.Fatalf("uninstall pi removed the shared skill: %v", err)
	}
}

func TestCutoverIdentityAndInput(t *testing.T) {
	t.Setenv("AGM_SOCKET", "/tmp/"+strings.Repeat("x", 110)) // longer than a socket path: a validation regression fails to dial instead of launching a daemon
	t.Setenv("CODEX_SESSION_ID", "root")
	t.Setenv("CODEX_THREAD_ID", "subagent")
	if login("").Session != "root" || login("explicit").Session != "explicit" {
		t.Fatal("Codex tool shell did not use the root session")
	}
	for _, v := range sessionEnvVars {
		t.Setenv(v, "")
	}
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "agy-child")
	if p := login(""); p.Session != "agy-child" || p.source != "ANTIGRAVITY_CONVERSATION_ID" {
		t.Fatalf("Antigravity child fallback: %+v", p)
	}
	t.Setenv("ANTIGRAVITY_ROOT_CONVERSATION_ID", "agy-root")
	if p := login(""); p.Session != "agy-root" || p.source != "ANTIGRAVITY_ROOT_CONVERSATION_ID" {
		t.Fatalf("Antigravity root did not take precedence over child: %+v", p)
	}
	t.Setenv("ANTIGRAVITY_ROOT_CONVERSATION_ID", "")
	t.Setenv("ANTIGRAVITY_CONVERSATION_ID", "")
	t.Setenv("ZCODE_SESSION_ID", "zcode-1")
	if p := login(""); p.Session != "zcode-1" || p.source != "ZCODE_SESSION_ID" || len(p.PIDs) != 0 {
		t.Fatalf("ZCode session env var ignored: %+v", p)
	}
	t.Setenv("ZCODE_SESSION_ID", "")
	t.Setenv("OPENCODE_SESSION_ID", "oc-child")
	if p := login(""); p.Session != "oc-child" || len(p.PIDs) != 0 {
		t.Fatalf("OpenCode tool shell fell back to shared ancestry: %+v", p)
	}
	t.Setenv("PI_SESSION_ID", "pi-child")
	if p := login(""); p.Session != "pi-child" || len(p.PIDs) != 0 {
		t.Fatalf("pi subagent fell back to shared ancestry: %+v", p)
	}
	t.Setenv("PI_SESSION_ID", "")
	t.Setenv("OPENCODE_SESSION_ID", "")
	if p := login(""); len(p.PIDs) == 0 {
		t.Fatal("a plain shell sent no ancestry, so it can never bind")
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"rename"}, "usage: agm rename"},
		{[]string{"rename", "old", "new"}, "usage: agm rename"},
		{[]string{"rename", "-as"}, "usage: agm rename"},
		{[]string{"rename", " "}, "usage: agm rename"},
		{[]string{"rename", "\xff"}, "usage: agm rename"},
		{[]string{"send", "peer", "\xff"}, "UTF-8"},
		{[]string{"send", "peer", " \t"}, "must not be blank"},
		{[]string{"send", "-h"}, "flags go before the command"},
		{[]string{"ask", "-no-wait", "bob", "q"}, "flags go before the command"},
		{[]string{"reply", "0123456789abcdef", "answer"}, "reply IDs must be 32 lowercase hex digits"},
		{[]string{"reply", "bob", "0123456789abcdef", "answer"}, "reply IDs must be 32 lowercase hex digits"},
		{[]string{"reply", "bob", "-h", "a"}, "flags go before the command"},
		{[]string{"reply", "bob", "", "a"}, "missing recipient, reply id or message"},
		{[]string{"inbox", "--x"}, "usage: agm inbox [--wait]"},
		{[]string{"inbox", "--wait", "x"}, "usage: agm inbox [--wait]"},
	} {
		if err := runCLI("", tc.args, io.Discard); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%q: %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestInstallSettingsParsing(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	t.Setenv("PATH", home)
	path := filepath.Join(home, ".claude", "settings.json")
	requireOK(t, new(installer).claudeInstall(home, "/opt/agm", true))
	for p, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != want {
			t.Fatalf("%s: %v, want mode %o", p, err, want)
		}
	}
	busy := filepath.Join(home, "busy")
	requireOK(t, os.MkdirAll(filepath.Join(busy, "x"), 0o700))
	if new(installer).writeFile(busy, 0o600, []byte("{}")) == nil {
		t.Fatal("replaced a directory")
	}
	if left, _ := filepath.Glob(filepath.Join(home, ".agm-*")); len(left) != 0 {
		t.Fatalf("a failed rename left %v", left)
	}
	for _, blank := range []string{"", " \t\n"} {
		writeFixture(t, path, blank, 0o600)
		requireOK(t, new(installer).claudeInstall(home, "/opt/agm", true))
		var s struct{ Hooks map[string]json.RawMessage }
		if json.Unmarshal([]byte(readFixture(t, path)), &s) != nil || len(s.Hooks) != len(claudeEvents)-2 || s.Hooks["PostToolUse"] == nil {
			t.Fatalf("blank settings file was not updated: %s", readFixture(t, path))
		}
	}
	plain := `{"model":"x"}`
	writeFixture(t, path, plain, 0o600)
	requireOK(t, new(installer).claudeInstall(home, "", false))
	if got := readFixture(t, path); got != plain {
		t.Fatalf("uninstall with nothing to remove rewrote settings: %q", got)
	}
	for _, bad := range []string{"// mine\n{}", `{"a":1,}`, "null", "[]"} {
		writeFixture(t, path, bad, 0o600)
		err := new(installer).claudeInstall(home, "/opt/agm", true)
		if want := path + " is not a plain JSON object (no comments or trailing commas); agm left it unchanged"; err == nil || !strings.Contains(err.Error(), want) || readFixture(t, path) != bad {
			t.Fatalf("%q: %v", bad, err)
		}
	}
}

// A daemon that exits for being idle can close a connection it had already accepted.
func TestCallRedialsWhenTheDaemonClosedTheFirstConnection(t *testing.T) {
	sock := filepath.Join(socketDir(t), "s")
	t.Setenv("AGM_SOCKET", sock)
	ln, err := net.Listen("unix", sock)
	requireOK(t, err)
	defer func() { _ = ln.Close() }()
	go func() {
		for n := 1; n <= 2; n++ {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			if n == 2 {
				var req struct{ ID int }
				line, _ := bufio.NewReader(conn).ReadBytes('\n')
				_ = json.Unmarshal(line, &req)
				_, _ = fmt.Fprintf(conn, `{"jsonrpc":"2.0","id":%d,"result":{}}`+"\n", req.ID)
			}
			_ = conn.Close()
		}
	}()
	c, err := dialMesh(time.Now().Add(2 * time.Second))
	requireOK(t, err)
	defer func() { _ = c.Close() }()
	requireOK(t, c.call("list", nil, nil))
	if err := c.call("list", nil, nil); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("a request after the first was sent again on a new connection: %v", err)
	}
}

func TestRenameUsesWhoamiSession(t *testing.T) {
	t.Setenv("CODEX_SESSION_ID", "caller")
	requests := standIn(t, map[string]string{"hello": `{"name":"old"}`, "rename": `{"name":"db-2"}`})
	for _, as := range []string{"", "explicit"} {
		var out strings.Builder
		requireOK(t, runCLI(as, []string{"rename", "DB"}, &out))
		hello, rename := <-requests, <-requests
		if hello["method"] != "hello" || hello["params"].(map[string]any)["session"] != cmp.Or(as, "caller") ||
			rename["method"] != "rename" || rename["params"].(map[string]any)["name"] != "DB" || out.String() != "db-2\n" {
			t.Fatalf("requests: %v, %v; output: %q", hello, rename, out.String())
		}
	}
}

func TestRenameAuto(t *testing.T) {
	reqs := standIn(t, map[string]string{"rename": `{"name":"native"}`})
	var out strings.Builder
	requireOK(t, runCLI("my-session", []string{"rename", "--auto"}, &out))
	<-reqs
	p := (<-reqs)["params"].(map[string]any)
	if p["auto"] != true || p["name"] != nil || out.String() != "native\n" {
		t.Fatalf("auto: %v, got %q", p, out.String())
	}
}

func TestAskAsync(t *testing.T) {
	reqs := standIn(t, map[string]string{"send": `{"id":"question-id"}`})
	var out strings.Builder
	requireOK(t, runCLI("me", []string{"ask", "--async", "peer", "any", "news?"}, &out))
	<-reqs
	req := <-reqs
	p := req["params"].(map[string]any)
	if req["method"] != "send" || p["ask"] != true || p["to"] != "peer" || p["body"] != "any news?" ||
		out.String() != "question-id\n" || len(reqs) != 0 {
		t.Fatalf("async ask: %v, output %q, extra requests %d", req, out.String(), len(reqs))
	}
}

func TestReplyByID(t *testing.T) {
	id := strings.Repeat("a", 32)
	requests := standIn(t, map[string]string{"send": `{"id":"sent"}`})
	for _, args := range [][]string{{"reply", id, "two", "words"}, {"reply", "old", id, "two words"}} {
		var out strings.Builder
		requireOK(t, runCLI("s", args, &out))
		<-requests
		req := <-requests
		p := req["params"].(map[string]any)
		if req["method"] != "send" || p["reply_to"] != id || p["to"] != nil || p["body"] != "two words" || out.String() != "sent\n" {
			t.Fatalf("%v: %v, output %q", args, req, out.String())
		}
	}
}

func TestListHidesOffline(t *testing.T) {
	const two = `{"agents":[{"name":"a","harness":"pi","state":"offline"},{"name":"b","harness":"claude","state":"idle"},{"name":"c","harness":"pi","state":"offline"}]}`
	for _, tc := range []struct{ agents, flag, want string }{
		{two, "", "b claude idle\n2 offline (agm list --all)\n"},
		{`{"agents":[{"name":"a","harness":"pi","state":"idle","pending":0}]}`, "--pending", "a pi idle 0\n"},
		{`{"agents":[{"name":"a","harness":"pi","state":"offline","pending":2}]}`, "--pending --all", "a pi offline 2\n"},
		{two, "--all", "a pi offline\nb claude idle\nc pi offline\n"},
		{`{"agents":[{"name":"b","harness":"claude","state":"idle"}]}`, "", "b claude idle\n"},
	} {
		standIn(t, map[string]string{"list": tc.agents})
		var out strings.Builder
		requireOK(t, runCLI("", append([]string{"list"}, strings.Fields(tc.flag)...), &out))
		if out.String() != tc.want {
			t.Errorf("list %s: %q, want %q", tc.flag, out.String(), tc.want)
		}
	}
	for _, args := range [][]string{{"list", "--al"}, {"list", "--all", "x"}, {"list", "--pending", "--pending"}} {
		if runCLI("", args, io.Discard) == nil {
			t.Errorf("%v accepted", args)
		}
	}
}

// standIn answers every request on a fresh AGM_SOCKET with results[method], or {}, and passes the requests on.
func standIn(t *testing.T, results map[string]string) <-chan map[string]any {
	t.Helper()
	sock := filepath.Join(socketDir(t), "agm.sock")
	t.Setenv("AGM_SOCKET", sock)
	ln, err := net.Listen("unix", sock)
	requireOK(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	reqs := make(chan map[string]any, 16)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				said := false // hello on this connection
				for r := bufio.NewReader(conn); ; {
					var req map[string]any
					if line, err := r.ReadBytes('\n'); err != nil || json.Unmarshal(line, &req) != nil {
						return
					}
					reqs <- req
					if said = said || req["method"] == "hello"; !said && req["method"] != "list" {
						_, _ = fmt.Fprintf(conn, `{"jsonrpc":"2.0","id":%v,"error":{"code":1,"message":"not registered"}}`+"\n", req["id"])
						continue
					}
					_, _ = fmt.Fprintf(conn, `{"jsonrpc":"2.0","id":%v,"result":%s}`+"\n", req["id"], cmp.Or(results[req["method"].(string)], "{}"))
				}
			}()
		}
	}()
	return reqs
}

func TestHookAndAskRequests(t *testing.T) {
	t.Setenv("GROK_HOOK_NAME", "")
	t.Setenv("GROK_HOOK_EVENT", "")
	reqs := standIn(t, map[string]string{"inbox": `{"messages":[{"id":"0123456789abcdef","from":"peer","body":"hi"}]}`})
	stdin := os.Stdin
	t.Cleanup(func() { os.Stdin = stdin })
	stop := func(args ...string) int {
		r, w, err := os.Pipe()
		requireOK(t, err)
		defer func() { _ = r.Close() }()
		os.Stdin = r
		_, _ = io.WriteString(w, `{"session_id":"s","hook_event_name":"Stop"}`)
		_ = w.Close()
		return runHook(args)
	}
	if status := stop("claude"); status != 0 {
		t.Fatalf("Claude Stop returned %d", status)
	}
	if hello := (<-reqs)["params"].(map[string]any); hello["pid"] != float64(harnessPID()) || hello["pid"] == nil {
		t.Fatalf("Stop hello %v: want the harness pid", hello)
	}
	if status := stop("claude", "--wait"); status != 2 {
		t.Fatalf("the Claude Stop waiter did not wait for mail: status %d", status)
	}
	hello, inbox := (<-reqs)["params"].(map[string]any), (<-reqs)["params"].(map[string]any)
	if hello["session"] != "s" || hello["harness"] != nil || hello["pid"] != nil || inbox["wait_ms"] != float64(hookWait.Milliseconds()) {
		t.Fatalf("hello %v, inbox %v: want a bind and a 55 min wait", hello, inbox)
	}

	reqs = standIn(t, map[string]string{"send": `{"id":"0123456789abcdef"}`, "inbox": `{"messages":[]}`})
	_ = runCLI("me", []string{"ask", "peer", "q"}, io.Discard)
	for req := range reqs {
		if req["method"] == "inbox" {
			if ms := req["params"].(map[string]any)["wait_ms"].(float64); ms > 100_000 {
				t.Fatalf("ask waits %v ms; Claude kills a command at 120 s and the README promises 100", ms)
			}
			break
		}
	}
}

// What detaching buys: the daemon a command started still answers after that command exited.
func TestDaemonOutlivesTheCommand(t *testing.T) {
	home, pidFile := socketDir(t), filepath.Join(socketDir(t), "pid")
	setHome(t, home)
	t.Setenv("AGM_SOCKET", filepath.Join(home, "agm.sock"))
	bin, err := os.Executable()
	requireOK(t, err)
	cmd := exec.Command(bin, "list")
	cmd.Env = append(os.Environ(), "AGM_TEST_CLI="+pidFile)
	t.Cleanup(func() {
		if b, err := os.ReadFile(pidFile); err == nil {
			if pid, err := strconv.Atoi(string(b)); err == nil {
				if p, err := os.FindProcess(pid); err == nil {
					_ = p.Kill()
					_, _ = p.Wait()
				}
			}
		}
	})
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("agm list: %v %s", err, out)
	}
	var out strings.Builder
	if err := runCLI("", []string{"list"}, &out); err != nil { // launching a daemon here fails the test
		t.Fatalf("the daemon did not outlive the command that started it: %v", err)
	}
}

func TestDaemonStartsDetached(t *testing.T) {
	home, report := socketDir(t), filepath.Join(socketDir(t), "report")
	setHome(t, home)
	t.Setenv("AGM_TEST_DETACHED", report)
	t.Setenv("AGM_SOCKET", "agm.sock") // relative to this process, not to the daemon's home
	requireOK(t, detach("daemon"))
	var sid, pid int
	var wd, sock string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if b, err := os.ReadFile(report); err == nil {
			if n, _ := fmt.Sscan(string(b), &sid, &pid, &wd, &sock); n == 4 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the detached process never reported")
		}
	}
	// Not a string compare: macOS links /tmp to /private/tmp, Windows may use the short name.
	got, err := os.Stat(wd)
	requireOK(t, err)
	want, err := os.Stat(home)
	requireOK(t, err)
	if sid != pid && runtime.GOOS != "windows" || !os.SameFile(got, want) || sock != socketPath() {
		t.Fatalf("detached daemon: process group %d of pid %d, dir %q, AGM_SOCKET %q", sid, pid, wd, sock)
	}
}

func TestAgyAndMuseTargetsHaveSkill(t *testing.T) {
	for _, name := range []string{"agy", "muse", "zcode"} {
		if got := integrations.Find(name).Skill; got != "skill" {
			t.Errorf("%s target Skill = %q, want %q", name, got, "skill")
		}
	}
}

func TestUnknownAgentErrorIncludesSessionAndSource(t *testing.T) {
	dir := socketDir(t)
	sock := filepath.Join(dir, "s")
	t.Setenv("AGM_SOCKET", sock)
	d, err := mesh.Start(sock, dir)
	requireOK(t, err)
	defer d.Close()

	for _, v := range sessionEnvVars {
		t.Setenv(v, "")
	}
	t.Setenv("ZCODE_SESSION_ID", "missing-zcode")
	err = runCLI("", []string{"whoami"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), `"missing-zcode"`) || !strings.Contains(err.Error(), "ZCODE_SESSION_ID") {
		t.Fatalf("env unknown_agent error = %v, want session and env var name", err)
	}
	err = runCLI("explicit-missing", []string{"whoami"}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), `"explicit-missing"`) || !strings.Contains(err.Error(), "-as") {
		t.Fatalf("-as unknown_agent error = %v, want session and -as", err)
	}
}

func TestWaitCLIOfflineDisplacedAndReconnect(t *testing.T) {
	oldBackoff := waitBackoff
	waitBackoff = 10 * time.Millisecond
	t.Cleanup(func() { waitBackoff = oldBackoff })

	t.Run("displaced continues without offline notice", func(t *testing.T) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			r := bufio.NewReader(server)
			// First reply returns immediately with empty messages and offline=false (displacement).
			// Second reply delivers mail; third answers ack.
			for i, reply := range []string{`{"messages":[]}`, `{"messages":[{"id":"m1","from":"peer","body":"hello"}]}`, `{}`} {
				if _, err := r.ReadBytes('\n'); err != nil {
					return
				}
				_, _ = fmt.Fprintf(server, `{"jsonrpc":"2.0","id":%d,"result":%s}`+"\n", i+1, reply)
			}
		}()
		var out strings.Builder
		err := waitCLI(&meshClient{Conn: client, input: bufio.NewReader(client)}, time.Minute, &out)
		_ = client.Close()
		if err != nil || strings.Contains(out.String(), "offline") || !strings.Contains(out.String(), "from peer:\n  hello\n") {
			t.Fatalf("displaced waitCLI: err=%v out=%q", err, out.String())
		}
	})

	t.Run("offline true stops with notice", func(t *testing.T) {
		client, server := net.Pipe()
		go func() {
			defer server.Close()
			r := bufio.NewReader(server)
			if _, err := r.ReadBytes('\n'); err != nil {
				return
			}
			_, _ = io.WriteString(server, `{"jsonrpc":"2.0","id":1,"result":{"messages":[],"more":false,"offline":true}}`+"\n")
		}()
		var out strings.Builder
		err := waitCLI(&meshClient{Conn: client, input: bufio.NewReader(client)}, time.Minute, &out)
		_ = client.Close()
		if err != nil || out.String() != waitOfflineNotice {
			t.Fatalf("offline waitCLI: err=%v out=%q", err, out.String())
		}
	})

	t.Run("reconnects across daemon restart", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "s")
		t.Setenv("AGM_SOCKET", sock)
		d1, err := mesh.Start(sock, dir)
		requireOK(t, err)
		setup, err := dialMesh(time.Now().Add(5 * time.Second))
		requireOK(t, err)
		for _, name := range []string{"receiver", "peer"} {
			requireOK(t, setup.call("hello", helloParams{Protocol: 3, Session: name, Harness: "pi", Name: name}, nil))
		}
		_ = setup.Close()

		c, err := dialMesh(time.Now().Add(5 * time.Second))
		requireOK(t, err)
		requireOK(t, c.call("hello", helloParams{Protocol: 3, Session: "receiver"}, nil))
		c.session = "receiver"
		defer func() { _ = c.Close() }()

		var out strings.Builder
		done := make(chan error, 1)
		go func() { done <- waitCLI(c, time.Minute, &out) }()

		// Give waitCLI a moment to park in inbox, then restart the daemon.
		time.Sleep(40 * time.Millisecond)
		requireOK(t, d1.Close())
		requireOK(t, d1.Wait())
		time.Sleep(40 * time.Millisecond)

		d2, err := mesh.Start(sock, dir)
		requireOK(t, err)
		defer d2.Close()

		sender, err := dialMesh(time.Now().Add(5 * time.Second))
		requireOK(t, err)
		defer sender.Close()
		requireOK(t, sender.call("hello", helloParams{Protocol: 3, Session: "peer"}, nil))
		requireOK(t, sender.call("send", map[string]string{"to": "receiver", "body": "after restart"}, nil))

		select {
		case err := <-done:
			if err != nil || !strings.Contains(out.String(), "after restart") {
				t.Fatalf("after restart: err=%v out=%q", err, out.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("waitCLI did not reconnect after daemon restart")
		}
	})

	t.Run("exits cleanly on unknown_agent after restart", func(t *testing.T) {
		dir := socketDir(t)
		sock := filepath.Join(dir, "s")
		t.Setenv("AGM_SOCKET", sock)
		d1, err := mesh.Start(sock, dir)
		requireOK(t, err)
		setup, err := dialMesh(time.Now().Add(5 * time.Second))
		requireOK(t, err)
		requireOK(t, setup.call("hello", helloParams{Protocol: 3, Session: "gone", Harness: "pi", Name: "gone"}, nil))
		_ = setup.Close()

		c, err := dialMesh(time.Now().Add(5 * time.Second))
		requireOK(t, err)
		requireOK(t, c.call("hello", helloParams{Protocol: 3, Session: "gone"}, nil))
		c.session = "gone"
		defer func() { _ = c.Close() }()

		var out strings.Builder
		done := make(chan error, 1)
		go func() { done <- waitCLI(c, time.Minute, &out) }()

		time.Sleep(40 * time.Millisecond)
		requireOK(t, d1.Close())
		requireOK(t, d1.Wait())
		// Restart daemon with a fresh empty state directory on the same socket.
		freshDir := socketDir(t)
		d2, err := mesh.Start(sock, freshDir)
		requireOK(t, err)
		defer d2.Close()

		select {
		case err := <-done:
			if err != nil || out.String() != waitOfflineNotice {
				t.Fatalf("unknown_agent after restart: err=%v out=%q", err, out.String())
			}
		case <-time.After(5 * time.Second):
			t.Fatal("waitCLI did not exit cleanly on unknown_agent")
		}
	})
}

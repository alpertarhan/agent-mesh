package mesh

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const (
	parseError, invalidRequest, methodNotFound, invalidParams = -32700, -32600, -32601, -32602
	notRegistered, unknownAgent, tooLarge, mailboxFull        = 1, 2, 3, 4
	wrongProtocol                                             = 5
)

// The test binary doubles as a daemon process, so a test can kill one.
func TestMain(m *testing.M) {
	dir := os.Getenv("AGM_TEST_DAEMON_DIR")
	if os.Getenv("AGM_TEST_HOLD_PID") != "" {
		time.Sleep(time.Minute)
		return
	}
	if dir == "" {
		os.Exit(m.Run())
	}
	if value := os.Getenv("AGM_TEST_LOG_LIMIT"); value != "" {
		limit, _ := strconv.ParseUint(value, 10, 64)
		if err := limitTestLog(limit); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(3)
		}
	}
	d, err := Start(filepath.Join(dir, "mesh.sock"), dir)
	if err == nil {
		err = d.Wait()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(3)
	}
	os.Exit(0)
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func require(t *testing.T, ok bool, format string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(format, args...)
	}
}

type conn struct {
	t  *testing.T
	nc net.Conn
	r  *bufio.Reader
	id int64
}

func connect(t *testing.T, sock string) *conn {
	t.Helper()
	nc, err := net.Dial("unix", sock)
	must(t, err)
	t.Cleanup(func() { nc.Close() })
	return &conn{t: t, nc: nc, r: bufio.NewReaderSize(nc, 128<<10)}
}

type rpcError struct {
	Code    int
	Message string
	Data    json.RawMessage
}

type reply struct {
	ID      json.RawMessage
	Result  json.RawMessage
	Error   *rpcError
	JSONRPC string
}

func (c *conn) write(line []byte) error {
	_, err := c.nc.Write(append(line, '\n'))
	return err
}

// send writes one request and returns its id as the answer carries it.
func (c *conn) send(method string, params any) (string, error) {
	c.id++
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err == nil {
		_, err = c.nc.Write(append(b, '\n'))
	}
	return strconv.FormatInt(c.id, 10), err
}

func (c *conn) request(method string, params any) string {
	c.t.Helper()
	id, err := c.send(method, params)
	must(c.t, err)
	return id
}

func (c *conn) recv() reply {
	c.t.Helper()
	line, err := c.r.ReadBytes('\n')
	if err != nil {
		c.t.Fatalf("read: %v after %q", err, line)
	}
	var r reply
	if err := json.Unmarshal(line, &r); err != nil {
		c.t.Fatalf("not a JSON answer: %q", line)
	}
	if r.JSONRPC != "2.0" {
		c.t.Fatalf("jsonrpc %q in %s", r.JSONRPC, line)
	}
	return r
}

// ask sends one request and reads its answer. Goroutines use it: no helper may stop them.
func (c *conn) ask(method string, params any) (reply, error) {
	id, err := c.send(method, params)
	var r reply
	var line []byte
	if err == nil {
		if line, err = c.r.ReadBytes('\n'); err == nil {
			err = json.Unmarshal(line, &r)
		}
	}
	if err == nil && (string(r.ID) != id || r.JSONRPC != "2.0") {
		err = fmt.Errorf("%s: %s, want the answer to id %s", method, line, id)
	}
	return r, err
}

func (c *conn) call(method string, params any) (json.RawMessage, *rpcError) {
	c.t.Helper()
	r, err := c.ask(method, params)
	must(c.t, err)
	return r.Result, r.Error
}

func (c *conn) ok(method string, params any) json.RawMessage {
	c.t.Helper()
	result, e := c.call(method, params)
	if e != nil {
		c.t.Fatalf("%s: error %d %s %s", method, e.Code, e.Message, e.Data)
	}
	return result
}

func (c *conn) fail(method string, params any, code int) *rpcError {
	c.t.Helper()
	_, e := c.call(method, params)
	if e == nil || e.Code != code {
		c.t.Fatalf("%s: got %+v, want error %d", method, e, code)
	}
	return e
}

type identity struct {
	Session, Name string
	Intro         bool
}

// hi says hello in the register form for a session (state omitted when empty) and returns what the daemon decided.
func (c *conn) hi(session, state string, fields map[string]any) identity {
	c.t.Helper()
	p := map[string]any{"protocol": 3, "harness": "pi"}
	if session != "" {
		p["session"] = session
	}
	if state != "" {
		p["state"] = state
	}
	for k, v := range fields {
		p[k] = v
	}
	var r identity
	must(c.t, json.Unmarshal(c.ok("hello", p), &r))
	return r
}

func peer(t *testing.T, sock, name string) *conn {
	t.Helper()
	c := connect(t, sock)
	if got := c.hi(name, "idle", map[string]any{"name": name}); got.Name != name || got.Session != name {
		t.Fatalf("registered as %+v, want %s", got, name)
	}
	return c
}

// bind says hello in the bind form and returns the connection and what the daemon decided.
func bind(t *testing.T, sock string, params map[string]any) (*conn, identity) {
	t.Helper()
	params["protocol"] = 3
	c := connect(t, sock)
	var r identity
	must(t, json.Unmarshal(c.ok("hello", params), &r))
	return c, r
}

func (c *conn) mail(to, body string) string {
	c.t.Helper()
	var r struct{ ID string }
	must(c.t, json.Unmarshal(c.ok("send", map[string]any{"to": to, "body": body}), &r))
	require(c.t, idRE.MatchString(r.ID), "send answered the id %q", r.ID)
	return r.ID
}

type message struct {
	ID, From, At, Body string
	ReplyTo            string `json:"reply_to"`
	Ask                bool
}

type batch struct {
	Messages []message
	More     bool
	Offline  bool
}

func bodies(b batch) string {
	var s []string
	for _, m := range b.Messages {
		s = append(s, m.Body)
	}
	return strings.Join(s, ",")
}

func (c *conn) inbox(params map[string]any) batch {
	c.t.Helper()
	var b batch
	must(c.t, json.Unmarshal(c.ok("inbox", params), &b))
	return b
}

// answered reads, within two seconds, the answer to a request already sent.
func answered(t *testing.T, c *conn) batch {
	t.Helper()
	return answeredWithin(t, c, 2*time.Second)
}

func answeredWithin(t *testing.T, c *conn, limit time.Duration) batch {
	t.Helper()
	must(t, c.nc.SetReadDeadline(time.Now().Add(limit)))
	var b batch
	must(t, json.Unmarshal(c.recv().Result, &b))
	return b
}

func (c *conn) ack(ids ...string) {
	c.t.Helper()
	c.ok("ack", map[string]any{"ids": ids})
}

type agentState struct {
	Name, Harness, State, Cwd string
	Pending                   int
	Since                     time.Time
}

func (c *conn) list() map[string]agentState {
	c.t.Helper()
	var r struct{ Agents []agentState }
	must(c.t, json.Unmarshal(c.ok("list", nil), &r))
	require(c.t, slices.IsSortedFunc(r.Agents, func(a, b agentState) int { return strings.Compare(a.Name, b.Name) }), "list is not sorted by name")
	got := map[string]agentState{}
	for _, a := range r.Agents {
		got[a.Name] = a
	}
	return got
}

type mesh struct {
	t         *testing.T
	sock, dir string
	d         *Daemon
}

// socketDir is short: under t.TempDir a socket path can pass the 104 bytes macOS allows.
func socketDir(t *testing.T) string {
	t.Helper()
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = ""
	}
	dir, err := os.MkdirTemp(base, "agm")
	must(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if runtime.GOOS == "windows" {
		private := filepath.Join(dir, "p")
		must(t, EnsurePrivateDir(private))
		return private
	}
	return dir
}

func boot(t *testing.T) *mesh {
	t.Helper()
	m := &mesh{t: t, dir: filepath.Join(socketDir(t), "mesh")}
	m.sock = filepath.Join(m.dir, "mesh.sock")
	m.start()
	t.Cleanup(m.stop)
	return m
}

func (m *mesh) start() {
	m.t.Helper()
	d, err := Start(m.sock, m.dir)
	require(m.t, err == nil, "start on %s: %v", m.dir, err)
	m.d = d
}

func (m *mesh) stop() {
	m.t.Helper()
	_ = m.d.Close() // a daemon that exited on its own closes again without harm
	must(m.t, m.d.Wait())
}

func (m *mesh) disconnected(session string) {
	m.t.Helper()
	eventually(m.t, session+" connection closed", func() bool {
		m.d.mu.Lock()
		defer m.d.mu.Unlock()
		return !m.d.connected(m.d.agents[session])
	})
}

type clock struct{ t atomic.Pointer[time.Time] }

func (k *clock) Now() time.Time { return *k.t.Load() }

// Advance is called from one goroutine at a time: the tests step the clock between requests.
func (k *clock) Advance(d time.Duration) {
	next := k.t.Load().Add(d)
	k.t.Store(&next)
}

func freeze(t *testing.T) *clock {
	t.Helper()
	old := now
	start := time.Date(2026, 1, 1, 3, 0, 0, 0, time.FixedZone("EAT", 3*3600))
	k := &clock{}
	k.t.Store(&start)
	now = k.Now
	t.Cleanup(func() { now = old })
	return k
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(closeAllowance()); !done(); {
		if time.Now().After(deadline) {
			t.Fatalf("still waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func closeAllowance() time.Duration {
	if runtime.GOOS == "windows" {
		return 7 * time.Second // allow the AF_UNIX re-read to observe a missed close
	}
	return 3 * time.Second
}

var idRE = regexp.MustCompile(`^[0-9a-f]{32}$`)

func tree(dir string) string {
	entries, _ := os.ReadDir(dir)
	var s []string
	for _, e := range entries {
		info, _ := e.Info()
		s = append(s, fmt.Sprintf("%s %o %d %v\n", e.Name(), info.Mode().Perm(), info.Size(), e.Type()))
	}
	return strings.Join(s, "")
}

func TestStartSecuresTheSocketAndRefusesUnsafePaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX modes and symlinks; Windows tests use native access lists and reparse points")
	}
	m := boot(t)
	for path, want := range map[string]fs.FileMode{m.dir: 0o700, m.sock: 0o600} {
		got, err := os.Stat(path)
		must(t, err)
		require(t, got.Mode().Perm() == want, "%s has mode %o, want %o", path, got.Mode().Perm(), want)
	}
	m.stop()
	chmod := func(mode fs.FileMode) func(*testing.T, string, string) {
		return func(t *testing.T, dir, _ string) { must(t, os.Chmod(dir, mode)) }
	}
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, dir, sock string)
	}{
		{"a directory others can reach", chmod(0o755)},
		{"a group can reach the directory", chmod(0o750)},
		{"others can reach the directory", chmod(0o705)},
		{"a file at the socket path", func(t *testing.T, _, sock string) { must(t, os.WriteFile(sock, []byte("mine"), 0o600)) }},
		{"a symlink at the directory", func(t *testing.T, dir, _ string) {
			must(t, os.Rename(dir, dir+"-real"))
			must(t, os.Symlink(dir+"-real", dir))
		}},
		{"a symlink at the socket path", func(t *testing.T, dir, sock string) {
			must(t, os.Symlink(filepath.Join(dir, "absent"), sock))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(socketDir(t), "mesh")
			must(t, os.Mkdir(dir, 0o700))
			sock := filepath.Join(dir, "mesh.sock")
			tc.plant(t, dir, sock)
			before := tree(dir)
			if d, err := Start(sock, dir); err == nil {
				d.Close()
				t.Fatal("started")
			}
			require(t, tree(dir) == before, "the refused start changed the directory:\n%sto\n%s", before, tree(dir))
		})
	}
	t.Run("a socket directory others can reach", func(t *testing.T) {
		root := socketDir(t)
		dir, open := filepath.Join(root, "mesh"), filepath.Join(root, "open")
		for p, mode := range map[string]fs.FileMode{dir: 0o700, open: 0o755} {
			must(t, os.Mkdir(p, mode))
			must(t, os.Chmod(p, mode))
		}
		if d, err := Start(filepath.Join(open, "mesh.sock"), dir); err == nil {
			_ = d.Close()
			t.Fatal("started")
		}
	})
}

func TestOneDaemonPerDirectory(t *testing.T) {
	m := boot(t)
	other := filepath.Join(socketDir(t), "other.sock")
	if d, err := Start(other, m.dir); err == nil {
		d.Close()
		t.Fatal("a second daemon started on the same state directory")
	}
	_, err := os.Stat(other)
	require(t, errors.Is(err, fs.ErrNotExist), "the refused daemon left its socket behind: %v", err)
	if d, err := Start(m.sock, filepath.Join(t.TempDir(), "elsewhere")); err == nil {
		d.Close()
		t.Fatal("a second daemon listened on a live socket")
	}
}

func TestTransport(t *testing.T) {
	m := boot(t)
	t.Run("malformed lines", func(t *testing.T) {
		c := connect(t, m.sock)
		const head = `{"jsonrpc":"2.0","id":7,"method":"list","params":{},"pad":"`
		padded := func(size int) string { return head + strings.Repeat("x", size-len(head)-2) + `"}` }
		for _, tc := range []struct {
			line, id string
			code     int // 0: answered
		}{
			{"not json", "null", parseError},
			{"[1, 2]", "null", invalidRequest},
			{`{"jsonrpc":"2.0","id":1,"method":123}`, "1", invalidRequest},
			{`{"jsonrpc":"2.0","id":"two","method":"nope"}`, `"two"`, methodNotFound},
			{`{"jsonrpc":"2.0","id":3,"method":"list","params":[]}`, "3", invalidParams},
			{`{"jsonrpc":"2.0","id":4,"method":"hello","params":{"protocol":3,"session":42,"harness":"pi"}}`, "4", invalidParams},
			{`{"id":8,"method":"list"}`, "null", invalidRequest},
			{`{"jsonrpc":"1.0","id":9,"method":"list"}`, "null", invalidRequest},
			{`{"jsonrpc":"2.0","id":null,"method":"list"}`, "null", invalidRequest},
			{`{"jsonrpc":"2.0","id":true,"method":"list"}`, "null", invalidRequest},
			{`{"jsonrpc":"2.0","id":false,"method":"list"}`, "null", invalidRequest},
			{`{"jsonrpc":"2.0","id":{},"method":"list"}`, "null", invalidRequest},
			{`{"jsonrpc":"2.0","id":[],"method":"list"}`, "null", invalidRequest},
			{`{"jsonrpc":"2.0","id":-2.5,"method":"list"}`, "-2.5", 0},
			{`{"jsonrpc":"2.0","id":"roster","method":"list"}`, `"roster"`, 0},
			{padded(65536), "7", 0},
			{padded(65537), "null", tooLarge},
		} {
			c.write([]byte(tc.line))
			r := c.recv()
			got := 0
			if r.Error != nil {
				got = r.Error.Code
			}
			require(t, string(r.ID) == tc.id && got == tc.code, "%.80q: got id %s error %+v, want id %s code %d", tc.line, r.ID, r.Error, tc.id, tc.code)
		}
		c.write([]byte(`{"jsonrpc":"2.0","method":"list","params":{}}`))
		id := c.request("list", nil)
		require(t, string(c.recv().ID) == id, "the notification was answered")
	})
	t.Run("a long answer", func(t *testing.T) {
		many := connect(t, m.sock)
		for i := 0; i < 900; i++ {
			many.hi(fmt.Sprintf("s%d", i), "", nil)
		}
		agents := many.ok("list", nil)
		require(t, len(agents) > 65536, "a request is limited to one line, an answer is not: %d bytes", len(agents))
	})
	t.Run("in order", func(t *testing.T) {
		c := peer(t, m.sock, "alice")
		start := time.Now()
		inboxID := c.request("inbox", map[string]any{"wait_ms": 300})
		listID := c.request("list", nil)
		r := c.recv()
		require(t, string(r.ID) == inboxID && time.Since(start) >= 250*time.Millisecond, "answered id %s after %v, want the waiting inbox %s first", r.ID, time.Since(start), inboxID)
		require(t, string(c.recv().ID) == listID, "answered out of order, want %s", listID)
	})
	t.Run("queue limit", func(t *testing.T) {
		watcher := peer(t, m.sock, "watcher")
		queued := func(session string, n, wait int) (*conn, string) {
			c := connect(t, m.sock)
			c.hi(session, "", map[string]any{"name": session, "live": true}) // no other connection holds it live
			c.request("inbox", map[string]any{"wait_ms": wait})              // the one being answered
			for ; n > 0; n-- {
				c.request("list", nil)
			}
			return c, strconv.FormatInt(c.id, 10)
		}
		kept, last := queued("quinn", 128, 300)
		for string(kept.recv().ID) != last {
		}
		kept.nc.Close()
		queued("quinn2", 129, 5000)
		eventually(t, "quinn2 offline once the daemon closed its connection", func() bool { a, ok := watcher.list()["quinn2"]; return ok && a.State == "offline" })
	})
	t.Run("needs hello", func(t *testing.T) {
		c := connect(t, m.sock)
		for method, params := range map[string]any{
			"rename": map[string]any{"name": "new"},
			"send":   map[string]any{"to": "a", "body": "x"},
			"inbox":  nil,
			"ack":    map[string]any{"ids": []string{"x"}},
			"bye":    nil,
		} {
			c.fail(method, params, notRegistered)
		}
		c.ok("list", nil)
	})
}

type acceptErrorOnce struct {
	net.Listener
	err error
}

func (l *acceptErrorOnce) Accept() (net.Conn, error) {
	if err := l.err; err != nil {
		l.err = nil
		return nil, err
	}
	return l.Listener.Accept()
}

func TestAcceptRecoversWhenDescriptorsReturn(t *testing.T) {
	dir := socketDir(t)
	sock := filepath.Join(dir, "mesh.sock")
	ln, err := net.Listen("unix", sock)
	must(t, err)
	lock, err := os.CreateTemp(dir, "lock-")
	must(t, err)
	d := &Daemon{
		ln:   &acceptErrorOnce{Listener: ln, err: os.NewSyscallError("accept", testAcceptLimit)},
		sock: sock, lockf: lock, done: make(chan struct{}), clients: map[*client]bool{},
	}
	t.Cleanup(func() { _ = d.Close() })
	go d.accept()
	c := connect(t, sock)
	must(t, c.nc.SetDeadline(time.Now().Add(time.Second)))
	c.ok("list", nil)
}

func TestHello(t *testing.T) {
	m := boot(t)
	alice := peer(t, m.sock, "alice")
	t.Run("rejects", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			params map[string]any
			code   int
		}{
			{"no protocol", map[string]any{"session": "s", "harness": "pi"}, invalidParams},
			{"protocol as text", map[string]any{"protocol": "3", "session": "s", "harness": "pi"}, invalidParams},
			{"protocol 2", map[string]any{"protocol": 2, "session": "s", "harness": "pi"}, wrongProtocol},
			{"harness not text", map[string]any{"protocol": 3, "session": "s", "harness": 7}, invalidParams},
			{"an empty harness", map[string]any{"protocol": 3, "session": "s", "harness": ""}, invalidParams},
			{"a harness with an uppercase letter", map[string]any{"protocol": 3, "session": "s", "harness": "Pi"}, invalidParams},
			{"a harness with an escape", map[string]any{"protocol": 3, "session": "s", "harness": "pi\x1b"}, invalidParams},
			{"a harness over 32 characters", map[string]any{"protocol": 3, "session": "s", "harness": strings.Repeat("p", 33)}, invalidParams},
			{"pid 0", map[string]any{"protocol": 3, "session": "s", "harness": "pi", "pid": 0}, invalidParams},
			{"pid 2 to the 31st", map[string]any{"protocol": 3, "session": "s", "harness": "pi", "pid": 1 << 31}, invalidParams},
			{"ttl 604,801", map[string]any{"protocol": 3, "session": "s", "harness": "pi", "ttl": 604801}, invalidParams},
			{"ttl -1", map[string]any{"protocol": 3, "session": "s", "harness": "pi", "ttl": -1}, invalidParams},
			{"no session", map[string]any{"protocol": 3, "harness": "pi"}, invalidParams},
			{"bind without session or pids", map[string]any{"protocol": 3}, invalidParams},
			{"empty session", map[string]any{"protocol": 3, "session": "", "harness": "pi"}, invalidParams},
			{"session over 128 bytes", map[string]any{"protocol": 3, "session": strings.Repeat("s", 129), "harness": "pi"}, invalidParams},
			{"session with a newline", map[string]any{"protocol": 3, "session": "s\n", "harness": "pi"}, invalidParams},
			{"state spelled otherwise", map[string]any{"protocol": 3, "session": "s", "harness": "pi", "state": "online"}, invalidParams},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e := connect(t, m.sock).fail("hello", tc.params, tc.code)
				if tc.code == wrongProtocol {
					var d struct{ Protocol int }
					must(t, json.Unmarshal(e.Data, &d))
					require(t, d.Protocol == 3, "data.protocol is %s, want 3", e.Data)
				}
				require(t, len(alice.list()) == 1, "a refused hello changed the agents: %+v", alice.list())
			})
		}
		got := connect(t, m.sock).hi(strings.Repeat("s", 128), "", map[string]any{"name": strings.Repeat("a", 32), "ttl": 604800})
		require(t, got.Name == strings.Repeat("a", 32), "a session of 128 bytes with a name of 32 characters: %+v", got)
	})
	t.Run("names", func(t *testing.T) {
		for _, tc := range []struct{ session, state, wish, want string }{
			{"s1", "", "Alice Smith", "alice-smith"},
			{"s2", "", "ALICE_SMITH", "alice-smith-2"},
			{"s3", "", strings.Repeat("w", 40), strings.Repeat("w", 32)},
			{"s1", "busy", "", "alice-smith"}, // no wish: a known agent keeps its name
			{"s4", "", "", "pi"},
			{"s5", "", "", "pi-2"},
			{"s6", "", "--Alice Smith--", "alice-smith-3"},
			{"s7", "", strings.Repeat("w", 40), strings.Repeat("w", 30) + "-2"},
			{"s8", "", strings.Repeat("x", 31) + "-over", strings.Repeat("x", 31)},
			{"s1", "", "alicia", "alicia"},
			{"s2", "", "alice-smith", "alice-smith"},
		} {
			if got := connect(t, m.sock).hi(tc.session, tc.state, map[string]any{"name": tc.wish}); got.Name != tc.want {
				t.Fatalf("%s wishing %q became %q, want %q", tc.session, tc.wish, got.Name, tc.want)
			}
		}
		require(t, connect(t, m.sock).hi("hyphens", "", map[string]any{"harness": "---"}).Name == "agent", "hyphen-only harness did not fall back to agent")
		agents := alice.list()
		require(t, len(agents) == 11 && agents["pi"].Harness == "pi" && agents["alicia"].State == "busy", "among %+v", agents)
	})
	t.Run("binds", func(t *testing.T) {
		self, parent := os.Getpid(), os.Getppid()
		nobody := 1<<31 - 1 // too large for a pid, so no agent holds it
		connect(t, m.sock).hi("g", "", map[string]any{"name": "gina", "pid": self})
		hal := connect(t, m.sock)
		hal.hi("h", "", map[string]any{"name": "hal", "pid": parent})
		_, got := bind(t, m.sock, map[string]any{"pids": []int{nobody, parent, self}})
		require(t, got.Name == "hal" && got.Session == "h", "bound to %+v, want hal: the nearest ancestor comes first", got)
		bySession, got := bind(t, m.sock, map[string]any{"session": "g"})
		require(t, got.Name == "gina", "bound by session to %+v", got)
		bySession.mail("hal", "from gina")
		if got := hal.inbox(nil); bodies(got) != "from gina" || got.Messages[0].From != "gina" {
			t.Fatalf("hal got %+v", got)
		}
		connect(t, m.sock).hi("late", "", map[string]any{"name": "late", "pid": parent})
		for i := 0; i < 16; i++ { // the daemon looks agents up in no fixed order
			_, got = bind(t, m.sock, map[string]any{"pids": []int{parent}})
			require(t, got.Name == "late", "a pid still belonged to the agent that registered it first: %+v", got)
		}
		m.stop()
		m.start()
		m.d.mu.Lock()
		oldPID, latePIDAfterRestart := m.d.agents["h"].PID, m.d.agents["late"].PID
		m.d.mu.Unlock()
		require(t, oldPID == parent && latePIDAfterRestart == parent, "restart lost shared pid: h=%d late=%d", oldPID, latePIDAfterRestart)
		for i := 0; i < 16; i++ {
			_, got = bind(t, m.sock, map[string]any{"pids": []int{parent}})
			require(t, got.Name == "late", "restart lost pid recency: %+v", got)
		}
		connect(t, m.sock).hi("h", "", map[string]any{"pid": parent})
		m.d.mu.Lock()
		latePID, halPID := m.d.agents["late"].PID, m.d.agents["h"].PID
		m.d.mu.Unlock()
		require(t, latePID == parent && halPID == parent, "returning session cleared shared pid: late=%d hal=%d", latePID, halPID)
		for i := 0; i < 16; i++ {
			_, got = bind(t, m.sock, map[string]any{"pids": []int{parent}})
			require(t, got.Name == "hal", "returning session did not become latest pid holder: %+v", got)
		}
		hal, _ = bind(t, m.sock, map[string]any{"session": "h"})
		hal.ok("bye", nil)
		again, got := bind(t, m.sock, map[string]any{
			"session": "h", "name": "ignored", "state": "ignored", "pid": 0, "ttl": -1,
		})
		require(t, got.Name == "hal" && again.list()["hal"].State == "offline", "a bind after bye brought the agent back: %+v", got)
		connect(t, m.sock).fail("hello", map[string]any{"protocol": 3, "pids": []int{nobody, nobody - 1}}, unknownAgent)
		connect(t, m.sock).fail("hello", map[string]any{"protocol": 3, "session": "nobody"}, unknownAgent)
		connect(t, m.sock).fail("hello", map[string]any{"protocol": 3, "pids": []int{0, parent}}, invalidParams)
	})
	t.Run("live", func(t *testing.T) {
		watcher := peer(t, m.sock, "watcher")
		keen := connect(t, m.sock)
		keen.hi("keen", "", map[string]any{"name": "keen", "live": true})
		casual := peer(t, m.sock, "casual")
		keen.nc.Close()
		casual.nc.Close()
		eventually(t, "keen offline", func() bool { return watcher.list()["keen"].State == "offline" })
		m.disconnected("casual")
		require(t, watcher.list()["casual"].State != "offline", "closing a connection without live said bye")
		twin1, twin2 := connect(t, m.sock), connect(t, m.sock)
		for _, c := range []*conn{twin1, twin2} {
			c.hi("twin", "", map[string]any{"name": "twin", "live": true})
		}
		watcher.mail("twin", "m")
		twin1.inbox(nil)
		must(t, twin1.nc.Close())
		eventually(t, "twin1's lease back", func() bool { return len(twin2.inbox(nil).Messages) == 1 }) // the daemon handles a close in one step
		require(t, watcher.list()["twin"].State != "offline", "closing one of two live connections said bye")
	})
	t.Run("intro", func(t *testing.T) { // last: the restart closes every connection above
		ask := map[string]any{"intro": true}
		c := connect(t, m.sock)
		require(t, c.hi("nia", "", ask).Intro, "the first asking hello got no introduction")
		c.hi("nia", "", nil)
		require(t, !c.hi("nia", "", ask).Intro, "the second asking hello got the introduction again")
		m.stop()
		m.start()
		require(t, !connect(t, m.sock).hi("nia", "", ask).Intro, "a restart reintroduced the agent")
	})
}

func TestHelloCwd(t *testing.T) {
	m := boot(t)
	wd := "/tmp/agm-proj"
	connect(t, m.sock).hi("cwd-s", "", map[string]any{"name": "cwd-agent", "cwd": wd})
	require(t, m.listCwd("cwd-agent") == wd, "list omitted cwd")
	connect(t, m.sock).hi("cwd-s", "busy", nil)
	got := connect(t, m.sock).list()["cwd-agent"]
	require(t, got.Cwd == wd && got.State == "busy", "a hello without cwd dropped it: %+v", got)
	connect(t, m.sock).fail("hello", map[string]any{"protocol": 3, "session": "cwd-s", "harness": "pi", "cwd": "x\n"}, invalidParams)
	connect(t, m.sock).fail("hello", map[string]any{"protocol": 3, "session": "cwd-s", "harness": "pi", "cwd": strings.Repeat("x", 4097)}, invalidParams)
	connect(t, m.sock).fail("hello", map[string]any{"protocol": 3, "session": "cwd-s", "harness": "pi", "cwd": "", "state": "waiting"}, invalidParams)
	connect(t, m.sock).fail("hello", map[string]any{"protocol": 3, "session": "cwd-s", "harness": "pi", "cwd": nil}, invalidParams)
	got = connect(t, m.sock).list()["cwd-agent"]
	require(t, got.Cwd == wd && got.State == "busy", "a refused cwd hello changed it: %+v", got)
	bind(t, m.sock, map[string]any{"session": "cwd-s", "cwd": map[string]any{"x": 1}})
	bind(t, m.sock, map[string]any{"session": "cwd-s", "cwd": "/other"})
	require(t, m.listCwd("cwd-agent") == wd, "a bind applied cwd")
	m.stop()
	m.start()
	require(t, connect(t, m.sock).list()["cwd-agent"].Cwd == wd, "a restart lost cwd")
	require(t, !ValidCwd("a\xffb") && ValidCwd(wd), "ValidCwd accepted invalid UTF-8")
}

func (m *mesh) listCwd(name string) string {
	m.t.Helper()
	return connect(m.t, m.sock).list()[name].Cwd
}

func TestRename(t *testing.T) {
	m := boot(t)
	a, b := peer(t, m.sock, "ada"), peer(t, m.sock, "backend")
	a.hi("ada", "busy", map[string]any{"intro": true})
	b.mail("ada", "before")
	c, _ := bind(t, m.sock, map[string]any{"session": "ada"})
	for _, name := range []any{nil, 1, "", " \t", "!!!"} {
		c.fail("rename", map[string]any{"name": name}, invalidParams)
	}
	var got identity
	must(t, json.Unmarshal(c.ok("rename", map[string]any{"name": "BackEnd", "session": "backend"}), &got))
	require(t, got.Name == "backend-2" && b.list()[got.Name].State == "busy", "renamed: %+v", got)
	b.fail("send", map[string]any{"to": "ada", "body": "old"}, unknownAgent)
	b.mail(got.Name, "after")
	require(t, bodies(a.inbox(nil)) == "before,after", "renaming lost mail or changed the session")
	m.stop()
	m.start()
	a = connect(t, m.sock)
	for _, intro := range []bool{true, false} {
		id := a.hi("ada", "idle", map[string]any{"name": "native", "intro": true})
		require(t, id.Name == got.Name && id.Intro == intro, "after restart: %+v", id)
	}
	a.ok("rename", map[string]any{"name": "New Role"})
	_, id := bind(t, m.sock, map[string]any{"session": "ada"})
	require(t, id.Name == "new-role", "second rename: %+v", id)
}

func TestRenameAuto(t *testing.T) {
	m := boot(t)
	a := peer(t, m.sock, "ada")
	a.fail("rename", map[string]any{"auto": true, "name": "other"}, invalidParams)
	a.ok("rename", map[string]string{"name": "fixed"})
	a.ok("rename", map[string]bool{"auto": true})
	require(t, a.hi("ada", "", nil).Name == "ada", "auto lost the previous name")
	a.ok("rename", map[string]string{"name": "fixed"})
	a.hi("ada", "", map[string]any{"name": "API Review"})
	a.ok("rename", map[string]string{"name": "other"})
	m.stop()
	m.start()
	peer(t, m.sock, "api-review")
	a, _ = bind(t, m.sock, map[string]any{"session": "ada"})
	var r identity
	must(t, json.Unmarshal(a.ok("rename", map[string]bool{"auto": true}), &r))
	require(t, r.Name == "api-review-2", "auto restored %q", r.Name)
	require(t, a.hi("ada", "", map[string]any{"name": "next"}).Name == "next", "auto left the name pinned")
}

func holdPID(t *testing.T) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	sleep := exec.Command(exe) // #nosec G204 -- Run this test binary in its process fixture role.
	sleep.Env = append(os.Environ(), "AGM_TEST_HOLD_PID=1")
	must(t, sleep.Start())
	t.Cleanup(func() {
		if sleep.ProcessState == nil {
			_ = sleep.Process.Kill()
			_ = sleep.Wait()
		}
	})
	return sleep
}

func TestWaitersAfterPIDHandoff(t *testing.T) {
	m := boot(t)
	sleep := holdPID(t)
	target := peer(t, m.sock, "target")
	peer(t, m.sock, "sender")
	target.hi("target", "idle", map[string]any{"pid": os.Getpid()})
	asked := target.mail("sender", "question")
	plain, _ := bind(t, m.sock, map[string]any{"session": "target"})
	plain.request("inbox", map[string]any{"wait_ms": 5000})
	m.waiting("target", "")
	target.hi("target", "idle", map[string]any{"pid": sleep.Process.Pid})
	m.waiting("target", "") // changing a live pid must not end the wait
	target.request("inbox", map[string]any{"wait_ms": 5000, "reply_to": asked})
	m.waiting("target", asked)
	must(t, sleep.Process.Kill())
	var exit *exec.ExitError
	require(t, errors.As(sleep.Wait(), &exit) && exit.ExitCode() == testKilledExitCode, "provider was not killed")
	func() {
		// Replace the dead pid before the reply waiter can reacquire mu.
		d := m.d
		d.mu.Lock()
		defer d.mu.Unlock()
		from := &client{d: d, agent: d.agents["sender"]}
		_, err := from.send(json.RawMessage(fmt.Sprintf(`{"body":"answer","reply_to":%q}`, asked)))
		must(t, err)
		current := &client{d: d}
		params := fmt.Sprintf(`{"protocol":3,"session":"target","harness":"pi","pid":%d}`, os.Getpid())
		_, err = current.hello(json.RawMessage(params))
		must(t, err)
		require(t, len(d.waiters) == 0, "the old pid still had a parked waiter after hello")
	}()
	require(t, len(answered(t, target).Messages) == 0, "the old pid's waiter took the reply")
	require(t, len(answered(t, plain).Messages) == 0, "the old pid's plain waiter survived the handoff")
	require(t, bodies(target.inbox(nil)) == "answer", "the old pid's waiter kept the reply lease")
}

func TestStateOverTime(t *testing.T) {
	k := freeze(t)
	m := boot(t)
	dora := connect(t, m.sock)
	t.Run("since and ttl", func(t *testing.T) {
		dora.hi("dora", "busy", map[string]any{"name": "dora"})
		busySince := dora.list()["dora"].Since
		require(t, busySince.Equal(k.Now()), "since %v, want %v", busySince, k.Now())
		_, offset := busySince.Zone()
		require(t, offset == 0, "since %v is not UTC", busySince)
		k.Advance(time.Minute)
		dora.hi("dora", "busy", nil)
		got := dora.list()["dora"]
		require(t, got.State == "busy" && got.Since.Equal(busySince), "a hello that kept busy moved the agent to %+v", got)
		k.Advance(time.Minute)
		dora.hi("dora", "waiting", map[string]any{"ttl": 60})
		got = dora.list()["dora"]
		require(t, got.State == "waiting" && got.Since.Equal(k.Now()), "after waiting: %+v at %v", got, k.Now())
		k.Advance(59 * time.Second)
		require(t, dora.list()["dora"].State == "waiting", "the state expired a second early")
		k.Advance(time.Second)
		require(t, dora.list()["dora"].State == "waiting", "the state expired at exactly its ttl")
		bind(t, m.sock, map[string]any{"session": "dora"}) // a bind refreshes nothing
		k.Advance(time.Second)
		eventually(t, "state unknown after the ttl", func() bool { return dora.list()["dora"].State == "unknown" })

		// Mid-turn compact (omitted state and ttl=0) preserves both busy state and existing TTL.
		dora.hi("dora", "busy", map[string]any{"ttl": 180})
		k.Advance(100 * time.Second)
		dora.hi("dora", "", nil)
		k.Advance(180 * time.Second)
		require(t, dora.list()["dora"].State == "busy", "compact hello dropped busy state or shortened ttl")
		k.Advance(time.Second)
		require(t, dora.list()["dora"].State == "unknown", "compact hello wiped ttl instead of preserving 180s")

		// Omitted state with explicit ttl updates ttl while preserving state.
		dora.hi("dora", "", map[string]any{"ttl": 60})
		k.Advance(60 * time.Second)
		require(t, dora.list()["dora"].State == "busy", "explicit ttl with omitted state expired early")
		k.Advance(time.Second)
		require(t, dora.list()["dora"].State == "unknown", "explicit ttl with omitted state did not take effect")

		// Explicit state with ttl=0 clears the previous TTL.
		dora.hi("dora", "idle", nil)
		k.Advance(10 * time.Minute)
		require(t, dora.list()["dora"].State == "idle", "explicit state with ttl=0 kept old ttl")
	})
	t.Run("offline", func(t *testing.T) {
		watcher, fay := peer(t, m.sock, "watcher"), peer(t, m.sock, "fay")
		fay.hi("fay", "busy", nil)
		must(t, fay.nc.Close())
		m.disconnected("fay")
		k.Advance(11 * time.Hour)
		require(t, watcher.list()["fay"].State == "busy", "after 11 hours fay is not busy")
		k.Advance(time.Hour)
		require(t, watcher.list()["fay"].State == "busy", "fay went offline at exactly 12 hours")
		fayAgain, _ := bind(t, m.sock, map[string]any{"session": "fay"}) // a bind refreshes nothing
		fayAgain.nc.Close()
		k.Advance(time.Minute)
		eventually(t, "fay offline after 12 hours", func() bool { return watcher.list()["fay"].State == "offline" })
		require(t, watcher.list()["watcher"].State != "offline", "an agent with an open connection went offline")
		sleep := holdPID(t)
		vic := peer(t, m.sock, "vic")
		vic.hi("vic", "idle", map[string]any{"pid": sleep.Process.Pid})
		vic.request("inbox", map[string]any{"wait_ms": 5000})
		m.waiting("vic", "")
		alen := peer(t, m.sock, "alen")
		alen.hi("alen", "idle", map[string]any{"pid": os.Getpid()})
		must(t, sleep.Process.Kill())
		sleep.Wait()
		eventually(t, "vic offline once its pid is gone", func() bool { return watcher.list()["vic"].State == "offline" })
		watcher.mail("vic", "after exit")
		require(t, len(answered(t, vic).Messages) == 0, "a waiter took mail after its pid exited")
		require(t, bodies(vic.inbox(nil)) == "after exit", "mail sent after pid exit did not stay queued")
		require(t, watcher.list()["alen"].State != "offline", "an agent whose pid runs went offline")
		alen.ok("bye", nil)
		got := watcher.list()["alen"]
		require(t, got.State == "offline" && got.Since.Equal(k.Now()), "after bye: %+v at %v", got, k.Now())
	})
	t.Run("gone after seven days", func(t *testing.T) {
		gail, hugo := peer(t, m.sock, "gail"), peer(t, m.sock, "hugo")
		hugo.mail("gail", "old mail")
		iris := peer(t, m.sock, "iris")
		must(t, iris.nc.Close())
		m.disconnected("iris")
		k.Advance(7*24*time.Hour - time.Minute)
		require(t, hugo.list()["iris"].Name == "iris", "removed a minute early")
		k.Advance(time.Minute)
		require(t, hugo.list()["iris"].Name == "iris", "removed at exactly seven days")
		k.Advance(time.Minute)
		eventually(t, "iris removed at the next call", func() bool { _, ok := hugo.list()["iris"]; return !ok })
		require(t, hugo.list()["gail"].Name == "gail" && bodies(gail.inbox(nil)) == "old mail", "an agent with an open connection was removed after seven days or lost its mail")
		gailAgain, _ := bind(t, m.sock, map[string]any{"session": "gail"}) // a bind refreshes nothing
		gailAgain.nc.Close()
		gail.nc.Close()
		eventually(t, "gail removed once its connection closed", func() bool { _, ok := hugo.list()["gail"]; return !ok }) // the daemon notices a close on its own time
		hugo.fail("send", map[string]any{"to": "gail", "body": "hi"}, unknownAgent)
		fresh := connect(t, m.sock)
		require(t, fresh.hi("gail", "idle", map[string]any{"name": "gail"}).Name == "gail" && len(fresh.inbox(nil).Messages) == 0, "the name or the mailbox outlived the agent")
	})
	t.Run("a closed connection leaves a re-registered session alone", func(t *testing.T) { // last: the restart closes every connection above
		mover, watcher := connect(t, m.sock), peer(t, m.sock, "watcher2")
		mover.hi("ghost", "", map[string]any{"name": "ghost", "live": true})
		mover.hi("heir", "", map[string]any{"name": "heir", "live": true}) // the connection moves on; ghost stays in its live set
		k.Advance(7*24*time.Hour + time.Minute)
		_, ok := watcher.list()["ghost"]
		require(t, !ok, "ghost outlived its seven days")
		connect(t, m.sock).hi("ghost", "", map[string]any{"name": "phantom"})
		must(t, mover.nc.Close())
		eventually(t, "heir removed once the connection closed", func() bool { _, ok := watcher.list()["heir"]; return !ok })
		m.stop()
		m.start()
		got := connect(t, m.sock).list()["phantom"]
		require(t, got.Name == "phantom" && got.State != "offline", "the old agent's close was replayed over the new one: %+v", got)
	})
}

func TestSend(t *testing.T) {
	m := boot(t)
	ivy, jack := peer(t, m.sock, "ivy"), peer(t, m.sock, "jack")
	for _, tc := range []struct {
		name   string
		params map[string]any
		code   int
	}{
		{"no to", map[string]any{"body": "x"}, invalidParams},
		{"no body", map[string]any{"to": "ivy"}, invalidParams},
		{"empty body", map[string]any{"to": "ivy", "body": ""}, invalidParams},
		{"body not text", map[string]any{"to": "ivy", "body": 7}, invalidParams},
		{"a body over 4,000 bytes", map[string]any{"to": "ivy", "body": strings.Repeat("a", 4001)}, tooLarge},
		{"a body over 4,000 bytes once indented", map[string]any{"to": "ivy", "body": strings.Repeat("é", 1999) + "\n"}, tooLarge},
		{"a body with a control character", map[string]any{"to": "ivy", "body": "a\x01b"}, invalidParams},
		{"a body with a carriage return", map[string]any{"to": "ivy", "body": "a\rb"}, invalidParams},
		{"an unknown agent", map[string]any{"to": "nobody", "body": "x"}, unknownAgent},
		{"a reply_to with a newline", map[string]any{"to": "ivy", "body": "x", "reply_to": "0123456789abc\ndef"}, invalidParams},
		{"a reply_to in uppercase", map[string]any{"to": "ivy", "body": "x", "reply_to": "ABCDEF0123456789"}, invalidParams},
		{"a short reply_to", map[string]any{"to": "ivy", "body": "x", "reply_to": "abc"}, invalidParams},
		{"a body with a line separator", map[string]any{"to": "ivy", "body": "a\u2028b"}, invalidParams},
		{"a body with a paragraph separator", map[string]any{"to": "ivy", "body": "a\u2029b"}, invalidParams},
		{"a body with a format character", map[string]any{"to": "ivy", "body": "a\u200bb"}, invalidParams},
	} {
		t.Run(tc.name, func(t *testing.T) { jack.fail("send", tc.params, tc.code) })
	}
	// a body that is not UTF-8 is refused, not repaired: the raw line carries what Marshal would not
	jack.write([]byte("{\"jsonrpc\":\"2.0\",\"id\":900,\"method\":\"send\",\"params\":{\"to\":\"ivy\",\"body\":\"\xff\"}}"))
	r := jack.recv()
	require(t, string(r.ID) == "900" && r.Error != nil && r.Error.Code == invalidParams, "invalid UTF-8: %+v", r)
	require(t, bodies(ivy.inbox(nil)) == "", "a refused message was queued")
	ivy.mail("jack", strings.Repeat("a", 4000))
	ivy.mail("jack", strings.Repeat("é", 1998)+"a\n") // 3,998 bytes plus two indents
	asked := jack.mail("ivy", "first")
	jack.ok("bye", nil)
	ivy.ok("send", map[string]any{"to": "jack", "body": "a question", "ask": true, "reply_to": asked})
	ivy.ok("send", map[string]any{"to": "jack", "body": "a tab\tand\nlines\u200c\u200d"}) // the joiners pass
	back := connect(t, m.sock)
	back.hi("jack", "", nil)
	got := back.inbox(nil)
	if len(got.Messages) != 4 || got.Messages[2].Body != "a question" || !got.Messages[2].Ask || got.Messages[0].Ask || got.Messages[3].Body != "a tab\tand\nlines\u200c\u200d" {
		t.Fatalf("got %+v", got)
	}
}

func TestReplyAfterNameReuse(t *testing.T) {
	m := boot(t)
	ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
	id := ada.mail("ben", "before")
	ben.ack(id)
	ada.ok("rename", map[string]string{"name": "editor"})
	peer(t, m.sock, "other").hi("other", "", map[string]any{"name": "ada"})
	m.stop()
	m.start()
	ben, _ = bind(t, m.sock, map[string]any{"session": "ben"})
	for _, to := range []string{"", "ada"} {
		ben.ok("send", map[string]string{"to": to, "reply_to": id, "body": "answer"})
	}
	ada, _ = bind(t, m.sock, map[string]any{"session": "ada"})
	got := ada.inbox(map[string]any{"reply_to": id})
	require(t, bodies(got) == "answer,answer", "original sender got %+v", got)
	other, _ := bind(t, m.sock, map[string]any{"session": "other"})
	require(t, len(other.inbox(nil).Messages) == 0, "the new name holder received a reply")
	m.stop()
	m.start()
	ada, _ = bind(t, m.sock, map[string]any{"session": "ada"})
	ada.ok("send", map[string]string{"reply_to": got.Messages[0].ID, "body": "late"})
	ben, _ = bind(t, m.sock, map[string]any{"session": "ben"})
	require(t, bodies(ben.inbox(nil)) == "late", "first send did not persist the return address")
	ben.fail("send", map[string]string{"to": "ada", "reply_to": strings.Repeat("0", 32), "body": "unknown"}, unknownAgent)
	ben.fail("send", map[string]string{"to": "ada", "reply_to": "0123456789abcdef", "body": "legacy"}, invalidParams)
}

func TestMailboxCaps(t *testing.T) {
	k := freeze(t)
	oldQueued, oldTotal := maxQueued, maxTotal
	maxQueued, maxTotal = 10000, 15000
	t.Cleanup(func() { maxQueued, maxTotal = oldQueued, oldTotal })
	m := boot(t)
	kim, lee := peer(t, m.sock, "kim"), peer(t, m.sock, "lee")
	body := strings.Repeat("b", 1000) // counts 1,002 with its indent
	for i := 0; i < 9; i++ {
		lee.mail("kim", body)
	}
	lee.fail("send", map[string]any{"to": "kim", "body": body}, mailboxFull)
	for i := 0; i < 5; i++ {
		kim.mail("lee", body)
	} // 14,028 bytes in both mailboxes
	kim.fail("send", map[string]any{"to": "lee", "body": body}, mailboxFull)
	got := kim.inbox(nil)
	require(t, len(got.Messages) == 9, "%d messages queued for kim, want the 9 accepted", len(got.Messages))
	for _, msg := range got.Messages {
		kim.ack(msg.ID)
	}
	for i := 0; i < 4; i++ {
		kim.mail("lee", body)
	} // the acked mail freed the room
	// n bodies of 1,002 and one of weight last: the limits are 10,000 a mailbox and 15,000 in all
	fill := func(from *conn, to string, n, last int) {
		from.t.Helper()
		for i := 0; i < n; i++ {
			from.mail(to, body)
		}
		from.mail(to, strings.Repeat("b", last-2))
	}
	full := func(from *conn, to string, room int) { // one byte more than room
		from.t.Helper()
		from.fail("send", map[string]any{"to": to, "body": strings.Repeat("b", room-1)}, mailboxFull)
	}
	drain := func(cs ...*conn) {
		for _, c := range cs {
			for _, msg := range c.inbox(map[string]any{"max_bytes": 30000}).Messages {
				c.ack(msg.ID)
			}
		}
	}
	full(kim, "lee", 982) // lee holds 9,018
	kim.mail("lee", strings.Repeat("b", 980))
	for i := 0; i < 4; i++ {
		lee.mail("kim", body)
	} // 14,008 in all
	full(lee, "kim", 992)
	lee.mail("kim", strings.Repeat("b", 990)) // exactly 15,000
	drain(kim, lee)
	fill(kim, "lee", 9, 982) // the acked mail freed its room in the mailbox and in the total
	fill(lee, "kim", 4, 992)
	m.stop()
	m.start()
	kim, _ = bind(t, m.sock, map[string]any{"session": "kim"})
	lee, _ = bind(t, m.sock, map[string]any{"session": "lee"})
	full(kim, "lee", 2) // a restart counts the mail again
	full(lee, "kim", 2)
	drain(lee)
	fill(kim, "lee", 9, 982) // and its acks free room as before
	drain(kim, lee)
	pat := peer(t, m.sock, "pat")
	fill(kim, "pat", 9, 982)
	must(t, pat.nc.Close())
	k.Advance(8 * 24 * time.Hour)
	eventually(t, "pat removed with its mail", func() bool { _, ok := kim.list()["pat"]; return !ok })
	fill(kim, "lee", 9, 982) // the removed agent's mail left the total
	fill(lee, "kim", 4, 992)
	m.stop()
	t.Run("short messages", func(t *testing.T) {
		maxQueued, maxTotal = 512, 1024
		m := boot(t)
		peer(t, m.sock, "kim")
		lee := peer(t, m.sock, "lee")
		peer(t, m.sock, "pat")
		one := lee.mail("kim", "x")
		lee.fail("send", map[string]any{"to": "kim", "body": "x"}, mailboxFull)
		lee.mail("lee", "x")
		lee.fail("send", map[string]any{"to": "pat", "body": "x"}, mailboxFull)

		m.stop()
		m.start()
		lee, _ = bind(t, m.sock, map[string]any{"session": "lee"})
		lee.fail("send", map[string]any{"to": "pat", "body": "x"}, mailboxFull)
		kim, _ := bind(t, m.sock, map[string]any{"session": "kim"})
		kim.ack(one)
		lee.mail("pat", "x")
	})
}

func TestStateGrowsWithQueuedMailNotWithSends(t *testing.T) {
	old := compactAt
	compactAt = 64 << 10
	t.Cleanup(func() { compactAt = old })
	body := strings.Repeat("b", 3000)
	held := func(m *mesh) int64 {
		entries, err := os.ReadDir(m.dir)
		must(t, err)
		var n int64
		for _, e := range entries {
			if info, err := e.Info(); err == nil && e.Type().IsRegular() {
				n += info.Size()
			}
		}
		return n
	}
	t.Run("queued mail", func(t *testing.T) {
		m := boot(t)
		peer(t, m.sock, "reader")
		sender := peer(t, m.sock, "sender")
		for i := 0; i < 300; i++ {
			sender.mail("reader", body)
		}
		require(t, held(m) < int64(3*300*len(body)), "the state directory holds %d bytes for %d bytes of queued mail", held(m), 300*len(body))
	})
	t.Run("acked sends", func(t *testing.T) {
		m := boot(t)
		reader, sender := peer(t, m.sock, "reader"), peer(t, m.sock, "sender")
		for i := 0; i < 300; i++ {
			reader.ack(sender.mail("reader", body))
		}
		require(t, held(m) < 256<<10, "the state directory holds %d bytes after %d bytes of sends, all acked", held(m), 300*len(body))
	})
}

func (m *mesh) waiting(session, replyTo string) {
	m.t.Helper()
	eventually(m.t, session+" waiting for mail", func() bool {
		m.d.mu.Lock()
		defer m.d.mu.Unlock()
		return slices.ContainsFunc(m.d.waiters, func(w *waiter) bool {
			return w.client.agent.Session == session && w.replyTo == replyTo
		})
	})
}

func TestPending(t *testing.T) {
	m := boot(t)
	from, to := peer(t, m.sock, "from"), peer(t, m.sock, "to")
	id := from.mail("to", "one")
	to.inbox(nil)
	from.mail("to", "two")
	require(t, from.list()["to"].Pending == 2, "list dropped leased mail before ack")
	to.ack(id)
	to.ok("bye", nil)
	require(t, from.list()["to"].Pending == 1, "list lost offline mail or counted an ack")
}

func TestByeAfterWake(t *testing.T) {
	for _, kind := range []string{"plain", "exact", "rejoin"} {
		t.Run(kind, func(t *testing.T) {
			m := boot(t)
			target := peer(t, m.sock, "target")
			peer(t, m.sock, "sender")
			var replyTo string
			if kind == "exact" {
				replyTo = target.mail("sender", "question")
			}
			target.request("inbox", map[string]any{"wait_ms": 5000, "reply_to": replyTo})
			m.waiting("target", replyTo)
			func() {
				// Finish bye before the woken inbox can reacquire mu.
				d := m.d
				d.mu.Lock()
				defer d.mu.Unlock()
				from := &client{d: d, agent: d.agents["sender"]}
				other := &client{d: d, agent: d.agents["target"], held: map[*msg]*agent{}}
				_, err := from.send(json.RawMessage(fmt.Sprintf(`{"to":"target","body":"answer","reply_to":%q}`, replyTo)))
				must(t, err)
				if kind != "exact" {
					_, err = other.inbox(nil)
					must(t, err)
				}
				_, err = other.bye(nil)
				must(t, err)
				if kind == "rejoin" {
					_, err = other.hello(json.RawMessage(`{"protocol":3,"session":"target","harness":"pi","state":"idle"}`))
					must(t, err)
					_, err = from.send(json.RawMessage(`{"to":"target","body":"new mail"}`))
					must(t, err)
				}
			}()
			require(t, len(answered(t, target).Messages) == 0, "a woken inbox took mail after bye")
			if kind == "rejoin" {
				require(t, bodies(target.inbox(nil)) == "new mail", "mail sent after rejoining did not stay queued")
			}
			if kind == "exact" {
				require(t, bodies(target.inbox(nil)) == "answer", "a woken inbox kept its reply lease after bye")
			}
		})
	}
}

func TestInbox(t *testing.T) {
	m := boot(t)
	t.Run("oldest first", func(t *testing.T) {
		mia, nico := peer(t, m.sock, "mia"), peer(t, m.sock, "nico")
		texts := []string{"question", "second", "third"}
		var ids []string
		for _, text := range texts {
			ids = append(ids, nico.mail("mia", text))
		}
		nico.ok("send", map[string]any{"to": "mia", "body": "an answer", "reply_to": ids[0]})
		got := mia.inbox(map[string]any{"reply_to": ids[0]})
		require(t, bodies(got) == "an answer" && got.Messages[0].ReplyTo == ids[0], "replies to %s: %+v", ids[0], got.Messages)
		got = mia.inbox(nil)
		require(t, !got.More && len(got.Messages) == 3, "got %d messages, more %v", len(got.Messages), got.More)
		for i, msg := range got.Messages {
			at, err := time.Parse(time.RFC3339, msg.At)
			_, offset := at.Zone()
			require(t, err == nil && offset == 0, "at %q is not RFC 3339 UTC", msg.At)
			require(t, msg.ID == ids[i] && msg.From == "nico" && msg.Body == texts[i] && msg.ReplyTo == "", "message %d is %+v, want id %s %q", i, msg, ids[i], texts[i])
		}
	})
	t.Run("leases", func(t *testing.T) {
		olga, paul := peer(t, m.sock, "olga"), peer(t, m.sock, "paul")
		first, second := paul.mail("olga", "first"), paul.mail("olga", "second")
		forPaul := olga.mail("paul", "for paul")
		olga.fail("ack", map[string]any{"ids": []any{first, nil}}, invalidParams)
		require(t, bodies(olga.inbox(nil)) == "first,second", "the first read did not get both messages in order")
		twin := connect(t, m.sock)
		twin.hi("olga", "", nil)
		for _, c := range []*conn{olga, twin} {
			got := c.inbox(nil)
			require(t, !got.More && len(got.Messages) == 0, "leased mail was handed out again: %q", bodies(got))
		}
		olga.fail("ack", map[string]any{"ids": first}, invalidParams)
		twin.ack(first)                 // whichever connection leased it
		olga.ack("no-such-id", forPaul) // only the agent's own mail goes
		require(t, bodies(paul.inbox(nil)) == "for paul", "an ack reached another agent's mail")
		paul.ack(forPaul)
		require(t, len(paul.inbox(nil).Messages) == 0, "the acked message came back")
		twin.request("inbox", map[string]any{"wait_ms": 2 * closeAllowance().Milliseconds()})
		m.waiting("olga", "")
		poll, _ := bind(t, m.sock, map[string]any{"session": "olga"})
		require(t, len(poll.inbox(nil).Messages) == 0, "a poll took leased mail")
		must(t, olga.nc.Close()) // the lease returns to the already blocking inbox
		got := answeredWithin(t, twin, closeAllowance())
		require(t, bodies(got) == "second" && got.Messages[0].ID == second, "closing a connection did not return its lease: %+v", got)
		twin.ack(second)
		paul.mail("olga", "third")
		require(t, bodies(twin.inbox(nil)) == "third", "the new message did not reach the bound reader")
		twin.nc.Close()
		third, _ := bind(t, m.sock, map[string]any{"session": "olga"})
		third.request("inbox", map[string]any{"wait_ms": 2 * closeAllowance().Milliseconds()})
		require(t, bodies(answeredWithin(t, third, closeAllowance())) == "third", "a reader that closed kept its mail")
	})
	// a request queued behind a blocking inbox must not hide that its connection closed
	t.Run("a close behind a pipelined request", func(t *testing.T) {
		juno := peer(t, m.sock, "juno")
		slow := connect(t, m.sock)
		slow.hi("ipse", "", map[string]any{"name": "ipse", "live": true})
		juno.mail("ipse", "held")
		held := slow.inbox(nil).Messages[0].ID
		slow.request("inbox", map[string]any{"reply_to": held, "wait_ms": 2 * closeAllowance().Milliseconds()})
		slow.request("list", nil)
		slow.nc.Close()
		other, _ := bind(t, m.sock, map[string]any{"session": "ipse"})
		eventually(t, "ipse offline once its live connection closed", func() bool { return juno.list()["ipse"].State == "offline" })
		require(t, bodies(other.inbox(nil)) == "held", "the lease came back only at the deadline of the blocking inbox")
	})
	t.Run("a ready reply cannot be taken by a plain inbox", func(t *testing.T) {
		target := peer(t, m.sock, "target")
		peer(t, m.sock, "sender")
		asked := target.mail("sender", "question")
		second := strings.Repeat("x", 3998) // exactly 4,000 with its indent
		waiting, _ := bind(t, m.sock, map[string]any{"session": "target"})
		waiting.request("inbox", map[string]any{"reply_to": asked, "wait_ms": 5000, "max_bytes": 4000})
		var waiterClient *client
		eventually(t, "the exact reply waiter", func() bool {
			m.d.mu.Lock()
			defer m.d.mu.Unlock()
			for _, w := range m.d.waiters {
				if w.replyTo == asked {
					waiterClient = w.client
					return true
				}
			}
			return false
		})
		func() {
			// Let a normal inbox run before the woken goroutine can reacquire mu.
			d := m.d
			d.mu.Lock()
			defer d.mu.Unlock()
			from := &client{d: d, agent: d.agents["sender"]}
			plain := &client{d: d, agent: d.agents["target"], held: map[*msg]*agent{}}
			_, err := from.send(json.RawMessage(fmt.Sprintf(`{"to":"target","body":"answer","reply_to":%q}`, asked)))
			must(t, err)
			v, err := plain.inbox(nil)
			must(t, err)
			data, err := json.Marshal(v)
			must(t, err)
			var got batch
			must(t, json.Unmarshal(data, &got))
			require(t, len(got.Messages) == 0, "plain inbox stole the ready reply: %q", bodies(got))
			_, err = from.send(json.RawMessage(fmt.Sprintf(`{"to":"target","body":%q,"reply_to":%q}`, second, asked)))
			must(t, err)
		}()
		got := answered(t, waiting)
		require(t, bodies(got) == "answer" && got.More, "exact waiter got %d messages, more=%t", len(got.Messages), got.More)
		must(t, waiting.nc.Close())
		eventually(t, "exact waiter's connection closed", func() bool {
			m.d.mu.Lock()
			defer m.d.mu.Unlock()
			return !m.d.clients[waiterClient]
		})
		require(t, bodies(target.inbox(nil)) == "answer,"+second, "close did not return the reply lease in order")
	})
	t.Run("two readers", func(t *testing.T) {
		vera, wade := peer(t, m.sock, "vera"), peer(t, m.sock, "wade")
		for _, text := range []string{"one", "two"} {
			wade.mail("vera", text)
		}
		twin := connect(t, m.sock)
		twin.hi("vera", "", nil)
		results := make(chan string, 2)
		errs := make(chan error, 2)
		for _, c := range []*conn{vera, twin} {
			go func(c *conn) {
				r, err := c.ask("inbox", nil)
				var b batch
				if err == nil {
					err = json.Unmarshal(r.Result, &b) // an RPC error leaves no result
				}
				errs <- err
				results <- bodies(b)
			}(c)
		}
		held := <-results + "," + <-results
		must(t, <-errs)
		must(t, <-errs)
		require(t, held == "one,two," || held == ",one,two", "the readers hold %q", held)
	})
	t.Run("budget", func(t *testing.T) {
		quinn, ruth := peer(t, m.sock, "quinn"), peer(t, m.sock, "ruth")
		for _, n := range []int{3999, 30001} {
			quinn.fail("inbox", map[string]any{"max_bytes": n}, invalidParams)
		}
		for _, id := range []string{"zz", "0123456789ABCDEF", "0123456789abcde\n"} {
			quinn.fail("inbox", map[string]any{"reply_to": id}, invalidParams)
		}
		quinn.inbox(map[string]any{"max_bytes": 30000})
		for i := 0; i < 4; i++ {
			ruth.mail("quinn", strings.Repeat("a", 998)) // counts 1,000
		}
		got := quinn.inbox(map[string]any{"max_bytes": 4000}) // the smallest budget, filled exactly
		require(t, !got.More && len(got.Messages) == 4, "a budget the batch fills exactly gave %d messages, more %v; want 4 and no more", len(got.Messages), got.More)
		for _, msg := range got.Messages {
			quinn.ack(msg.ID)
		}
		for i := 0; i < 6; i++ {
			ruth.mail("quinn", strings.Repeat("b", 900)) // counts 902: five fit in 5,000, six do not
		}
		got = quinn.inbox(map[string]any{"max_bytes": 5000})
		require(t, got.More && len(got.Messages) == 5, "got %d messages, more %v; want 5 and more", len(got.Messages), got.More)
		rest := quinn.inbox(nil)
		require(t, !rest.More && len(rest.Messages) == 1, "got %d left, more %v; want 1 and no more", len(rest.Messages), rest.More)
		for _, msg := range append(got.Messages, rest.Messages...) {
			quinn.ack(msg.ID)
		}
		for i := 0; i < 5; i++ {
			ruth.mail("quinn", strings.Repeat("c", 4000)) // counts 4,002: three fit in the default 16,000
		}
		got = quinn.inbox(nil)
		require(t, got.More && len(got.Messages) == 3, "the default budget gave %d messages, more %v; want 3 and more", len(got.Messages), got.More)
		got = quinn.inbox(map[string]any{"max_bytes": 4000})
		require(t, got.More && len(got.Messages) == 1 && len(got.Messages[0].Body) == 4000, "the oldest message did not fit but must be returned")
	})
	t.Run("waits", func(t *testing.T) {
		sam, tina := peer(t, m.sock, "sam"), peer(t, m.sock, "tina")
		wait := func(session, replyTo string) *conn {
			c, _ := bind(t, m.sock, map[string]any{"session": session})
			c.request("inbox", map[string]any{"wait_ms": 5000, "reply_to": replyTo})
			m.waiting(session, replyTo)
			return c
		}
		sam.fail("inbox", map[string]any{"wait_ms": 3600001}, invalidParams)
		start := time.Now()
		got := sam.inbox(map[string]any{"wait_ms": 150})
		require(t, !got.More && len(got.Messages) == 0 && time.Since(start) >= 120*time.Millisecond, "an empty wait answered %d messages after %v", len(got.Messages), time.Since(start))
		sam.request("inbox", map[string]any{"wait_ms": 2000})
		m.waiting("sam", "")
		wait("tina", "") // another agent's inbox must not replace sam's waiter
		tina.mail("sam", "woke you")
		woke := answered(t, sam)
		require(t, bodies(woke) == "woke you", "another agent's inbox kept sam from waking: got %q", bodies(woke))
		require(t, len(sam.inbox(map[string]any{"wait_ms": 150}).Messages) == 0, "mail leased to this connection ended a wait")
		early, late := wait("sam", ""), wait("sam", "")
		require(t, len(answered(t, early).Messages) == 0, "the replaced inbox waited for mail")
		asked := woke.Messages[0].ID
		replier, plain := wait("sam", asked), wait("sam", "")
		require(t, len(answered(t, late).Messages) == 0, "the latest plain waiter did not replace the earlier one")
		tina.mail("sam", "for the latest")
		require(t, bodies(answered(t, plain)) == "for the latest", "the exact waiter took the plain message")
		plain.request("inbox", map[string]any{"wait_ms": 5000})
		m.waiting("sam", "")
		tina.ok("send", map[string]any{"to": "sam", "body": "the reply", "reply_to": asked})
		require(t, bodies(answered(t, replier)) == "the reply", "the reply went elsewhere")
		sam.inbox(map[string]any{"reply_to": asked, "wait_ms": 20})
		tina.ok("send", map[string]any{"to": "sam", "body": "late reply", "reply_to": asked})
		require(t, bodies(answered(t, plain)) == "late reply", "the expired exact waiter swallowed the wake")
		// a blocking inbox for a reply replaces an earlier one for the same reply
		same := wait("sam", asked)
		wait("sam", asked)
		require(t, len(answered(t, same).Messages) == 0, "the earlier waiter for the reply was not replaced")
		// bye on another connection ends the agent's blocking inbox, and its mail stays queued
		blocking := wait("sam", "")
		quitter, _ := bind(t, m.sock, map[string]any{"session": "sam"})
		quitter.ok("bye", nil)
		require(t, len(answered(t, blocking).Messages) == 0, "the blocking inbox outlived bye")
		// an offline agent does not block a reader: a bound inbox with a wait returns at once, and one without takes the mail
		tina.mail("sam", "after bye")
		offline, _ := bind(t, m.sock, map[string]any{"session": "sam"})
		start = time.Now()
		offline.request("inbox", map[string]any{"wait_ms": 5000})
		got = answered(t, offline)
		require(t, len(got.Messages) == 0 && time.Since(start) < time.Second, "the waiting inbox of an offline agent took %q or waited %v", bodies(got), time.Since(start))
		require(t, bodies(offline.inbox(nil)) == "after bye", "an inbox without a wait did not take the queued mail")
	})
}

func TestRestartKeepsAgentsMailAndAcks(t *testing.T) {
	old := compactAt
	compactAt = 1 // each restart below loads state.json and replays what followed it
	t.Cleanup(func() { compactAt = old })
	m := boot(t)
	ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
	kept, gone := ben.mail("ada", "kept"), ben.mail("ada", "gone")
	ada.inbox(nil)
	ada.ack(gone)
	ben.ok("bye", nil)
	m.stop()
	_, err := os.Stat(filepath.Join(m.dir, "state.json"))
	require(t, err == nil, "no snapshot was written: %v", err)
	m.start()
	ada, _ = bind(t, m.sock, map[string]any{"session": "ada"})
	agents := ada.list()
	require(t, agents["ben"].State == "offline" && agents["ada"].State == "idle", "after the restart: %+v", agents)
	got := ada.inbox(nil)
	require(t, len(got.Messages) == 1 && got.Messages[0].ID == kept, "a lease survived the restart or the ack did not: %+v", got.Messages)
	// the first write after a restart must land behind the old records, not over them
	later := ada.mail("ada", "later")
	m.stop()
	m.start()
	ada, _ = bind(t, m.sock, map[string]any{"session": "ada"})
	got = ada.inbox(nil)
	require(t, len(got.Messages) == 2 && got.Messages[0].ID == kept && got.Messages[1].ID == later, "a record written after a restart was lost or overwrote an old one: %+v", got.Messages)
	ben, _ = bind(t, m.sock, map[string]any{"session": "ben"})
	require(t, ben.list()["ben"].State == "offline", "a bind brought ben back")
	ben.hi("ben", "", nil)
	require(t, ben.list()["ben"].State != "offline", "a register did not bring ben back")
}

func TestCompactionKeepsTheChangeThatTriggeredIt(t *testing.T) {
	for _, op := range []string{"rename", "ack", "expire"} {
		t.Run(op, func(t *testing.T) {
			k := freeze(t)
			old := compactAt
			t.Cleanup(func() { compactAt = old })
			m := boot(t)
			ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
			gone := ben.mail("ada", "acked")
			if op == "expire" {
				must(t, ben.nc.Close())
				m.disconnected("ben")
				k.Advance(keepFor + time.Second)
			}
			m.d.mu.Lock()
			compactAt = m.d.logSize + 1
			m.d.mu.Unlock()
			switch op {
			case "rename":
				ada.hi("ada", "", map[string]any{"name": "renamed"})
			case "ack":
				ada.ack(gone)
			case "expire":
				ada.list()
			}
			m.stop()
			_, err := os.Stat(filepath.Join(m.dir, "state.json"))
			require(t, err == nil, "did not compact at the %s: %v", op, err)
			m.start()
			if op == "expire" {
				k.Advance(-keepFor - time.Second)
			}
			ada, got := bind(t, m.sock, map[string]any{"session": "ada"})
			switch op {
			case "rename":
				require(t, got.Name == "renamed", "restart lost the new name: %+v", got)
			case "ack":
				require(t, len(ada.inbox(nil).Messages) == 0, "restart replayed an acknowledged message")
			case "expire":
				_, present := ada.list()["ben"]
				require(t, !present, "restart restored an expired session")
			}
		})
	}
}

func TestJournalFailuresLeaveDurableMail(t *testing.T) {
	t.Run("append", func(t *testing.T) {
		m := boot(t)
		ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
		kept := ben.mail("ada", "kept")
		pid := os.Getpid()
		ben.hi("ben", "busy", map[string]any{"pid": pid})
		before := ada.list()
		ro, err := os.Open(filepath.Join(m.dir, "state.log"))
		must(t, err)
		beforeLog, err := ro.Stat()
		must(t, err)
		m.d.mu.Lock()
		log := m.d.log
		m.d.log = ro
		m.d.mu.Unlock()
		restore := sync.OnceFunc(func() {
			m.d.mu.Lock()
			m.d.log = log
			m.d.mu.Unlock()
			_ = ro.Close()
		})
		defer restore()
		for _, e := range []*rpcError{
			ben.fail("send", map[string]any{"to": "ada", "body": "rejected"}, -32603),
			ada.fail("ack", map[string]any{"ids": []string{kept}}, -32603),
			ada.fail("hello", map[string]any{"protocol": 3, "session": "ada", "harness": "pi", "name": "renamed"}, -32603),
			ada.fail("hello", map[string]any{"protocol": 3, "session": "ada", "harness": "pi", "pid": pid}, -32603),
			ada.fail("rename", map[string]any{"name": "new"}, -32603),
			ben.fail("bye", nil, -32603),
		} {
			require(t, strings.HasPrefix(e.Message, "internal error: write ") && strings.Contains(e.Message, "state.log:"), "journal write cause missing: %q", e.Message)
		}
		require(t, bodies(ada.inbox(nil)) == "kept", "failed writes changed the mailbox")
		require(t, maps.Equal(ada.list(), before), "failed writes changed the roster")
		_, owner := bind(t, m.sock, map[string]any{"pids": []int{pid}})
		require(t, owner.Name == "ben", "failed registration changed pid owner to %q", owner.Name)
		afterLog, err := ro.Stat()
		must(t, err)
		require(t, afterLog.Size() == beforeLog.Size(), "failed writes changed journal size from %d to %d", beforeLog.Size(), afterLog.Size())

		restore()
		ben.mail("ada", "after failure")
		m.stop()
		m.start()
		ada, _ = bind(t, m.sock, map[string]any{"session": "ada"})
		require(t, bodies(ada.inbox(nil)) == "kept,after failure", "restart lost accepted mail or replayed a rejected write")
	})
	t.Run("partial append", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("RLIMIT_FSIZE is Unix-only")
		}
		if runtime.GOOS == "darwin" {
			t.Skip("macOS let the append pass RLIMIT_FSIZE in CI; the cut is the same code on every OS")
		}
		m := boot(t)
		pid := os.Getpid()
		connect(t, m.sock).hi("ada", "", map[string]any{"name": "ada", "pid": pid})
		m.stop()
		path := filepath.Join(m.dir, "state.log")
		before, err := os.Stat(path)
		must(t, err)
		exe, err := os.Executable()
		must(t, err)
		cmd := exec.Command(exe) // #nosec G204 -- The child is this test binary, not caller input.
		cmd.Env = append(os.Environ(), "AGM_TEST_DAEMON_DIR="+m.dir, fmt.Sprintf("AGM_TEST_LOG_LIMIT=%d", before.Size()+256))
		must(t, cmd.Start())
		t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
		eventually(t, "limited daemon listening", func() bool { _, err := os.Stat(m.sock); return err == nil })
		ada, _ := bind(t, m.sock, map[string]any{"session": "ada"})
		e := ada.fail("send", map[string]any{"to": "ada", "body": strings.Repeat("x", 256)}, -32603)
		require(t, strings.Contains(e.Message, syscall.EFBIG.Error()), "did not hit file size limit: %q", e.Message)
		after, err := os.Stat(path)
		must(t, err)
		require(t, after.Size() == before.Size(), "failed append left %d journal bytes", after.Size()-before.Size())
		// The old short PID-clear record fits, but the new registration does not.
		e = ada.fail("hello", map[string]any{
			"protocol": 3, "session": strings.Repeat("s", 128), "harness": "pi", "pid": pid,
		}, -32603)
		require(t, strings.Contains(e.Message, syscall.EFBIG.Error()), "did not hit file size limit: %q", e.Message)
		must(t, cmd.Process.Kill())
		var exit *exec.ExitError
		require(t, errors.As(cmd.Wait(), &exit) && exit.ExitCode() == testKilledExitCode, "limited daemon did not die by the kill")
		m.start()
		_, owner := bind(t, m.sock, map[string]any{"pids": []int{pid}})
		require(t, owner.Session == "ada", "failed registration changed pid owner to %q", owner.Session)
	})
	t.Run("snapshot", func(t *testing.T) {
		old := compactAt
		compactAt = 1
		t.Cleanup(func() { compactAt = old })
		m := boot(t)
		must(t, os.Mkdir(filepath.Join(m.dir, "state.json.new"), 0o700))
		ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
		ada.ack(ben.mail("ada", "acked"))
		ben.mail("ada", "kept")
		ada.hi("ada", "busy", nil) // replay an agent update after its mail
		m.stop()
		m.start()
		ada, _ = bind(t, m.sock, map[string]any{"session": "ada"})
		require(t, bodies(ada.inbox(nil)) == "kept", "failed snapshots lost the log or replayed acked mail")
	})
}

func TestRestartSkipsRecordsAlreadyInTheSnapshot(t *testing.T) {
	old := compactAt
	t.Cleanup(func() { compactAt = old })
	m := boot(t)
	peer(t, m.sock, "ada")
	ben := peer(t, m.sock, "ben")
	m.d.mu.Lock()
	compactAt = m.d.logSize + 1
	m.d.mu.Unlock()
	ben.mail("ada", "already in the snapshot")
	m.stop()
	saved, err := os.ReadFile(filepath.Join(m.dir, "state.json"))
	must(t, err)
	saved, err = unseal(saved)
	must(t, err)
	var snap snapshot
	must(t, json.Unmarshal(saved, &snap))
	// The snapshot rename may have reached disk before the log truncation.
	last, err := json.Marshal(record{Seq: snap.Seq, Session: "ada", Msg: snap.Agents["ada"].Mail[0]})
	must(t, err)
	oldAgent := *snap.Agents["ada"]
	oldAgent.Name, oldAgent.Mail = "obsolete", nil
	earlier, err := json.Marshal(record{Seq: snap.Seq - 1, Agent: &oldAgent})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(m.dir, "state.log"), append(append(append(earlier, '\n'), last...), '\n'), 0o600))
	m.start()
	ada, got := bind(t, m.sock, map[string]any{"session": "ada"})
	require(t, got.Name == "ada", "restart replayed the superseded agent record: %+v", got)
	require(t, bodies(ada.inbox(nil)) == "already in the snapshot", "restart replayed the last snapshotted send")
}

func TestIdleExit(t *testing.T) {
	old := idleAfter
	idleAfter = 80 * time.Millisecond
	t.Cleanup(func() { idleAfter = old })
	t.Run("never connected", func(t *testing.T) {
		m := boot(t)
		select {
		case <-m.d.done:
		case <-time.After(2 * time.Second):
			t.Fatal("a daemon without any connections did not exit")
		}
	})
	m := boot(t)
	d := m.d
	done := make(chan error, 1)
	go func() { done <- d.Wait() }()
	bob := peer(t, m.sock, "bob")
	select {
	case err := <-done:
		t.Fatalf("exited with a connection open: %v", err)
	case <-time.After(10 * idleAfter):
	}
	bob.nc.Close()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(closeAllowance()):
		t.Fatal("did not exit without connections")
	}
	_, err := os.Stat(m.sock)
	require(t, errors.Is(err, fs.ErrNotExist), "the socket outlived the daemon: %v", err)
	t.Run("reconnect starts a new idle interval", func(t *testing.T) {
		idleAfter = 300 * time.Millisecond
		m := boot(t)
		must(t, peer(t, m.sock, "bob").nc.Close())
		m.disconnected("bob")
		bob, _ := bind(t, m.sock, map[string]any{"session": "bob"})
		m.d.mu.Lock()
		idleAfter = 2 * time.Second
		m.d.mu.Unlock()
		must(t, bob.nc.Close())
		m.disconnected("bob")
		select {
		case <-m.d.done:
			t.Fatal("a timer from before the reconnect ended the new idle period")
		case <-time.After(600 * time.Millisecond):
		}
	})
}

func TestCrashKeepsWhatWasAcknowledged(t *testing.T) {
	exe, err := os.Executable()
	must(t, err)
	for _, op := range []string{"send", "ack"} {
		for n := 1; n <= 8; n++ {
			dir := filepath.Join(socketDir(t), "mesh")
			cmd := exec.Command(exe)
			cmd.Env = append(os.Environ(), "AGM_TEST_DAEMON_DIR="+dir)
			must(t, cmd.Start())
			sock := filepath.Join(dir, "mesh.sock")
			eventually(t, "the child daemon", func() bool { _, err := os.Stat(sock); return err == nil })
			sender, reader := peer(t, sock, "sender"), peer(t, sock, "reader")
			for i := 0; i < n; i++ {
				sender.mail("reader", "m")
			}
			if op == "ack" {
				for _, msg := range reader.inbox(nil).Messages {
					reader.ack(msg.ID)
				}
			}
			must(t, cmd.Process.Kill())
			var exit *exec.ExitError
			require(t, errors.As(cmd.Wait(), &exit) && exit.ExitCode() == testKilledExitCode, "the daemon did not die by the kill: %v", cmd.ProcessState)
			d, err := Start(sock, dir) // over the socket a killed daemon left behind
			if err != nil {
				t.Fatalf("%s %d: restart after the kill: %v", op, n, err)
			}
			back := connect(t, sock)
			back.hi("reader", "", nil)
			want := map[string]int{"send": n, "ack": 0}[op]
			if got := len(back.inbox(nil).Messages); got != want {
				t.Fatalf("%s %d: %d messages after a kill right after the answer, want %d", op, n, got, want)
			}
			must(t, d.Close())
			must(t, d.Wait())
		}
	}
}

func TestRemovedMailLeavesTheDisk(t *testing.T) {
	onDisk := func(m *mesh) string {
		t.Helper()
		var all []byte
		for _, name := range []string{"state.json", "state.log"} {
			data, err := os.ReadFile(filepath.Join(m.dir, name)) // #nosec G304 -- The path is in this test's own directory.
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			must(t, err)
			if runtime.GOOS == "windows" {
				require(t, !strings.Contains(string(data), "{"), "%s holds plain text: %s", name, data)
			}
			for line := range strings.Lines(string(data)) {
				plain, err := unseal([]byte(strings.TrimSuffix(line, "\n")))
				must(t, err)
				all = append(all, plain...)
			}
		}
		return string(all)
	}
	t.Run("ack", func(t *testing.T) {
		m := boot(t)
		ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
		gone := ben.mail("ada", "read-text")
		ben.mail("ada", "kept-text")
		require(t, strings.Contains(onDisk(m), "read-text"), "queued mail is not on disk")
		ada.ack(gone)
		got := onDisk(m)
		require(t, !strings.Contains(got, "read-text") && strings.Contains(got, "kept-text"), "after the ack the disk holds %s", got)
		m.stop()
		m.start()
		ada, _ = bind(t, m.sock, map[string]any{"session": "ada"})
		require(t, bodies(ada.inbox(nil)) == "kept-text", "the erase lost queued mail")
	})
	t.Run("expired agent", func(t *testing.T) {
		k := freeze(t)
		m := boot(t)
		ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
		ada.mail("ben", "expired-text")
		must(t, ben.nc.Close())
		m.disconnected("ben")
		k.Advance(keepFor + time.Second)
		ada.list()
		require(t, !strings.Contains(onDisk(m), "expired-text"), "mail of an expired agent stayed on disk")
	})
	t.Run("large backlog", func(t *testing.T) {
		old := eraseAt
		eraseAt = 2 * minQueuedWeight
		t.Cleanup(func() { eraseAt = old })
		m := boot(t)
		ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
		var ids []string
		for i := range 4 {
			ids = append(ids, ben.mail("ada", fmt.Sprintf("text-%d", i)))
		}
		ada.ack(ids[0])
		require(t, strings.Contains(onDisk(m), "text-0"), "a large backlog was rewritten for one ack")
		ada.ack(ids[1])
		got := onDisk(m)
		require(t, !strings.Contains(got, "text-0") && !strings.Contains(got, "text-1"), "drained mail stayed on disk: %s", got)
	})
	t.Run("torn line after an erase", func(t *testing.T) {
		m := boot(t)
		ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
		ben.mail("ada", "kept-text")
		ada.ack(ben.mail("ada", "read-text"))
		ben.mail("ada", "torn-text")
		m.stop()
		path := filepath.Join(m.dir, "state.log")
		fi, err := os.Stat(path)
		must(t, err)
		must(t, os.Truncate(path, fi.Size()-7))
		m.start()
		ada, _ = bind(t, m.sock, map[string]any{"session": "ada"})
		require(t, bodies(ada.inbox(nil)) == "kept-text", "a torn line after an erase lost queued mail")
	})
	t.Run("files of an older version", func(t *testing.T) {
		old := eraseAt
		eraseAt = 2 * minQueuedWeight
		if runtime.GOOS == "windows" {
			eraseAt = -1 // plain files are sealed however much is queued
		}
		t.Cleanup(func() { eraseAt = old })
		m := boot(t)
		m.stop()
		must(t, os.WriteFile(filepath.Join(m.dir, "state.log"), []byte(`{"seq":1}
{"seq":2,"agent":{"session":"ada","name":"ada","harness":"pi","state":"idle","since":"2027-01-01T00:00:00Z","last_hello":"`+time.Now().UTC().Format(time.RFC3339)+`"}}
{"seq":3,"session":"ada","msg":{"id":"m1","from":"ben","at":"2027-01-01T00:00:00Z","body":"old-read"}}
{"seq":4,"session":"ada","msg":{"id":"m2","from":"ben","at":"2027-01-01T00:00:00Z","body":"old-kept"}}
{"seq":5,"session":"ada","acked":["m1"]}
`), 0o600))
		m.start()
		got := onDisk(m)
		require(t, !strings.Contains(got, "old-read") && strings.Contains(got, "old-kept"), "after the upgrade the disk holds %s", got)
		ada, _ := bind(t, m.sock, map[string]any{"session": "ada"})
		require(t, bodies(ada.inbox(nil)) == "old-kept", "the upgrade lost queued mail")
	})
}

func TestDamagedStateNeverStartsEmpty(t *testing.T) {
	erase := eraseAt
	eraseAt = -1 // keep the records in the log, where the damage below goes
	t.Cleanup(func() { eraseAt = erase })
	for _, harm := range []struct {
		name      string
		harm      func(string) error
		mustStart bool
		snapshot  bool // the damage is to state.json, with the newest records still in the log
	}{
		{"a torn last line", func(path string) error {
			fi, err := os.Stat(path)
			if err != nil || fi.Size() < 7 {
				return err
			}
			return os.Truncate(path, fi.Size()-7)
		}, true, false},
		{"a garbage line before the last", func(path string) error {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if i := strings.IndexByte(string(data), '\n'); i >= 0 {
				data = []byte(string(data[:i+1]) + "not a record\n" + string(data[i+1:]))
			}
			return os.WriteFile(path, data, 0o600)
		}, false, false},
		{"a sequence jump", func(path string) error {
			if filepath.Base(path) != "state.log" {
				return nil
			}
			return os.WriteFile(path, []byte("{\"seq\":1}\n{\"seq\":3}\n"), 0o600)
		}, false, false},
		{"an empty file", func(path string) error { return os.Truncate(path, 0) }, false, false},
		{"only an incomplete first record", func(path string) error {
			return os.WriteFile(path, []byte(`{"seq":`), 0o600)
		}, false, false},
		{"only a record without a sequence", func(path string) error {
			return os.WriteFile(path, []byte("{}\n"), 0o600)
		}, false, false},
		{"a snapshot without agents", func(path string) error {
			if filepath.Base(path) != "state.json" {
				return nil
			}
			return os.WriteFile(path, []byte(`{"seq":10}`), 0o600)
		}, false, true},
		{"a nonpositive snapshot sequence", func(path string) error {
			if filepath.Base(path) != "state.json" {
				return nil
			}
			return os.WriteFile(path, []byte(`{"seq":0,"agents":{}}`), 0o600)
		}, false, true},
		{"a damaged snapshot beside an intact log", func(path string) error {
			if filepath.Base(path) != "state.json" {
				return nil
			}
			return os.WriteFile(path, []byte(`{"seq":`), 0o600)
		}, false, true},
	} {
		t.Run(harm.name, func(t *testing.T) {
			prev := compactAt
			if harm.snapshot {
				compactAt = 1
				t.Cleanup(func() { compactAt = prev })
			}
			m := boot(t)
			old, keeper := peer(t, m.sock, "old"), peer(t, m.sock, "keeper")
			keeper.mail("old", "first")
			compactAt = prev
			old.ack(keeper.mail("old", "gone"))
			m.stop()
			entries, err := os.ReadDir(m.dir)
			must(t, err)
			for _, e := range entries {
				if e.Name() != "mesh.sock" {
					must(t, harm.harm(filepath.Join(m.dir, e.Name())))
				}
			}
			d, err := Start(m.sock, m.dir)
			if err != nil {
				if harm.mustStart {
					t.Fatalf("a torn last line kept the daemon from starting: %v", err)
				}
				if harm.snapshot {
					require(t, strings.Contains(err.Error(), "damaged state.json"), "did not identify damaged snapshot: %v", err)
				}
				_, err := os.Stat(m.sock)
				require(t, errors.Is(err, fs.ErrNotExist), "a refused start left its socket behind: %v", err)
				return
			}
			defer func() { must(t, d.Close()); must(t, d.Wait()) }()
			require(t, harm.mustStart, "started on %s", harm.name)
			reader := connect(t, m.sock)
			reader.hi("old", "", nil)
			got := bodies(reader.inbox(nil))
			require(t, got == "first" || got == "first,gone", "after the damage the mailbox holds %q", got)
			reader.mail("old", "after repair")
			must(t, d.Close())
			m.start()
			reader, _ = bind(t, m.sock, map[string]any{"session": "old"})
			require(t, bodies(reader.inbox(nil)) == got+",after repair", "append after torn tail did not survive another restart")
		})
	}
}

func TestConcurrentSendsArriveExactlyOnce(t *testing.T) {
	m := boot(t)
	reader := peer(t, m.sock, "reader")
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		go func(i int) {
			errs <- func() error {
				nc, err := net.Dial("unix", m.sock)
				if err != nil {
					return err
				}
				defer nc.Close()
				c := &conn{nc: nc, r: bufio.NewReader(nc)}
				c.ask("hello", map[string]any{"protocol": 3, "session": fmt.Sprintf("s%d", i), "harness": "pi"}) // an error shows on the first send
				for j := 0; j < 20; j++ {
					if r, err := c.ask("send", map[string]any{"to": "reader", "body": fmt.Sprintf("%d-%d", i, j)}); err != nil || r.Error != nil {
						return fmt.Errorf("send: %v %v", err, r.Error)
					}
				}
				return nil
			}()
		}(i)
	}
	for i := 0; i < 4; i++ {
		must(t, <-errs)
	}
	seen := map[string]bool{}
	eventually(t, "all 80 messages", func() bool {
		var ids []string
		for _, msg := range reader.inbox(nil).Messages {
			require(t, !seen[msg.Body], "%s arrived twice", msg.Body)
			seen[msg.Body] = true
			ids = append(ids, msg.ID)
		}
		reader.ack(ids...)
		return len(seen) == 80
	})
}

func TestSharedPIDLiveness(t *testing.T) {
	m := boot(t)
	sleep := holdPID(t)
	sharedPID := sleep.Process.Pid
	watcher := peer(t, m.sock, "watcher")

	a := connect(t, m.sock)
	a.hi("sess-a", "busy", map[string]any{"name": "alpha", "pid": sharedPID})
	b := connect(t, m.sock)
	b.hi("sess-b", "idle", map[string]any{"name": "beta", "pid": sharedPID})

	// Both sessions stay live and byPID resolves to the most recently registered one.
	agents := watcher.list()
	require(t, agents["alpha"].State == "busy" && agents["beta"].State == "idle", "before exit: %+v", agents)
	for range 16 {
		_, got := bind(t, m.sock, map[string]any{"pids": []int{sharedPID}})
		require(t, got.Session == "sess-b", "byPID resolved to %+v, want sess-b", got)
	}

	// If beta goes offline via bye, byPID falls back to the remaining live session alpha.
	b.ok("bye", nil)
	for range 16 {
		_, got := bind(t, m.sock, map[string]any{"pids": []int{sharedPID}})
		require(t, got.Session == "sess-a", "after beta bye, byPID resolved to %+v, want sess-a", got)
	}

	// Re-registering beta restores it as latest; verify PIDSeq survives restart.
	b.hi("sess-b", "idle", map[string]any{"pid": sharedPID})
	m.stop()
	m.start()
	watcher = connect(t, m.sock)
	for range 16 {
		_, got := bind(t, m.sock, map[string]any{"pids": []int{sharedPID}})
		require(t, got.Session == "sess-b", "after restart, byPID resolved to %+v, want sess-b", got)
	}

	// Killing the shared host process takes BOTH sessions offline immediately.
	must(t, sleep.Process.Kill())
	_ = sleep.Wait()
	eventually(t, "both shared-PID sessions offline", func() bool {
		got := watcher.list()
		return got["alpha"].State == "offline" && got["beta"].State == "offline"
	})

	t.Run("cross-ancestor live pid beats reused offline pid", func(t *testing.T) {
		m := boot(t)
		reused := holdPID(t)
		liveParent := holdPID(t)
		dead := holdPID(t)

		old := connect(t, m.sock)
		old.hi("old-reused", "idle", map[string]any{"name": "old-reused", "pid": reused.Process.Pid})
		old.ok("bye", nil)

		crashed := connect(t, m.sock)
		crashed.hi("crashed", "busy", map[string]any{"name": "crashed", "pid": dead.Process.Pid})
		must(t, dead.Process.Kill())
		_ = dead.Wait()

		parent := connect(t, m.sock)
		parent.hi("live-parent", "busy", map[string]any{"name": "live-parent", "pid": liveParent.Process.Pid})

		// An offline session on a reused child PID must not shadow a live ancestor harness.
		_, got := bind(t, m.sock, map[string]any{"pids": []int{reused.Process.Pid, liveParent.Process.Pid}})
		require(t, got.Session == "live-parent", "offline reused PID shadowed live parent: %+v", got)

		// A dead PID (without bye) also must not shadow a live ancestor harness.
		_, got = bind(t, m.sock, map[string]any{"pids": []int{dead.Process.Pid, liveParent.Process.Pid}})
		require(t, got.Session == "live-parent", "dead PID shadowed live parent: %+v", got)

		// When no ancestor is live, bind falls back to the nearest offline match.
		parent.ok("bye", nil)
		_, got = bind(t, m.sock, map[string]any{"pids": []int{reused.Process.Pid, liveParent.Process.Pid}})
		require(t, got.Session == "old-reused", "offline fallback did not pick nearest ancestor: %+v", got)
	})

	t.Run("snapshot preserves pidSeq monotonicity", func(t *testing.T) {
		oldCompact := compactAt
		t.Cleanup(func() { compactAt = oldCompact })

		m := boot(t)
		p := holdPID(t)
		shared := p.Process.Pid
		connect(t, m.sock).hi("snap-a", "idle", map[string]any{"name": "snap-a", "pid": shared})
		connect(t, m.sock).hi("snap-b", "idle", map[string]any{"name": "snap-b", "pid": shared})
		// Trigger a single compaction containing both snap-a (PIDSeq 1) and snap-b (PIDSeq 2).
		m.d.mu.Lock()
		compactAt = 1
		m.d.mu.Unlock()
		peer(t, m.sock, "compact-trigger")
		m.stop()

		snapInfo, err := os.Stat(filepath.Join(m.dir, "state.json"))
		require(t, err == nil && snapInfo.Size() > 0, "expected compacted state.json: %v", err)
		logInfo, err := os.Stat(filepath.Join(m.dir, "state.log"))
		require(t, err == nil && logInfo.Size() == 0, "expected empty state.log after compaction, got size %d err=%v", logInfo.Size(), err)

		m.start()
		m.d.mu.Lock()
		loadedSeq := m.d.pidSeq
		bSeq := m.d.agents["snap-b"].PIDSeq
		m.d.mu.Unlock()
		require(t, loadedSeq >= 2 && loadedSeq == bSeq, "snapshot reload lost pidSeq: pidSeq=%d snap-b=%d", loadedSeq, bSeq)

		for range 16 {
			_, got := bind(t, m.sock, map[string]any{"pids": []int{shared}})
			require(t, got.Session == "snap-b", "after snapshot reload, byPID resolved to %+v", got)
		}
		connect(t, m.sock).hi("snap-a", "idle", map[string]any{"pid": shared})
		m.d.mu.Lock()
		aSeq := m.d.agents["snap-a"].PIDSeq
		m.d.mu.Unlock()
		require(t, aSeq > bSeq, "reclaim after snapshot did not advance pidSeq: a=%d b=%d", aSeq, bSeq)
		for range 16 {
			_, got := bind(t, m.sock, map[string]any{"pids": []int{shared}})
			require(t, got.Session == "snap-a", "after reclaim post-snapshot, byPID resolved to %+v", got)
		}
	})

	t.Run("equal pidSeq tie-breaker for v1.5.1 upgrade", func(t *testing.T) {
		t0 := time.Date(2026, 2, 1, 12, 0, 0, 0, time.UTC)
		older := &agent{Session: "sess-z", PIDSeq: 0, LastHello: t0}
		newer := &agent{Session: "sess-a", PIDSeq: 0, LastHello: t0.Add(time.Second)}
		sameTimeA := &agent{Session: "sess-a", PIDSeq: 0, LastHello: t0}
		sameTimeB := &agent{Session: "sess-b", PIDSeq: 0, LastHello: t0}
		require(t, betterPIDHolder(newer, older, true, true), "newer LastHello should beat older when PIDSeq ties")
		require(t, !betterPIDHolder(older, newer, true, true), "older LastHello should not beat newer when PIDSeq ties")
		require(t, betterPIDHolder(sameTimeB, sameTimeA, true, true), "larger Session should break equal LastHello/PIDSeq tie")
		require(t, !betterPIDHolder(sameTimeA, sameTimeB, true, true), "smaller Session should not beat larger when LastHello/PIDSeq tie")

		// End-to-end reload from a v1.5.1 snapshot (pid_seq omitted -> 0).
		m := boot(t)
		p := holdPID(t)
		m.stop()
		nowUTC := time.Now().UTC()
		v151Snap := snapshot{
			Seq: 5,
			Agents: map[string]*agent{
				"legacy-old": {Session: "legacy-old", Name: "legacy-old", Harness: "pi", PID: p.Process.Pid, State: "idle", Since: nowUTC, LastHello: nowUTC.Add(-time.Minute)},
				"legacy-new": {Session: "legacy-new", Name: "legacy-new", Harness: "pi", PID: p.Process.Pid, State: "idle", Since: nowUTC, LastHello: nowUTC},
			},
		}
		raw, err := json.Marshal(v151Snap)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(m.dir, "state.json"), raw, 0o600))
		must(t, os.WriteFile(filepath.Join(m.dir, "state.log"), nil, 0o600))
		m.start()
		for range 16 {
			_, got := bind(t, m.sock, map[string]any{"pids": []int{p.Process.Pid}})
			require(t, got.Session == "legacy-new", "v1.5.1 upgrade LastHello tie-break resolved to %+v", got)
		}

		// Equal LastHello and PIDSeq=0 breaks ties deterministically by Session.
		m.stop()
		v151Snap.Agents["legacy-old"].LastHello = nowUTC
		raw, err = json.Marshal(v151Snap)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(m.dir, "state.json"), raw, 0o600))
		m.start()
		for range 16 {
			_, got := bind(t, m.sock, map[string]any{"pids": []int{p.Process.Pid}})
			require(t, got.Session == "legacy-old", "v1.5.1 upgrade Session tie-break resolved to %+v, want legacy-old (> legacy-new)", got)
		}
	})
}

func TestWaiterLifecycleIdleOnlyAndOffline(t *testing.T) {
	waitGrace := func(m *mesh, session string) {
		m.t.Helper()
		eventually(m.t, session+" waiting in idle_only grace", func() bool {
			m.d.mu.Lock()
			defer m.d.mu.Unlock()
			return slices.ContainsFunc(m.d.waiters, func(w *waiter) bool {
				return w.client.agent.Session == session && w.idleOnly && w.waitIdle
			})
		})
	}
	waitIdleActive := func(m *mesh, session string) {
		m.t.Helper()
		eventually(m.t, session+" active idle_only waiter", func() bool {
			m.d.mu.Lock()
			defer m.d.mu.Unlock()
			return slices.ContainsFunc(m.d.waiters, func(w *waiter) bool {
				return w.client.agent.Session == session && w.idleOnly && !w.waitIdle
			})
		})
	}

	t.Run("idle_only cancelled on busy without touching general waiter", func(t *testing.T) {
		oldGrace := idleGrace
		idleGrace = 80 * time.Millisecond
		t.Cleanup(func() { idleGrace = oldGrace })

		m := boot(t)
		alice, bob := peer(t, m.sock, "alice"), peer(t, m.sock, "bob")

		// General waiter (meshPull / inbox --wait) stays parked across hello{State:"busy"} and hello{State:"waiting"}.
		gen, _ := bind(t, m.sock, map[string]any{"session": "alice"})
		gen.request("inbox", map[string]any{"wait_ms": 5000})
		m.waiting("alice", "")
		alice.hi("alice", "busy", nil)
		alice.hi("alice", "waiting", nil)
		bob.mail("alice", "still waiting")
		got := answered(t, gen)
		require(t, bodies(got) == "still waiting" && !got.Offline, "general waiter disrupted by busy/waiting: %+v", got)
		gen.ack(got.Messages[0].ID)

		// Idle-only waiter on busy/waiting agent waits out grace without delivering queued mail, then returns empty.
		for _, st := range []string{"busy", "waiting"} {
			alice.hi("alice", st, nil)
			bob.mail("alice", "for "+st+" turn")
			idleLate, _ := bind(t, m.sock, map[string]any{"session": "alice"})
			start := time.Now()
			res := idleLate.inbox(map[string]any{"wait_ms": 5000, "idle_only": true})
			require(t, len(res.Messages) == 0 && !res.Offline && time.Since(start) >= 50*time.Millisecond && time.Since(start) < time.Second,
				"idle_only on %s agent: %+v after %v", st, res, time.Since(start))
			drained := alice.inbox(nil)
			require(t, bodies(drained) == "for "+st+" turn", "idle_only stole %s turn mail: %+v", st, drained)
			alice.ack(drained.Messages[0].ID)
		}

		// When idle, idle_only waiter parks alongside an exact-reply waiter; hello{State:"busy"} and
		// hello{State:"waiting"} cancel ONLY the idle_only waiter (offline:false) and leave the reply waiter intact.
		for _, trigger := range []string{"busy", "waiting"} {
			alice.hi("alice", "idle", nil)
			asked := alice.mail("bob", "q-"+trigger)
			replyWaiter, _ := bind(t, m.sock, map[string]any{"session": "alice"})
			replyWaiter.request("inbox", map[string]any{"wait_ms": 5000, "reply_to": asked})
			m.waiting("alice", asked)

			idleWaiter, _ := bind(t, m.sock, map[string]any{"session": "alice"})
			idleWaiter.request("inbox", map[string]any{"wait_ms": 5000, "idle_only": true})
			waitIdleActive(m, "alice")

			alice.hi("alice", trigger, nil)
			idleRes := answered(t, idleWaiter)
			require(t, len(idleRes.Messages) == 0 && !idleRes.Offline, "idle_only cancel on %s: %+v", trigger, idleRes)

			bob.ok("send", map[string]any{"to": "alice", "body": "a-" + trigger, "reply_to": asked})
			replyRes := answered(t, replyWaiter)
			require(t, bodies(replyRes) == "a-"+trigger && !replyRes.Offline, "reply waiter affected by %s: %+v", trigger, replyRes)
		}
	})

	t.Run("idle_only grace handles parallel Stop race", func(t *testing.T) {
		oldGrace := idleGrace
		idleGrace = 2 * time.Second
		t.Cleanup(func() { idleGrace = oldGrace })

		t.Run("already-queued mail delivered once Stop sets idle", func(t *testing.T) {
			m := boot(t)
			alice, bob := peer(t, m.sock, "alice"), peer(t, m.sock, "bob")
			alice.hi("alice", "busy", nil)
			bob.mail("alice", "queued before stop")

			idleWaiter, _ := bind(t, m.sock, map[string]any{"session": "alice"})
			idleWaiter.request("inbox", map[string]any{"wait_ms": 5000, "idle_only": true})
			waitGrace(m, "alice")

			// Must not deliver while still busy, even when additional mail arrives during grace.
			bob.mail("alice", "queued during grace")
			time.Sleep(40 * time.Millisecond)
			m.d.mu.Lock()
			stillInGrace := slices.ContainsFunc(m.d.waiters, func(w *waiter) bool { return w.client.agent.Session == "alice" && w.waitIdle })
			m.d.mu.Unlock()
			require(t, stillInGrace, "grace waiter exited or delivered while agent was still busy")

			alice.hi("alice", "idle", nil)
			got := answered(t, idleWaiter)
			require(t, bodies(got) == "queued before stop,queued during grace" && !got.Offline, "grace delivery after idle: %+v", got)
		})

		t.Run("transitions seamlessly into idle wait for later mail", func(t *testing.T) {
			old := idleGrace
			idleGrace = 100 * time.Millisecond
			t.Cleanup(func() { idleGrace = old })

			m := boot(t)
			alice, bob := peer(t, m.sock, "alice"), peer(t, m.sock, "bob")
			alice.hi("alice", "busy", nil)

			idleWaiter, _ := bind(t, m.sock, map[string]any{"session": "alice"})
			idleWaiter.request("inbox", map[string]any{"wait_ms": 5000, "idle_only": true})
			waitGrace(m, "alice")

			alice.hi("alice", "idle", nil)
			waitIdleActive(m, "alice")

			// Must remain parked past the original idleGrace window for the remaining wait_ms.
			time.Sleep(140 * time.Millisecond)
			bob.mail("alice", "later mail")
			got := answered(t, idleWaiter)
			require(t, bodies(got) == "later mail" && !got.Offline, "transitioned idle waiter got: %+v", got)
		})

		t.Run("wait_ms caps grace window", func(t *testing.T) {
			m := boot(t)
			alice := peer(t, m.sock, "alice")
			alice.hi("alice", "busy", nil)
			idleWaiter, _ := bind(t, m.sock, map[string]any{"session": "alice"})
			start := time.Now()
			res := idleWaiter.inbox(map[string]any{"wait_ms": 60, "idle_only": true})
			require(t, len(res.Messages) == 0 && !res.Offline && time.Since(start) < 500*time.Millisecond,
				"grace ignored wait_ms cap: %+v after %v", res, time.Since(start))
		})

		t.Run("new busy or waiting hello cancels grace immediately", func(t *testing.T) {
			for _, trigger := range []string{"busy", "waiting"} {
				m := boot(t)
				alice, bob := peer(t, m.sock, "alice"), peer(t, m.sock, "bob")
				alice.hi("alice", "busy", nil)
				bob.mail("alice", "keep queued")

				idleWaiter, _ := bind(t, m.sock, map[string]any{"session": "alice"})
				start := time.Now()
				idleWaiter.request("inbox", map[string]any{"wait_ms": 5000, "idle_only": true})
				waitGrace(m, "alice")

				alice.hi("alice", trigger, nil)
				got := answered(t, idleWaiter)
				require(t, len(got.Messages) == 0 && !got.Offline && time.Since(start) < 500*time.Millisecond,
					"grace not cancelled immediately on %s: %+v after %v", trigger, got, time.Since(start))
				require(t, bodies(alice.inbox(nil)) == "keep queued", "cancelled grace waiter stole mail")
			}
		})

		t.Run("offline during grace returns offline true", func(t *testing.T) {
			// bye cancels grace immediately with offline: true.
			m := boot(t)
			alice := peer(t, m.sock, "alice")
			alice.hi("alice", "busy", nil)
			idleWaiter, _ := bind(t, m.sock, map[string]any{"session": "alice"})
			start := time.Now()
			idleWaiter.request("inbox", map[string]any{"wait_ms": 5000, "idle_only": true})
			waitGrace(m, "alice")
			alice.ok("bye", nil)
			got := answered(t, idleWaiter)
			require(t, len(got.Messages) == 0 && got.Offline && time.Since(start) < 500*time.Millisecond,
				"bye during grace: %+v after %v", got, time.Since(start))

			// Dead PID detected when grace expires returns offline: true.
			old := idleGrace
			idleGrace = 100 * time.Millisecond
			t.Cleanup(func() { idleGrace = old })
			sleep := holdPID(t)
			vic := peer(t, m.sock, "vic")
			vic.hi("vic", "busy", map[string]any{"pid": sleep.Process.Pid})
			vicWait, _ := bind(t, m.sock, map[string]any{"session": "vic"})
			vicWait.request("inbox", map[string]any{"wait_ms": 5000, "idle_only": true})
			waitGrace(m, "vic")
			must(t, sleep.Process.Kill())
			_ = sleep.Wait()
			deadRes := answered(t, vicWait)
			require(t, len(deadRes.Messages) == 0 && deadRes.Offline, "dead pid during grace: %+v", deadRes)
		})

		t.Run("displaced grace waiter stays cancelled if idle arrives immediately", func(t *testing.T) {
			m := boot(t)
			alice, bob := peer(t, m.sock, "alice"), peer(t, m.sock, "bob")
			alice.hi("alice", "busy", nil)
			bob.mail("alice", "for winner")

			w1, _ := bind(t, m.sock, map[string]any{"session": "alice"})
			w1.request("inbox", map[string]any{"wait_ms": 5000, "idle_only": true})
			waitGrace(m, "alice")

			w2, _ := bind(t, m.sock, map[string]any{"session": "alice"})
			// Hold mu so w1 cannot reacquire before w2 displaces it and Stop sets idle.
			m.d.mu.Lock()
			m.d.endWaiters(func(o *waiter) bool { return o.client.agent.Session == "alice" && o.waitIdle }, false)
			stopper := &client{d: m.d}
			_, err := stopper.hello(json.RawMessage(`{"protocol":3,"session":"alice","harness":"pi","state":"idle"}`))
			must(t, err)
			m.d.mu.Unlock()

			got1 := answered(t, w1)
			require(t, len(got1.Messages) == 0 && !got1.Offline, "displaced grace waiter resurrected: %+v", got1)
			got2 := w2.inbox(map[string]any{"wait_ms": 5000, "idle_only": true})
			require(t, bodies(got2) == "for winner", "mail lost after displaced grace waiter: %+v", got2)
		})
	})

	t.Run("offline flag semantics", func(t *testing.T) {
		m := boot(t)
		sam, tina := peer(t, m.sock, "sam"), peer(t, m.sock, "tina")

		// Timeout -> offline: false (and omitted on wire).
		raw := sam.ok("inbox", map[string]any{"wait_ms": 30})
		require(t, !strings.Contains(string(raw), `"offline"`), "timeout included offline field: %s", raw)

		// Displacement -> offline: false.
		first, _ := bind(t, m.sock, map[string]any{"session": "sam"})
		first.request("inbox", map[string]any{"wait_ms": 5000})
		m.waiting("sam", "")
		second, _ := bind(t, m.sock, map[string]any{"session": "sam"})
		second.request("inbox", map[string]any{"wait_ms": 5000})
		disp := answered(t, first)
		require(t, len(disp.Messages) == 0 && !disp.Offline, "displaced waiter got offline=true: %+v", disp)

		// Bye -> offline: true.
		sam.ok("bye", nil)
		ended := answered(t, second)
		require(t, len(ended.Messages) == 0 && ended.Offline, "bye waiter did not set offline=true: %+v", ended)

		// Already-offline wait -> offline: true; non-blocking inbox -> offline: false.
		tina.mail("sam", "queued")
		offWait := sam.inbox(map[string]any{"wait_ms": 5000})
		require(t, len(offWait.Messages) == 0 && offWait.Offline, "offline wait: %+v", offWait)
		nonBlock := sam.inbox(nil)
		require(t, bodies(nonBlock) == "queued" && !nonBlock.Offline, "non-blocking offline inbox: %+v", nonBlock)

		// Dead PID while waiting -> offline: true on wake.
		sleep := holdPID(t)
		vic := peer(t, m.sock, "vic")
		vic.hi("vic", "idle", map[string]any{"pid": sleep.Process.Pid})
		vicWait, _ := bind(t, m.sock, map[string]any{"session": "vic"})
		vicWait.request("inbox", map[string]any{"wait_ms": 5000})
		m.waiting("vic", "")
		must(t, sleep.Process.Kill())
		_ = sleep.Wait()
		eventually(t, "vic offline on dead pid", func() bool { return tina.list()["vic"].State == "offline" })
		tina.mail("vic", "after dead pid")
		deadRes := answered(t, vicWait)
		require(t, len(deadRes.Messages) == 0 && deadRes.Offline, "dead-pid waiter did not set offline=true: %+v", deadRes)
	})
}

func TestHelloCoalescing(t *testing.T) {
	k := freeze(t)
	m := boot(t)
	ada := connect(t, m.sock)

	seq := func() int64 {
		m.d.mu.Lock()
		defer m.d.mu.Unlock()
		return m.d.seq
	}
	logSize := func() int64 {
		fi, err := os.Stat(filepath.Join(m.dir, "state.log"))
		must(t, err)
		return fi.Size()
	}

	// TTL=60 -> coalesce window is min(5m, 30s) = 30s.
	ada.hi("ada", "busy", map[string]any{"name": "ada", "ttl": 60})
	s0, sz0 := seq(), logSize()

	k.Advance(10 * time.Second)
	ada.hi("ada", "busy", map[string]any{"ttl": 60})
	require(t, seq() == s0 && logSize() == sz0, "no-op hello at +10s wrote to WAL")

	k.Advance(19 * time.Second) // +29s since last persist
	ada.hi("ada", "busy", map[string]any{"ttl": 60})
	require(t, seq() == s0 && logSize() == sz0, "no-op hello at +29s wrote to WAL")

	// In-memory LastHello was updated at +29s, so +50s later (+79s total) TTL=60 is still busy.
	k.Advance(50 * time.Second)
	require(t, ada.list()["ada"].State == "busy", "coalesced hello did not refresh in-memory LastHello")

	// Now +79s >= 30s since last persist: next no-op hello persists.
	ada.hi("ada", "busy", map[string]any{"ttl": 60})
	s1, sz1 := seq(), logSize()
	require(t, s1 == s0+1 && sz1 > sz0, "hello past coalesce window did not persist: seq %d->%d size %d->%d", s0, s1, sz0, sz1)

	// State, name, TTL, PID, intro, and harness changes persist immediately within the window.
	k.Advance(5 * time.Second)
	ada.hi("ada", "idle", map[string]any{"ttl": 60})
	require(t, seq() == s1+1, "state change did not persist immediately")
	s1 = seq()

	k.Advance(5 * time.Second)
	ada.hi("ada", "idle", map[string]any{"name": "ada-two", "ttl": 60})
	require(t, seq() == s1+1, "name change did not persist immediately")
	s1 = seq()

	k.Advance(5 * time.Second)
	ada.hi("ada", "idle", map[string]any{"ttl": 120})
	require(t, seq() == s1+1, "ttl change did not persist immediately")
	s1 = seq()

	k.Advance(5 * time.Second)
	ada.hi("ada", "idle", map[string]any{"ttl": 120, "pid": os.Getpid()})
	require(t, seq() == s1+1, "pid change did not persist immediately")
	s1 = seq()

	k.Advance(5 * time.Second)
	ada.hi("ada", "idle", map[string]any{"ttl": 120, "intro": true})
	require(t, seq() == s1+1, "intro change did not persist immediately")
	s1 = seq()

	k.Advance(5 * time.Second)
	ada.hi("ada", "idle", map[string]any{"ttl": 120, "harness": "claude"})
	require(t, seq() == s1+1, "harness change did not persist immediately")

	// TTL=0 -> coalesce window is 5m.
	ben := connect(t, m.sock)
	ben.hi("ben", "idle", map[string]any{"name": "ben"})
	bs0 := seq()
	k.Advance(4*time.Minute + 59*time.Second)
	ben.hi("ben", "idle", nil)
	require(t, seq() == bs0, "ttl=0 no-op hello at 4m59s wrote to WAL")
	k.Advance(time.Second)
	ben.hi("ben", "idle", nil)
	require(t, seq() == bs0+1, "ttl=0 no-op hello at 5m did not persist")

	// Reclaiming a shared PID persists immediately even within the coalesce window.
	pid := os.Getpid()
	ben.hi("ben", "idle", map[string]any{"pid": pid})
	ada.hi("ada", "idle", map[string]any{"ttl": 120, "harness": "claude", "pid": pid})
	bs1 := seq()
	k.Advance(5 * time.Second)
	ben.hi("ben", "idle", map[string]any{"pid": pid})
	require(t, seq() == bs1+1, "reclaiming shared pid did not persist immediately")

	// Graceful stop flushes coalesced LastHello so restart preserves the updated heartbeat.
	t.Run("graceful stop flushes coalesced LastHello", func(t *testing.T) {
		m := boot(t)
		c := connect(t, m.sock)
		t0 := k.Now()
		c.hi("flush-me", "busy", map[string]any{"name": "flush-me", "ttl": 60})
		m.d.mu.Lock()
		seqBefore := m.d.seq
		m.d.mu.Unlock()

		k.Advance(25 * time.Second) // inside min(5m, 30s) coalesce window
		c.hi("flush-me", "busy", map[string]any{"ttl": 60})
		m.d.mu.Lock()
		seqAfter := m.d.seq
		m.d.mu.Unlock()
		require(t, seqAfter == seqBefore, "expected hello at +25s to coalesce")

		m.stop()
		m.start()
		m.d.mu.Lock()
		loaded := m.d.agents["flush-me"].LastHello
		m.d.mu.Unlock()
		require(t, loaded.Equal(t0.Add(25*time.Second)), "graceful stop dropped coalesced LastHello: got %v, want %v", loaded, t0.Add(25*time.Second))

		// +50s past the coalesced hello (+75s past t0): still busy because TTL=60s counts from +25s.
		k.Advance(50 * time.Second)
		watcher := connect(t, m.sock)
		require(t, watcher.list()["flush-me"].State == "busy", "TTL expired from stale pre-coalesce LastHello")
		k.Advance(11 * time.Second)
		require(t, watcher.list()["flush-me"].State == "unknown", "TTL did not expire after +61s past flushed LastHello")
	})
}

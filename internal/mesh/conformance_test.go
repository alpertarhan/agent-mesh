package mesh

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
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
	if dir == "" {
		os.Exit(m.Run())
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
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type reply struct {
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
	JSONRPC string          `json:"jsonrpc"`
}

func (c *conn) write(line []byte) {
	c.t.Helper()
	if _, err := c.nc.Write(append(line, '\n')); err != nil {
		c.t.Fatalf("write: %v", err)
	}
}

// request writes one request and returns its id as the answer carries it.
func (c *conn) request(method string, params any) string {
	c.t.Helper()
	c.id++
	b, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	must(c.t, err)
	c.write(b)
	return strconv.FormatInt(c.id, 10)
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

func (c *conn) call(method string, params any) (json.RawMessage, *rpcError) {
	c.t.Helper()
	id := c.request(method, params)
	r := c.recv()
	if string(r.ID) != id {
		c.t.Fatalf("%s: answered id %s, want %s", method, r.ID, id)
	}
	return r.Result, r.Error
}

// ask is call for goroutines, where no helper may stop the goroutine.
func (c *conn) ask(method string, params any) (json.RawMessage, error) {
	id := c.request(method, params)
	line, err := c.r.ReadBytes('\n')
	var r reply
	if err == nil {
		err = json.Unmarshal(line, &r)
	}
	if err != nil {
		return nil, err
	}
	if r.Error != nil {
		return nil, fmt.Errorf("%s: %d %s", method, r.Error.Code, r.Error.Message)
	}
	if string(r.ID) != id {
		return nil, fmt.Errorf("answered id %s, want %s", r.ID, id)
	}
	return r.Result, nil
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
	Session string `json:"session"`
	Name    string `json:"name"`
	Intro   bool   `json:"intro"`
}

// hi says hello for a session (none when empty) and returns what the daemon decided.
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

func (c *conn) mail(to, body string) string {
	c.t.Helper()
	var r struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(c.ok("send", map[string]any{"to": to, "body": body}), &r); err != nil || r.ID == "" {
		c.t.Fatalf("send answered %q, %v", r.ID, err)
	}
	return r.ID
}

type message struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	At      string `json:"at"`
	Body    string `json:"body"`
	ReplyTo string `json:"reply_to"`
	Ask     bool   `json:"ask"`
}

type batch struct {
	Messages []message `json:"messages"`
	More     bool      `json:"more"`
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
	c.nc.SetReadDeadline(time.Now().Add(2 * time.Second))
	var b batch
	must(t, json.Unmarshal(c.recv().Result, &b))
	return b
}

func (c *conn) ack(ids ...string) {
	c.t.Helper()
	c.ok("ack", map[string]any{"ids": ids})
}

type agentState struct {
	Name    string    `json:"name"`
	Harness string    `json:"harness"`
	State   string    `json:"state"`
	Since   time.Time `json:"since"`
}

func (c *conn) list() map[string]agentState {
	c.t.Helper()
	var r struct {
		Agents []agentState `json:"agents"`
	}
	must(c.t, json.Unmarshal(c.ok("list", nil), &r))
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

func boot(t *testing.T) *mesh {
	t.Helper()
	m := &mesh{t: t, dir: filepath.Join(t.TempDir(), "mesh")}
	m.sock = filepath.Join(m.dir, "mesh.sock")
	m.start()
	t.Cleanup(func() { m.d.Close(); m.d.Wait() })
	return m
}

func (m *mesh) start() {
	m.t.Helper()
	d, err := Start(m.sock, m.dir)
	if err != nil {
		m.t.Fatalf("start on %s: %v", m.dir, err)
	}
	m.d = d
}

func (m *mesh) stop() {
	m.t.Helper()
	must(m.t, m.d.Close())
	must(m.t, m.d.Wait())
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (k *clock) Now() time.Time {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.t
}

func (k *clock) Advance(d time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.t = k.t.Add(d)
}

func freeze(t *testing.T) *clock {
	t.Helper()
	old := now
	k := &clock{t: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	now = k.Now
	t.Cleanup(func() { now = old })
	return k
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); !done(); {
		if time.Now().After(deadline) {
			t.Fatalf("still waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

var nameRE = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

func tree(dir string) string {
	var s []string
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		info, _ := d.Info()
		s = append(s, fmt.Sprintf("%s %o %d %v\n", filepath.Base(path), info.Mode().Perm(), info.Size(), d.Type()))
		return nil
	})
	return strings.Join(s, "")
}

func TestStartSecuresTheSocketAndRefusesUnsafePaths(t *testing.T) {
	m := boot(t)
	for path, want := range map[string]fs.FileMode{m.dir: 0o700, m.sock: 0o600} {
		got, err := os.Stat(path)
		must(t, err)
		if got.Mode().Perm() != want {
			t.Fatalf("%s has mode %o, want %o", path, got.Mode().Perm(), want)
		}
	}
	m.stop()
	for _, tc := range []struct {
		name  string
		plant func(t *testing.T, dir, sock string)
	}{
		{"a directory others can reach", func(t *testing.T, dir, _ string) { must(t, os.Chmod(dir, 0o755)) }},
		{"a file at the socket path", func(t *testing.T, _, sock string) { must(t, os.WriteFile(sock, []byte("mine"), 0o600)) }},
		{"a symlink at the socket path", func(t *testing.T, dir, sock string) {
			must(t, os.WriteFile(filepath.Join(dir, "target"), []byte("mine"), 0o600))
			must(t, os.Symlink(filepath.Join(dir, "target"), sock))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "mesh")
			must(t, os.Mkdir(dir, 0o700))
			sock := filepath.Join(dir, "mesh.sock")
			tc.plant(t, dir, sock)
			before := tree(dir)
			if d, err := Start(sock, dir); err == nil {
				d.Close()
				t.Fatal("started")
			}
			if after := tree(dir); after != before {
				t.Fatalf("the refused start changed the directory:\n%sto\n%s", before, after)
			}
		})
	}
}

func TestOneDaemonPerDirectory(t *testing.T) {
	m := boot(t)
	other := filepath.Join(t.TempDir(), "other.sock")
	if d, err := Start(other, m.dir); err == nil {
		d.Close()
		t.Fatal("a second daemon started on the same state directory")
	}
	if _, err := os.Stat(other); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the refused daemon left its socket behind: %v", err)
	}
	if d, err := Start(m.sock, filepath.Join(t.TempDir(), "elsewhere")); err == nil {
		d.Close()
		t.Fatal("a second daemon listened on a live socket")
	}
	m.stop()
	m.start()
}

func TestTransport(t *testing.T) {
	m := boot(t)
	t.Run("malformed lines", func(t *testing.T) {
		c := connect(t, m.sock)
		for _, tc := range []struct {
			line, id string
			code     int
		}{
			{"not json", "null", parseError},
			{"[1, 2]", "null", invalidRequest},
			{`{"jsonrpc":"2.0","id":1,"method":123}`, "1", invalidRequest},
			{`{"jsonrpc":"2.0","id":"two","method":"nope"}`, `"two"`, methodNotFound},
			{`{"jsonrpc":"2.0","id":3,"method":"list","params":[]}`, "3", invalidParams},
			{`{"jsonrpc":"2.0","id":4,"method":"hello","params":{"protocol":3,"session":42,"harness":"pi"}}`, "4", invalidParams},
		} {
			c.write([]byte(tc.line))
			r := c.recv()
			if string(r.ID) != tc.id || r.Error == nil || r.Error.Code != tc.code {
				t.Fatalf("%q: got id %s error %+v, want id %s error %d", tc.line, r.ID, r.Error, tc.id, tc.code)
			}
		}
		c.write([]byte(`{"jsonrpc":"2.0","method":"list","params":{}}`))
		if id := c.request("list", nil); string(c.recv().ID) != id {
			t.Fatal("the notification was answered")
		}
	})
	t.Run("line limit", func(t *testing.T) {
		c := connect(t, m.sock)
		padded := func(size int) string {
			const head = `{"jsonrpc":"2.0","id":7,"method":"list","params":{},"pad":"`
			return head + strings.Repeat("x", size-len(head)-2) + `"}`
		}
		c.write([]byte(padded(65536)))
		if r := c.recv(); string(r.ID) != "7" || r.Error != nil {
			t.Fatalf("a line of 65,536 bytes: id %s error %+v", r.ID, r.Error)
		}
		c.write([]byte(padded(65537)))
		if r := c.recv(); r.Error == nil || r.Error.Code != tooLarge {
			t.Fatalf("a line of 65,537 bytes: %+v", r)
		}
	})
	t.Run("in order", func(t *testing.T) {
		c := peer(t, m.sock, "alice")
		start := time.Now()
		inboxID := c.request("inbox", map[string]any{"wait_ms": 300})
		listID := c.request("list", nil)
		if r := c.recv(); string(r.ID) != inboxID || time.Since(start) < 250*time.Millisecond {
			t.Fatalf("answered id %s after %v, want the waiting inbox %s first", r.ID, time.Since(start), inboxID)
		}
		if r := c.recv(); string(r.ID) != listID {
			t.Fatalf("answered id %s, want %s", r.ID, listID)
		}
	})
	t.Run("needs hello", func(t *testing.T) {
		c := connect(t, m.sock)
		for method, params := range map[string]any{
			"send":  map[string]any{"to": "a", "body": "x"},
			"inbox": nil,
			"ack":   map[string]any{"ids": []string{"x"}},
			"bye":   nil,
		} {
			c.fail(method, params, notRegistered)
		}
		c.ok("list", nil)
	})
}

func TestHello(t *testing.T) {
	m := boot(t)
	alice := peer(t, m.sock, "alice")
	t.Run("rejects", func(t *testing.T) {
		base := func(edit func(map[string]any)) map[string]any {
			p := map[string]any{"protocol": 3, "session": "s", "harness": "pi"}
			edit(p)
			return p
		}
		for _, tc := range []struct {
			name   string
			params map[string]any
			code   int
		}{
			{"no protocol", base(func(p map[string]any) { delete(p, "protocol") }), invalidParams},
			{"protocol as text", base(func(p map[string]any) { p["protocol"] = "3" }), invalidParams},
			{"protocol 2", base(func(p map[string]any) { p["protocol"] = 2 }), wrongProtocol},
			{"no harness", base(func(p map[string]any) { delete(p, "harness") }), invalidParams},
			{"no session", base(func(p map[string]any) { delete(p, "session") }), invalidParams},
			{"empty session", base(func(p map[string]any) { p["session"] = "" }), invalidParams},
			{"session over 128 bytes", base(func(p map[string]any) { p["session"] = strings.Repeat("s", 129) }), invalidParams},
			{"session with a newline", base(func(p map[string]any) { p["session"] = "s\n" }), invalidParams},
			{"state spelled otherwise", base(func(p map[string]any) { p["state"] = "online" }), invalidParams},
		} {
			t.Run(tc.name, func(t *testing.T) {
				e := connect(t, m.sock).fail("hello", tc.params, tc.code)
				if tc.code == wrongProtocol {
					var d struct {
						Protocol int `json:"protocol"`
					}
					if json.Unmarshal(e.Data, &d) != nil || d.Protocol != 3 {
						t.Fatalf("data.protocol is %s, want 3", e.Data)
					}
				}
				if got := alice.list(); len(got) != 1 {
					t.Fatalf("a refused hello changed the agents: %+v", got)
				}
			})
		}
		long := connect(t, m.sock)
		if got := long.hi(strings.Repeat("s", 128), "", map[string]any{"name": strings.Repeat("a", 32)}); got.Name != strings.Repeat("a", 32) {
			t.Fatalf("a session of 128 bytes with a name of 32 characters: %+v", got)
		}
	})
	t.Run("names", func(t *testing.T) {
		one := connect(t, m.sock)
		if got := one.hi("s1", "", map[string]any{"name": "Alice Smith"}); got.Name != "alice-smith" {
			t.Fatalf("the wish became %q", got.Name)
		}
		two := connect(t, m.sock)
		if got := two.hi("s2", "", map[string]any{"name": "ALICE_SMITH"}); got.Name != "alice-smith-2" {
			t.Fatalf("a held name became %q", got.Name)
		}
		three := connect(t, m.sock)
		if got := three.hi("s3", "", map[string]any{"name": strings.Repeat("w", 40)}); got.Name != strings.Repeat("w", 32) {
			t.Fatalf("a long wish became %q", got.Name)
		}
		if got := three.hi("s3", "", nil); got.Name != strings.Repeat("w", 32) {
			t.Fatalf("a hello without a wish renamed the agent to %q", got.Name)
		}
		if picked := connect(t, m.sock).hi("s4", "", nil).Name; !nameRE.MatchString(picked) {
			t.Fatalf("picked %q", picked)
		}
		if agents := alice.list(); len(agents) != 6 || agents["alice-smith"].Harness != "pi" {
			t.Fatalf("listed %+v", agents)
		}
		if got := one.hi("s1", "", map[string]any{"name": "alicia"}); got.Name != "alicia" {
			t.Fatalf("a new wish gave %q", got.Name)
		}
		if got := two.hi("s2", "", map[string]any{"name": "alice-smith"}); got.Name != "alice-smith" {
			t.Fatalf("the freed name stayed taken: %q", got.Name)
		}
	})
	t.Run("binds", func(t *testing.T) {
		self, parent := os.Getpid(), os.Getppid()
		connect(t, m.sock).hi("g", "", map[string]any{"name": "gina", "pid": self})
		hal := connect(t, m.sock)
		hal.hi("h", "", map[string]any{"name": "hal", "pid": parent})
		bind := func(params map[string]any) (*conn, identity) {
			t.Helper()
			params["protocol"] = 3
			c := connect(t, m.sock)
			var r identity
			must(t, json.Unmarshal(c.ok("hello", params), &r))
			return c, r
		}
		if _, got := bind(map[string]any{"pids": []int{parent + 1, parent, self}}); got.Name != "hal" || got.Session != "h" {
			t.Fatalf("bound to %+v, want hal: the nearest ancestor comes first", got)
		}
		bySession, got := bind(map[string]any{"session": "g"})
		if got.Name != "gina" {
			t.Fatalf("bound by session to %+v", got)
		}
		bySession.mail("hal", "from gina")
		if got := hal.inbox(nil); bodies(got) != "from gina" || got.Messages[0].From != "gina" {
			t.Fatalf("hal got %+v", got)
		}
		connect(t, m.sock).hi("late", "", map[string]any{"name": "late", "pid": parent})
		if _, got := bind(map[string]any{"pids": []int{parent}}); got.Name != "late" {
			t.Fatalf("a pid still belonged to the agent that registered it first: %+v", got)
		}
		hal.ok("bye", nil)
		again := connect(t, m.sock)
		again.ok("hello", map[string]any{"protocol": 3, "session": "h"})
		if got := connect(t, m.sock).list()["hal"].State; got != "offline" {
			t.Fatalf("a bind after bye brought the agent back: %s", got)
		}
		none := connect(t, m.sock)
		none.fail("hello", map[string]any{"protocol": 3, "pids": []int{parent + 1, parent + 2}}, unknownAgent)
		none.fail("hello", map[string]any{"protocol": 3, "session": "nobody"}, unknownAgent)
	})
	t.Run("live", func(t *testing.T) {
		watcher := peer(t, m.sock, "watcher")
		keen := connect(t, m.sock)
		keen.hi("keen", "", map[string]any{"name": "keen", "live": true})
		casual := peer(t, m.sock, "casual")
		keen.nc.Close()
		eventually(t, "keen offline", func() bool { return watcher.list()["keen"].State == "offline" })
		casual.nc.Close()
		if got := watcher.list()["casual"].State; got == "offline" {
			t.Fatal("closing a connection without live said bye")
		}
	})
}

func TestHelloIntro(t *testing.T) {
	m := boot(t)
	ask := map[string]any{"intro": true}
	c := connect(t, m.sock)
	if !c.hi("nia", "", ask).Intro {
		t.Fatal("the first asking hello got no introduction")
	}
	if c.hi("nia", "", ask).Intro {
		t.Fatal("the second asking hello got the introduction again")
	}
	m.stop()
	m.start()
	if connect(t, m.sock).hi("nia", "", ask).Intro {
		t.Fatal("a restart reintroduced the agent")
	}
}

func TestStateOverTime(t *testing.T) {
	k := freeze(t)
	m := boot(t)
	dora := connect(t, m.sock)
	t.Run("since and ttl", func(t *testing.T) {
		dora.hi("dora", "busy", map[string]any{"name": "dora"})
		busySince := dora.list()["dora"].Since
		if !busySince.Equal(k.Now()) {
			t.Fatalf("since %v, want %v", busySince, k.Now())
		}
		k.Advance(time.Minute)
		dora.hi("dora", "", nil)
		dora.hi("dora", "busy", nil)
		if got := dora.list()["dora"]; got.State != "busy" || !got.Since.Equal(busySince) {
			t.Fatalf("a hello that kept busy moved the agent to %+v", got)
		}
		k.Advance(time.Minute)
		dora.hi("dora", "waiting", map[string]any{"ttl": 60})
		if got := dora.list()["dora"]; got.State != "waiting" || !got.Since.Equal(k.Now()) {
			t.Fatalf("after waiting: %+v at %v", got, k.Now())
		}
		k.Advance(59 * time.Second)
		if got := dora.list()["dora"].State; got != "waiting" {
			t.Fatalf("the state expired a second early: %s", got)
		}
		k.Advance(2 * time.Second)
		eventually(t, "state unknown after the ttl", func() bool { return dora.list()["dora"].State == "unknown" })
		dora.hi("dora", "idle", nil)
		if got := dora.list()["dora"].State; got != "idle" {
			t.Fatalf("a hello after the ttl left the state %s", got)
		}
	})
	t.Run("offline", func(t *testing.T) {
		watcher := peer(t, m.sock, "watcher")
		fay := peer(t, m.sock, "fay")
		fay.hi("fay", "busy", nil)
		fay.nc.Close()
		k.Advance(11 * time.Hour)
		if got := watcher.list()["fay"].State; got != "busy" {
			t.Fatalf("after 11 hours fay is %s", got)
		}
		k.Advance(time.Hour + time.Minute)
		eventually(t, "fay offline after 12 hours", func() bool { return watcher.list()["fay"].State == "offline" })
		if got := watcher.list()["watcher"].State; got == "offline" {
			t.Fatal("an agent with an open connection went offline")
		}
		sleep := exec.Command("sleep", "30")
		must(t, sleep.Start())
		t.Cleanup(func() { sleep.Process.Release() })
		vic := peer(t, m.sock, "vic")
		vic.hi("vic", "idle", map[string]any{"pid": sleep.Process.Pid})
		alen := peer(t, m.sock, "alen")
		alen.hi("alen", "idle", map[string]any{"pid": os.Getpid()})
		must(t, sleep.Process.Kill())
		sleep.Wait()
		eventually(t, "vic offline once its pid is gone", func() bool { return watcher.list()["vic"].State == "offline" })
		if got := watcher.list()["alen"].State; got == "offline" {
			t.Fatal("an agent whose pid runs went offline")
		}
		alen.ok("bye", nil)
		if got := watcher.list()["alen"]; got.State != "offline" || !got.Since.Equal(k.Now()) {
			t.Fatalf("after bye: %+v at %v", got, k.Now())
		}
	})
	t.Run("gone after seven days", func(t *testing.T) {
		gail := peer(t, m.sock, "gail")
		hugo := peer(t, m.sock, "hugo")
		hugo.mail("gail", "old mail")
		k.Advance(7*24*time.Hour - time.Minute)
		if _, ok := hugo.list()["gail"]; !ok {
			t.Fatal("removed a minute early")
		}
		k.Advance(2 * time.Minute)
		eventually(t, "gail removed", func() bool { _, ok := hugo.list()["gail"]; return !ok })
		hugo.fail("send", map[string]any{"to": "gail", "body": "hi"}, unknownAgent)
		if got := gail.hi("gail", "idle", nil); got.Name != "gail" {
			t.Fatalf("the name stayed taken: %+v", got)
		}
		if got := gail.inbox(nil); len(got.Messages) != 0 {
			t.Fatalf("the mailbox outlived the agent: %+v", got.Messages)
		}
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
		{"a body over 4,000 bytes once indented", map[string]any{"to": "ivy", "body": strings.Repeat("a", 3999) + "\n"}, tooLarge},
		{"a body with a control character", map[string]any{"to": "ivy", "body": "a\x01b"}, invalidParams},
		{"a body with a carriage return", map[string]any{"to": "ivy", "body": "a\rb"}, invalidParams},
		{"an unknown agent", map[string]any{"to": "nobody", "body": "x"}, unknownAgent},
	} {
		t.Run(tc.name, func(t *testing.T) { jack.fail("send", tc.params, tc.code) })
	}
	// a body that is not UTF-8 is refused, not repaired: the raw line carries what Marshal would not
	jack.write([]byte("{\"jsonrpc\":\"2.0\",\"id\":900,\"method\":\"send\",\"params\":{\"to\":\"ivy\",\"body\":\"\xff\"}}"))
	if r := jack.recv(); string(r.ID) != "900" || r.Error == nil || r.Error.Code != invalidParams {
		t.Fatalf("invalid UTF-8: %+v", r)
	}
	if got := ivy.inbox(nil); got.More || len(got.Messages) != 0 {
		t.Fatalf("a refused message was queued: %+v", got.Messages)
	}
	// 4,000 bytes flat, and a line break with room for its indent of two
	ivy.mail("jack", strings.Repeat("a", 4000))
	ivy.mail("jack", strings.Repeat("a", 3990)+"\n")
	// ask marks a question, and mail to an agent that said bye stays queued
	jack.ok("bye", nil)
	ivy.ok("send", map[string]any{"to": "jack", "body": "a question", "ask": true})
	ivy.ok("send", map[string]any{"to": "jack", "body": "a tab\tand\nlines"})
	back := connect(t, m.sock)
	back.hi("jack", "", nil)
	got := back.inbox(nil)
	if len(got.Messages) != 4 || got.Messages[2].Body != "a question" || !got.Messages[2].Ask || got.Messages[0].Ask {
		t.Fatalf("got %+v", got)
	}
}

func TestMailboxCaps(t *testing.T) {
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
	for i := 0; i < 5; i++ { // 14,028 bytes in both mailboxes
		kim.mail("lee", body)
	}
	kim.fail("send", map[string]any{"to": "lee", "body": body}, mailboxFull)
	queued := 0
	for {
		var ids []string
		for _, msg := range kim.inbox(nil).Messages {
			ids = append(ids, msg.ID)
		}
		if len(ids) == 0 {
			break
		}
		queued += len(ids)
		kim.ack(ids...)
	}
	if queued != 9 {
		t.Fatalf("%d messages queued for kim, want the 9 accepted", queued)
	}
	for i := 0; i < 4; i++ { // the acked mail freed the room
		kim.mail("lee", body)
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
		if got := mia.inbox(map[string]any{"reply_to": ids[0]}); bodies(got) != "an answer" || got.Messages[0].ReplyTo != ids[0] {
			t.Fatalf("replies to %s: %+v", ids[0], got.Messages)
		}
		got := mia.inbox(nil)
		if got.More || len(got.Messages) != 3 {
			t.Fatalf("got %d messages, more %v", len(got.Messages), got.More)
		}
		for i, msg := range got.Messages {
			at, err := time.Parse(time.RFC3339, msg.At)
			if _, offset := at.Zone(); err != nil || offset != 0 {
				t.Fatalf("at %q is not RFC 3339 UTC", msg.At)
			}
			if msg.ID != ids[i] || msg.From != "nico" || msg.Body != texts[i] || msg.ReplyTo != "" {
				t.Fatalf("message %d is %+v, want id %s %q", i, msg, ids[i], texts[i])
			}
		}
	})
	t.Run("leases", func(t *testing.T) {
		olga, paul := peer(t, m.sock, "olga"), peer(t, m.sock, "paul")
		first, second := paul.mail("olga", "first"), paul.mail("olga", "second")
		forPaul := olga.mail("paul", "for paul")
		if got := olga.inbox(nil); bodies(got) != "first,second" {
			t.Fatalf("got %q", bodies(got))
		}
		twin := connect(t, m.sock)
		twin.hi("olga", "", nil)
		for _, c := range []*conn{olga, twin} {
			if got := c.inbox(nil); got.More || len(got.Messages) != 0 {
				t.Fatalf("leased mail was handed out again: %q", bodies(got))
			}
		}
		olga.fail("ack", map[string]any{"ids": first}, invalidParams)
		olga.ack(first, "no-such-id", forPaul) // whichever connection leased them, only its own mail goes
		if got := paul.inbox(nil); bodies(got) != "for paul" {
			t.Fatalf("an ack reached another agent's mail: %q", bodies(got))
		}
		paul.ack(forPaul)
		paul.ack(forPaul)
		if got := paul.inbox(nil); len(got.Messages) != 0 {
			t.Fatalf("a repeat ack brought mail back: %q", bodies(got))
		}
		olga.nc.Close() // a killed reader: the rest returns
		if got := twin.inbox(nil); bodies(got) != "second" || got.Messages[0].ID != second {
			t.Fatalf("closing a connection did not return its lease: %+v", got)
		}
		twin.ack(second)
		paul.mail("olga", "third")
		if got := twin.inbox(nil); bodies(got) != "third" {
			t.Fatalf("got %q", bodies(got))
		}
		twin.nc.Close()
		third := connect(t, m.sock)
		third.hi("olga", "", nil)
		if got := third.inbox(nil); bodies(got) != "third" {
			t.Fatalf("a reader that closed kept its mail: %q", bodies(got))
		}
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
				raw, err := c.ask("inbox", nil)
				var b batch
				if err == nil {
					err = json.Unmarshal(raw, &b)
				}
				errs <- err
				results <- bodies(b)
			}(c)
		}
		held := <-results + "," + <-results
		for i := 0; i < 2; i++ {
			must(t, <-errs)
		}
		if held != "one,two," && held != ",one,two" {
			t.Fatalf("the readers hold %q", held)
		}
	})
	t.Run("budget", func(t *testing.T) {
		quinn, ruth := peer(t, m.sock, "quinn"), peer(t, m.sock, "ruth")
		for _, n := range []int{3999, 30001} {
			quinn.fail("inbox", map[string]any{"max_bytes": n}, invalidParams)
		}
		for i := 0; i < 6; i++ {
			ruth.mail("quinn", strings.Repeat("b", 900)) // counts 902: five fit in 5,000, six do not
		}
		got := quinn.inbox(map[string]any{"max_bytes": 5000})
		if !got.More || len(got.Messages) != 5 {
			t.Fatalf("got %d messages, more %v; want 5 and more", len(got.Messages), got.More)
		}
		rest := quinn.inbox(nil)
		if rest.More || len(rest.Messages) != 1 {
			t.Fatalf("got %d left, more %v; want 1 and no more", len(rest.Messages), rest.More)
		}
		for _, msg := range append(got.Messages, rest.Messages...) {
			quinn.ack(msg.ID)
		}
	})
	t.Run("waits", func(t *testing.T) {
		sam, tina := peer(t, m.sock, "sam"), peer(t, m.sock, "tina")
		sam.fail("inbox", map[string]any{"wait_ms": 3600001}, invalidParams)
		start := time.Now()
		if got := sam.inbox(map[string]any{"wait_ms": 150}); got.More || len(got.Messages) != 0 || time.Since(start) < 120*time.Millisecond {
			t.Fatalf("an empty wait answered %d messages after %v", len(got.Messages), time.Since(start))
		}
		go func() {
			time.Sleep(80 * time.Millisecond)
			tina.request("send", map[string]any{"to": "sam", "body": "woke you"})
		}()
		sam.request("inbox", map[string]any{"wait_ms": 2000})
		woke := answered(t, sam)
		if bodies(woke) != "woke you" {
			t.Fatalf("a waiting inbox got %q", bodies(woke))
		}
		if got := sam.inbox(map[string]any{"wait_ms": 150}); len(got.Messages) != 0 {
			t.Fatalf("mail leased to this connection ended a wait: %q", bodies(got))
		}
		// a blocking inbox without reply_to replaces the agent's earlier one, which returns empty at once
		pair := func(first, second map[string]any) (*conn, *conn) {
			var cs []*conn
			for _, p := range []map[string]any{first, second} {
				c := connect(t, m.sock)
				c.hi("sam", "", nil)
				c.request("inbox", p)
				cs = append(cs, c)
			}
			return cs[0], cs[1]
		}
		early, late := pair(map[string]any{"wait_ms": 5000}, map[string]any{"wait_ms": 5000})
		if got := answered(t, early); len(got.Messages) != 0 {
			t.Fatalf("the replaced inbox waited and got %q", bodies(got))
		}
		if got := answered(t, late); len(got.Messages) != 0 {
			t.Fatalf("the latest waiter did not replace the earlier one: %q", bodies(got))
		}
		// a reply goes first to a waiter asking for it, though the plain one has waited longer
		asked := woke.Messages[0].ID
		replier, plain := pair(map[string]any{"reply_to": asked, "wait_ms": 5000}, map[string]any{"wait_ms": 5000})
		tina.ok("send", map[string]any{"to": "sam", "body": "the reply", "reply_to": asked})
		if got := answered(t, replier); bodies(got) != "the reply" {
			t.Fatalf("the reply went elsewhere: %q", bodies(got))
		}
		plain.nc.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
		if line, err := plain.r.ReadBytes('\n'); err == nil {
			t.Fatalf("the plain waiter got the reply: %q", line)
		}
		plain.nc.SetReadDeadline(time.Time{})
		tina.mail("sam", "for the latest")
		if got := answered(t, plain); bodies(got) != "for the latest" {
			t.Fatalf("the latest waiter got %q", bodies(got))
		}
		// bye on another connection ends the agent's blocking inbox, and its mail stays queued
		replaced, blocking := pair(map[string]any{"wait_ms": 5000}, map[string]any{"wait_ms": 5000})
		if got := answered(t, replaced); len(got.Messages) != 0 {
			t.Fatalf("the replaced inbox waited for mail: %q", bodies(got))
		}
		quitter := connect(t, m.sock)
		quitter.hi("sam", "", nil)
		quitter.ok("bye", nil)
		if got := answered(t, blocking); len(got.Messages) != 0 {
			t.Fatalf("the blocking inbox outlived bye: %q", bodies(got))
		}
		// an offline agent does not block a reader: a bound inbox with a wait returns at once, and one without takes the mail
		tina.mail("sam", "after bye")
		offline := connect(t, m.sock)
		offline.ok("hello", map[string]any{"protocol": 3, "session": "sam"})
		start = time.Now()
		offline.request("inbox", map[string]any{"wait_ms": 5000})
		if got := answered(t, offline); len(got.Messages) != 0 || time.Since(start) > time.Second {
			t.Fatalf("the waiting inbox of an offline agent took %q or waited %v", bodies(got), time.Since(start))
		}
		if got := bodies(offline.inbox(nil)); got != "after bye" {
			t.Fatalf("an inbox without a wait did not take the queued mail: %q", got)
		}
	})
}

func TestRestartKeepsAgentsMailAndAcks(t *testing.T) {
	m := boot(t)
	ada, ben := peer(t, m.sock, "ada"), peer(t, m.sock, "ben")
	kept, gone := ben.mail("ada", "kept"), ben.mail("ada", "gone")
	ada.inbox(nil)
	ada.ack(gone)
	ben.ok("bye", nil)
	m.stop()
	m.start()
	ada, ben = connect(t, m.sock), connect(t, m.sock)
	ada.hi("ada", "", nil)
	ben.hi("ben", "", nil)
	if agents := ada.list(); agents["ben"].State != "offline" || agents["ada"].State != "idle" {
		t.Fatalf("after the restart: %+v", agents)
	}
	if got := ada.inbox(nil); len(got.Messages) != 1 || got.Messages[0].ID != kept {
		t.Fatalf("a lease survived the restart or the ack did not: %+v", got.Messages)
	}
}

func TestIdleExit(t *testing.T) {
	old := idleAfter
	idleAfter = 80 * time.Millisecond
	t.Cleanup(func() { idleAfter = old })
	m := boot(t)
	done := make(chan error, 1)
	go func() { done <- m.d.Wait() }()
	alice, bob := peer(t, m.sock, "alice"), peer(t, m.sock, "bob")
	select {
	case err := <-done:
		t.Fatalf("exited with a connection open: %v", err)
	case <-time.After(10 * idleAfter):
	}
	bob.mail("alice", "still here")
	alice.nc.Close()
	bob.nc.Close()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("did not exit without connections")
	}
	if _, err := os.Stat(m.sock); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the socket outlived the daemon: %v", err)
	}
	m.start()
	if got := peer(t, m.sock, "alice").inbox(nil); bodies(got) != "still here" {
		t.Fatalf("the state was not on disk: %q", bodies(got))
	}
}

func TestCrashKeepsWhatWasAcknowledged(t *testing.T) {
	exe, err := os.Executable()
	must(t, err)
	for _, op := range []string{"send", "ack"} {
		for n := 1; n <= 8; n++ {
			dir := filepath.Join(t.TempDir(), "mesh")
			cmd := exec.Command(exe)
			cmd.Env = append(os.Environ(), "AGM_TEST_DAEMON_DIR="+dir)
			must(t, cmd.Start())
			sock := filepath.Join(dir, "mesh.sock")
			eventually(t, "the child daemon", func() bool {
				nc, err := net.Dial("unix", sock)
				if err != nil {
					return false
				}
				nc.Close()
				return true
			})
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
			must(t, cmd.Wait())
			d, err := Start(sock, dir) // over the socket a killed daemon left behind
			if err != nil {
				t.Fatalf("%s %d: restart after the kill: %v", op, n, err)
			}
			back := connect(t, sock)
			back.hi("reader", "", nil)
			want := n
			if op == "ack" {
				want = 0
			}
			if got := len(back.inbox(nil).Messages); got != want {
				t.Fatalf("%s %d: %d messages after a kill right after the answer, want %d", op, n, got, want)
			}
			must(t, d.Close())
			must(t, d.Wait())
		}
	}
}

func TestDamagedStateNeverStartsEmpty(t *testing.T) {
	m := boot(t)
	old, keeper := peer(t, m.sock, "old"), peer(t, m.sock, "keeper")
	keeper.mail("old", "first")
	acked := []string{keeper.mail("old", "gone a"), keeper.mail("old", "gone b")}
	old.ack(acked...)
	m.stop()
	saved := map[string][]byte{}
	entries, err := os.ReadDir(m.dir)
	must(t, err)
	for _, e := range entries {
		if !e.IsDir() && e.Name() != "mesh.sock" {
			saved[e.Name()], _ = os.ReadFile(filepath.Join(m.dir, e.Name()))
		}
	}
	if len(saved) == 0 {
		t.Fatal("the daemon kept no state file")
	}
	for _, harm := range []struct {
		name string
		harm func(string) error
	}{
		{"a torn last line", func(path string) error {
			fi, err := os.Stat(path)
			if err != nil || fi.Size() < 7 {
				return err
			}
			return os.Truncate(path, fi.Size()-7)
		}},
		{"a garbage line", func(path string) error {
			f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = f.WriteString("\nnot a record\n")
			return err
		}},
		{"an empty file", func(path string) error { return os.Truncate(path, 0) }},
	} {
		for name := range saved {
			t.Run(harm.name+" in "+name, func(t *testing.T) {
				must(t, harm.harm(filepath.Join(m.dir, name)))
				if d, err := Start(m.sock, m.dir); err == nil {
					reader := connect(t, m.sock)
					reader.hi("old", "", nil)
					if got := reader.inbox(map[string]any{"max_bytes": 30000}); bodies(got) != "first" {
						t.Fatalf("after the damage the mailbox holds %q, want first only", bodies(got))
					}
					must(t, d.Close())
					must(t, d.Wait())
				} else if _, err := os.Stat(m.sock); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("a refused start left its socket behind: %v", err)
				}
				must(t, os.RemoveAll(m.dir))
				must(t, os.Mkdir(m.dir, 0o700))
				for file, data := range saved {
					must(t, os.WriteFile(filepath.Join(m.dir, file), data, 0o600))
				}
			})
		}
	}
}

func TestConcurrentSendsArriveExactlyOnce(t *testing.T) {
	m := boot(t)
	reader := peer(t, m.sock, "reader")
	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			nc, err := net.Dial("unix", m.sock)
			if err != nil {
				errs <- err
				return
			}
			defer nc.Close()
			c := &conn{t: t, nc: nc, r: bufio.NewReader(nc)}
			if _, err := c.ask("hello", map[string]any{"protocol": 3, "session": fmt.Sprintf("s%d", i), "harness": "pi"}); err != nil {
				errs <- err
				return
			}
			for j := 0; j < 20; j++ {
				if _, err := c.ask("send", map[string]any{"to": "reader", "body": fmt.Sprintf("%d-%d", i, j)}); err != nil {
					errs <- err
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for deadline := time.Now().Add(5 * time.Second); len(seen) < 80; {
		if time.Now().After(deadline) {
			t.Fatalf("%d of 80 messages arrived", len(seen))
		}
		var ids []string
		for _, msg := range reader.inbox(nil).Messages {
			if seen[msg.Body] {
				t.Fatalf("%s arrived twice", msg.Body)
			}
			seen[msg.Body] = true
			ids = append(ids, msg.ID)
		}
		reader.ack(ids...)
	}
}

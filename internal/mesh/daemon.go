package mesh

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

var now = time.Now
var idleAfter = 10 * time.Minute
var maxQueued = 8 << 20
var maxTotal = 64 << 20

const (
	protocolVersion = 3
	maxLine         = 64 << 10
	bodyLimit       = 4000
	stateKeep       = 7 * 24 * time.Hour
	stateAway       = 12 * time.Hour
)

type Daemon struct {
	mu             sync.Mutex
	agents         map[string]*agent
	clients        map[*client]bool
	waiters        []*waiter
	dir            string
	sock           string
	ln             net.Listener
	log            *os.File
	lock           *os.File
	seq            int64
	logCount       int
	stateLogExists bool
	closing        bool
	done           chan struct{}
	drain          bool
	idle           *time.Timer
}

type agent struct {
	Session        string    `json:"session"`
	Name           string    `json:"name"`
	Harness        string    `json:"harness,omitempty"`
	PID            int       `json:"pid,omitempty"`
	State          string    `json:"state,omitempty"`
	StateSince     time.Time `json:"state_since,omitempty"`
	LastHello      time.Time `json:"last_hello"`
	StateTTL       int64     `json:"state_ttl,omitempty"`
	Offline        bool      `json:"offline,omitempty"`
	Intro          bool      `json:"intro,omitempty"`
	OfflineRestart bool      `json:"-"`
	Mail           []*msg    `json:"mail,omitempty"`
}

type msg struct {
	ID      string    `json:"id"`
	From    string    `json:"from"`
	At      time.Time `json:"at"`
	Body    string    `json:"body"`
	ReplyTo string    `json:"reply_to,omitempty"`
	Ask     bool      `json:"ask,omitempty"`
}

type client struct {
	d     *Daemon
	conn  net.Conn
	agent *agent
	live  map[*agent]bool
	lease map[string]bool
}

type waiter struct {
	c       *client
	replyTo string
	ready   chan struct{}
	done    bool
	took    bool
}

type snapshot struct {
	Seq    int64             `json:"seq"`
	Agents map[string]*agent `json:"agents"`
}

type record struct {
	Seq   int64  `json:"seq"`
	Agent *agent `json:"agent,omitempty"`
}

func Start(socket, dir string) (*Daemon, error) {
	if err := checkPrivateDir(dir, false); err != nil {
		return nil, err
	}
	if fi, err := os.Lstat(socket); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("mesh: %s is not a socket", socket)
		}
		if conn, dialErr := net.Dial("unix", socket); dialErr == nil {
			conn.Close()
			return nil, fmt.Errorf("mesh: %s is already served", socket)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := ensurePrivateDir(dir, false); err != nil {
		return nil, err
	}
	if err := ensurePrivateDir(filepath.Dir(socket), true); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "state.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, err
	}
	d := &Daemon{agents: map[string]*agent{}, clients: map[*client]bool{}, dir: dir, sock: socket, lock: lock, done: make(chan struct{})}
	if err := d.openState(); err != nil {
		lock.Close()
		return nil, err
	}
	socketAt := socket
	d.ln, err = listen(socketAt)
	if err != nil {
		d.log.Close()
		lock.Close()
		return nil, err
	}
	if err := os.Chmod(socketAt, 0o600); err != nil {
		d.close()
		return nil, err
	}
	d.mu.Lock()
	d.scheduleMaybeIdleLocked()
	d.mu.Unlock()
	go d.acceptLoop()
	return d, nil
}

func (d *Daemon) Wait() error {
	<-d.done
	return nil
}

func (d *Daemon) Close() error {
	if err := d.close(); err != nil {
		return err
	}
	return nil
}

func (d *Daemon) close() error {
	d.mu.Lock()
	if d.closing {
		d.mu.Unlock()
		return nil
	}
	d.closing = true
	d.ln.Close()
	_ = os.Remove(d.sock)
	clients := make([]*client, 0, len(d.clients))
	for c := range d.clients {
		clients = append(clients, c)
	}
	d.mu.Unlock()
	for _, c := range clients {
		c.conn.Close()
	}
	d.mu.Lock()
	d.log.Close()
	if d.idle != nil {
		d.idle.Stop()
	}
	close(d.done)
	if d.lock != nil {
		_ = syscall.Flock(int(d.lock.Fd()), syscall.LOCK_UN)
		d.lock.Close()
	}
	if err := os.Chmod(d.dir, 0o700); err == nil {
		_ = err
	}
	d.mu.Unlock()
	return nil
}

func (d *Daemon) acceptLoop() {
	for {
		c, err := d.ln.Accept()
		if err != nil {
			return
		}
		d.mu.Lock()
		if d.drain || d.closing {
			d.mu.Unlock()
			c.Close()
			return
		}
		cli := &client{d: d, conn: c, live: map[*agent]bool{}, lease: map[string]bool{}}
		d.clients[cli] = true
		d.scheduleMaybeIdleLocked()
		d.mu.Unlock()
		go cli.serve()
	}
}

func (c *client) serve() {
	defer c.done()
	reader := bufio.NewReader(c.conn)
	for {
		raw, err := readLine(reader)
		if err != nil {
			return
		}
		if len(raw) > maxLine {
			c.writeError(nil, errTooLarge.Code, errTooLarge.Msg)
			continue
		}
		if err := c.handle(raw); err != nil {
			return
		}
	}
}

func readLine(r *bufio.Reader) ([]byte, error) {
	raw, err := r.ReadBytes('\n')
	if err != nil && len(raw) == 0 {
		return nil, err
	}
	return bytes.TrimRight(raw, "\r\n"), nil
}

func (c *client) handle(raw []byte) error {
	var req map[string]json.RawMessage
	if !utf8.Valid(raw) {
		var anyFruit map[string]json.RawMessage
		if json.Unmarshal(raw, &anyFruit) == nil {
			if id, ok := anyFruit["id"]; ok {
				return c.writeError(id, -32602, "invalid params")
			}
		}
		return c.writeError(nil, -32602, "invalid params")
	}
	if !json.Valid(raw) {
		return c.writeError(nil, -32700, "parse error")
	}

	if json.Unmarshal(raw, &req) != nil {
		return c.writeError(nil, -32600, "invalid request")
	}
	if len(req) == 0 || req["jsonrpc"] == nil || !bytes.Equal(bytes.TrimSpace(req["jsonrpc"]), []byte("\"2.0\"")) {
		return c.writeError(nil, -32600, "invalid request")
	}
	id, ok := req["id"]
	if !ok {
		return nil
	}
	if bytes.Equal(id, []byte("null")) || strings.HasPrefix(string(id), "{") || strings.HasPrefix(string(id), "[") {
		return c.writeError(nil, -32600, "invalid request")
	}
	var method string
	if json.Unmarshal(req["method"], &method) != nil || method == "" {
		return c.writeError(id, -32600, "invalid request")
	}
	params := req["params"]
	if _, err := c.method(id, method, params); err != nil {
		return err
	}
	return nil
}

type wireError struct {
	Code int
	Msg  string
	Data any
}

func (e *wireError) Error() string { return e.Msg }

var (
	errInvalid       = &wireError{Code: -32602, Msg: "invalid params"}
	errUnknownMethod = &wireError{Code: -32601, Msg: "method not found"}
	errNotRegistered = &wireError{Code: 1, Msg: "not_registered"}
	errUnknownAgent  = &wireError{Code: 2, Msg: "unknown_agent"}
	errTooLarge      = &wireError{Code: 3, Msg: "too_large"}
	errMailboxFull   = &wireError{Code: 4, Msg: "mailbox_full"}
	errProtocol      = &wireError{Code: 5, Msg: "protocol", Data: map[string]any{"protocol": protocolVersion}}
	errInternal      = &wireError{Code: -32603, Msg: "internal error"}
)

func (c *client) writeError(id json.RawMessage, code int, msg string) error {
	return c.write(id, nil, &wireError{Code: code, Msg: msg})
}

func (c *client) writeResult(id json.RawMessage, result any) error {
	return c.write(id, result, nil)
}

func (c *client) write(id json.RawMessage, result any, err *wireError) error {
	if id == nil {
		id = json.RawMessage("null")
	}
	body := map[string]any{"jsonrpc": "2.0", "id": json.RawMessage(id)}
	if err != nil {
		e := map[string]any{"code": err.Code, "message": err.Msg}
		if err.Data != nil {
			e["data"] = err.Data
		}
		body["error"] = e
	} else {
		body["result"] = result
	}
	data, _ := json.Marshal(body)
	_, werr := c.conn.Write(append(data, '\n'))
	return werr
}

func (c *client) done() {
	c.d.mu.Lock()
	delete(c.d.clients, c)
	for a := range c.live {
		stillLive := false
		for other := range c.d.clients {
			if other.live[a] {
				stillLive = true
				break
			}
		}
		if !stillLive {
			a.Offline = true
			a.StateSince = now()
			_ = c.d.saveLocked(record{Agent: a})
		}
		delete(c.live, a)
	}
	for _, w := range c.d.waiters {
		if w.c == c {
			w.done = true
		}
	}
	c.d.scheduleMaybeIdleLocked()
	c.d.mu.Unlock()
	c.conn.Close()
}

func (d *Daemon) scheduleMaybeIdleLocked() {
	if len(d.clients) > 0 || d.closing {
		if d.idle != nil {
			d.idle.Stop()
			d.idle = nil
		}
		return
	}
	if d.idle == nil {
		d.idle = time.AfterFunc(idleAfter, func() {
			d.mu.Lock()
			if len(d.clients) == 0 && !d.closing {
				d.closing = true
				d.drain = true
				d.ln.Close()
				_ = os.Remove(d.sock)
				d.log.Close()
				if d.lock != nil {
					_ = syscall.Flock(int(d.lock.Fd()), syscall.LOCK_UN)
					d.lock.Close()
				}
				close(d.done)
			}
			d.mu.Unlock()
		})
	}
}

func (d *Daemon) saveLocked(rec record) error {
	if d.log == nil {
		return nil
	}
	rec.Seq = d.seq + 1
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	n, err := d.log.Write(append(data, '\n'))
	if err != nil {
		return err
	}
	if err := d.log.Sync(); err != nil {
		return err
	}
	_ = n
	d.seq = rec.Seq
	d.logCount++
	if d.logCount >= 1000 {
		_ = d.compactLocked()
	}
	return nil
}

func (d *Daemon) compactLocked() error {
	tmp := filepath.Join(d.dir, "state.json.new")
	snap := snapshot{Seq: d.seq, Agents: map[string]*agent{}}
	for id, a := range d.agents {
		snap.Agents[id] = a
	}
	data, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(d.dir, "state.json")); err != nil {
		return err
	}
	if err := syncDir(d.dir); err != nil {
		return err
	}
	if err := d.log.Truncate(0); err != nil {
		return err
	}
	if _, err := d.log.Seek(0, 0); err != nil {
		return err
	}
	if err := d.log.Sync(); err != nil {
		return err
	}
	_ = syncDir(d.dir)
	d.logCount = 0
	return nil
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	err = f.Sync()
	if err != nil && (errors.Is(err, syscall.EINVAL) || errors.Is(err, os.ErrPermission)) {
		return nil
	}
	return err
}

func checkPrivateDir(path string, mayChmod bool) error {
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() || fi.Mode().Perm()&0o077 != 0 && !mayChmod {
		return fmt.Errorf("mesh: %s must not be group- or world-readable", path)
	}
	return nil
}

func ensurePrivateDir(path string, mayChmod bool) error {
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return os.MkdirAll(path, 0o700)
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("mesh: %s is not a directory", path)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if !mayChmod {
			return fmt.Errorf("mesh: %s must not be group- or world-readable", path)
		}
		if err := os.Chmod(path, 0o700); err != nil {
			return err
		}
	}
	return nil
}

func listen(socket string) (net.Listener, error) {
	if fi, err := os.Stat(socket); err == nil {
		if fi.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("mesh: %s is not a socket", socket)
		}
		if err := os.Remove(socket); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return net.Listen("unix", socket)
}

func (d *Daemon) openState() error {
	logPath := filepath.Join(d.dir, "state.log")
	snapPath := filepath.Join(d.dir, "state.json")
	if err := d.loadSnapshot(snapPath); err != nil {
		return err
	}
	d.stateLogExists = false
	if _, err := os.Stat(logPath); err == nil {
		d.stateLogExists = true
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	d.log = f
	if err := d.replay(logPath); err != nil {
		return err
	}
	if !d.stateLogExists {
		if err := d.saveLocked(record{}); err != nil {
			return err
		}
	}
	return nil
}

func (d *Daemon) loadSnapshot(path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return fmt.Errorf("mesh: empty state snapshot")
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return err
	}
	for id, a := range snap.Agents {
		a.Session = id
		d.agents[id] = a
	}
	d.seq = snap.Seq
	return nil
}

func (d *Daemon) replay(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if d.stateLogExists && len(data) == 0 {
		return fmt.Errorf("mesh: empty state log")
	}
	pos := 0
	next := 0
	for next < len(data) {
		if idx := bytes.IndexByte(data[next:], '\n'); idx >= 0 {
			next += idx + 1
		} else {
			next = len(data)
			break
		}
	}
	// A torn tail is the part past the last newline; drop it.
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = data[:bytes.LastIndexByte(data, '\n')+1]
	}
	for len(data) > 0 {
		lineEnd := bytes.IndexByte(data, '\n')
		line := data[:lineEnd]
		var rec record
		if len(line) == 0 || json.Unmarshal(line, &rec) != nil {
			if len(data) != lineEnd+1 {
				return fmt.Errorf("mesh: damaged state log before the last line")
			}
			break
		}
		if rec.Seq > d.seq {
			applyRecord(d, rec)
			d.seq = rec.Seq
		}
		pos += lineEnd + 1
		d.logCount++
		data = data[lineEnd+1:]
	}
	_ = d.log.Truncate(int64(pos))
	return nil
}

func applyRecord(d *Daemon, rec record) {
	if rec.Agent != nil && rec.Agent.Session != "" {
		if rec.Agent.Offline {
			rec.Agent.OfflineRestart = true
		}
		d.agents[rec.Agent.Session] = rec.Agent
	}
}

func (d *Daemon) wakeWaiters(recipient *agent, m *msg) {
	for _, w := range d.waiters {
		if w.done || w.took || w.c.agent != recipient || w.replyTo != m.ReplyTo || w.replyTo == "" {
			continue
		}
		w.took = true
		close(w.ready)
		return
	}
	for _, w := range d.waiters {
		if w.done || w.took || w.c.agent != recipient || w.replyTo != "" {
			continue
		}
		w.took = true
		close(w.ready)
		return
	}
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func alive(pid int) bool { return pid > 0 && syscall.Kill(pid, 0) == nil }

func bodyWeight(body string) int {
	if body == "" {
		return 0
	}
	lines := strings.Count(body, "\n") + 1
	return len(body) + 2*lines
}

func cleanLine(s string) bool {
	if !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if (r != '\n' && r != '\t' && unicode.IsControl(r)) || (unicode.Is(unicode.Cf, r) && r != 0x200c && r != 0x200d) {
			return false
		}
	}
	return true
}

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
	"slices"
	"sync"
	"time"
	"unicode/utf8"
)

// Package variables so tests can move time and shrink limits.
var (
	now             = time.Now
	idleAfter       = 10 * time.Minute
	idleGrace       = 2 * time.Second
	maxQueued       = 8 << 20
	maxTotal        = 64 << 20
	compactAt int64 = 1 << 20 // log bytes before a snapshot replaces the log, unless the last snapshot is larger
	eraseAt         = 1 << 20 // queued bytes above which removed mail waits for that compaction instead of being erased at once
)

const (
	protocolVersion = 3
	maxLine         = 65536
	minQueuedWeight = 512
	bodyLimit       = 4002 // 4,000 bytes plus the indent of a one-line body
	keepFor         = 7 * 24 * time.Hour
	awayAfter       = 12 * time.Hour
	maxPipelined    = 128 // requests read ahead of the one being answered before the connection is closed
)

// Daemon serves one state directory on one socket.
type Daemon struct {
	mu       sync.Mutex
	dir      string
	sock     string
	ln       net.Listener
	lockf    *os.File
	log      *os.File
	seq      int64 // last record written
	pidSeq   int64 // monotonic recency counter for shared-PID resolution
	logSize  int64
	snapSize int64
	total    int  // queued bytes in all mailboxes, counted as in send
	erase    bool // the files still hold removed mail
	plain    bool // the files still hold plain text that should be sealed
	agents   map[string]*agent
	clients  map[*client]bool
	lease    map[*msg]*client // a leased message → the connection holding it
	waiters  []*waiter
	idle     *time.Timer
	closing  bool
	done     chan struct{}
}

type agent struct {
	Session   string    `json:"session"`
	Name      string    `json:"name"`
	Harness   string    `json:"harness"`
	Cwd       string    `json:"cwd,omitempty"`
	PID       int       `json:"pid,omitempty"`
	PIDSeq    int64     `json:"pid_seq,omitempty"`
	State     string    `json:"state"`
	Since     time.Time `json:"since"`
	LastHello time.Time `json:"last_hello"`
	TTL       int64     `json:"ttl,omitempty"`
	Offline   bool      `json:"offline,omitempty"`
	Intro     bool      `json:"intro,omitempty"`
	AutoName  string    `json:"auto_name,omitempty"` // name to restore while manually pinned
	Route     string    `json:"route,omitempty"`
	Mail      []*msg    `json:"mail,omitempty"`
	queued    int       // bytes in Mail, counted as in send
	waitEpoch uint64    // invalidates woken inboxes across bye or replacement of a dead pid
	busyEpoch uint64    // invalidates idle_only waiters when hello sets state busy or waiting
	savedAt   time.Time // LastHello as last persisted to WAL or snapshot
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
	held  map[*msg]*agent // what this connection leased, and whose mail it is
	gone  chan struct{}   // closed when the connection reader exits
}

type waiter struct {
	client   *client
	replyTo  string
	idleOnly bool
	waitIdle bool
	offline  bool
	ready    chan *msg
}

// record is one line of state.log (sealed on Windows), one change: an agent without its mail, a message
// queued for Session, ids acked by Session, or the session of an agent removed.
// The first send also records the sender's return address in the same write.
type record struct {
	Seq     int64    `json:"seq"`
	Agent   *agent   `json:"agent,omitempty"`
	Session string   `json:"session,omitempty"`
	Msg     *msg     `json:"msg,omitempty"`
	Acked   []string `json:"acked,omitempty"`
	Gone    string   `json:"gone,omitempty"`
}

type snapshot struct {
	Seq    int64             `json:"seq"`
	Agents map[string]*agent `json:"agents"`
}

// CheckSocketPath reports an error if path exceeds the OS Unix socket path limit.
func CheckSocketPath(path string) error { return checkSocketPath(path) }

// Start makes a private state directory if needed, loads its state and serves a local socket.
func Start(socket, dir string) (*Daemon, error) {
	if err := checkSocketPath(socket); err != nil {
		return nil, err
	}
	for _, p := range []string{dir, filepath.Dir(socket)} {
		if err := EnsurePrivateDir(p); err != nil {
			return nil, err
		}
	}
	if _, err := checkSocket(socket); err != nil {
		return nil, err
	}
	lockf, err := lockState(filepath.Join(dir, "state.lock"))
	if err != nil {
		return nil, err
	}
	d := &Daemon{dir: dir, sock: socket, lockf: lockf, agents: map[string]*agent{}, clients: map[*client]bool{},
		lease: map[*msg]*client{}, done: make(chan struct{})}
	if err = d.load(); err == nil {
		d.ln, err = listenSocket(socket)
	}
	if err != nil {
		d.mu.Lock()
		d.stopLocked()
		d.mu.Unlock()
		return nil, err
	}
	d.mu.Lock()
	d.idleLocked()
	d.mu.Unlock()
	go d.accept()
	return d, nil
}

func checkSocket(socket string) (stale bool, err error) {
	fi, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fi.Mode().Type() != os.ModeSocket {
		return false, fmt.Errorf("mesh: %s exists and is not a socket", socket)
	}
	c, err := net.Dial("unix", socket)
	if err == nil {
		_ = c.Close()
		return false, fmt.Errorf("mesh: %s is already served", socket)
	}
	err = staleDialError(err)
	return err == nil, err
}

// Wait returns when the daemon stops: after Close, or after idleAfter without connections.
func (d *Daemon) Wait() error {
	<-d.done
	return nil
}

func (d *Daemon) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.stopLocked()
	return nil
}

func (d *Daemon) stopLocked() {
	if d.closing {
		return
	}
	d.closing = true
	if d.ln != nil {
		d.ln.Close()
		os.Remove(d.sock)
	}
	if d.idle != nil {
		d.idle.Stop()
	}
	for c := range d.clients {
		c.conn.Close()
	}
	if d.log != nil {
		for _, a := range d.agents {
			if !a.LastHello.Equal(a.savedAt) {
				if err := d.saveLocked(record{Agent: a}); err != nil {
					break
				}
				a.savedAt = a.LastHello
			}
		}
		d.log.Close()
	}
	d.lockf.Close()
	close(d.done)
}

// idleLocked arms the idle exit while no connection is open.
func (d *Daemon) idleLocked() {
	if d.idle != nil {
		d.idle.Stop()
	}
	if len(d.clients) == 0 && !d.closing {
		d.idle = time.AfterFunc(idleAfter, func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			if len(d.clients) == 0 {
				d.stopLocked()
			}
		})
	}
}

func (d *Daemon) accept() {
	for {
		conn, err := d.ln.Accept()
		if acceptResourceError(err) {
			select {
			case <-d.done:
				return
			case <-time.After(50 * time.Millisecond):
				continue
			}
		}
		if err != nil {
			return
		}
		c := &client{d: d, conn: conn, live: map[*agent]bool{}, held: map[*msg]*agent{}, gone: make(chan struct{})}
		d.mu.Lock()
		if d.closing {
			d.mu.Unlock()
			conn.Close()
			return
		}
		d.clients[c] = true
		d.idleLocked()
		d.mu.Unlock()
		go c.serve()
	}
}

// serve answers one connection's requests in order. A separate reader that never blocks
// notices a closed connection even while a request waits.
func (c *client) serve() {
	lines := make(chan []byte, maxPipelined)
	defer c.done()
	go func() {
		defer close(c.gone)
		r := bufio.NewReader(socketReader(c.conn))
		for {
			line, err := readLine(r)
			if err != nil {
				return
			}
			select {
			case lines <- line:
			default:
				c.conn.Close()
				return
			}
		}
	}()
	for {
		select {
		case line := <-lines:
			if c.handle(line) != nil {
				return
			}
		case <-c.gone:
			return
		}
	}
}

// readLine reads one line without its newline, keeping at most maxLine bytes plus one buffer of it.
func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line) <= maxLine {
			line = append(line, chunk...)
		}
		if err != bufio.ErrBufferFull {
			return bytes.TrimSuffix(line, []byte("\n")), err
		}
	}
}

func (c *client) done() {
	d := c.d
	d.mu.Lock()
	defer d.mu.Unlock()
	c.conn.Close()
	delete(d.clients, c)
	seq := d.seq
	for m, a := range c.held { // returned mail is available again: wake its waiters as send does
		delete(d.lease, m)
		d.wake(a, m.ReplyTo, nil)
	}
	for a := range c.live {
		if d.agents[a.Session] == a && !d.liveElsewhere(a) { // a swept agent must not come back
			_ = d.offlineLocked(a)
		}
	}
	d.compactLocked(seq)
	d.idleLocked()
}

func (d *Daemon) liveElsewhere(a *agent) bool {
	for c := range d.clients {
		if c.live[a] {
			return true
		}
	}
	return false
}

type wireError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *wireError) Error() string { return e.Message }

var (
	errParse         = &wireError{Code: -32700, Message: "parse error"}
	errRequest       = &wireError{Code: -32600, Message: "invalid request"}
	errMethod        = &wireError{Code: -32601, Message: "method not found"}
	errInvalid       = &wireError{Code: -32602, Message: "invalid params"}
	errNotRegistered = &wireError{Code: 1, Message: "not_registered"}
	errUnknownAgent  = &wireError{Code: 2, Message: "unknown_agent"}
	errTooLarge      = &wireError{Code: 3, Message: "too_large"}
	errMailboxFull   = &wireError{Code: 4, Message: "mailbox_full"}
	errProtocol      = &wireError{Code: 5, Message: "protocol", Data: map[string]int{"protocol": protocolVersion}}
)

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *wireError      `json:"error,omitempty"`
}

// handle answers one line; only a failed write ends the connection.
func (c *client) handle(line []byte) error {
	var req map[string]json.RawMessage
	var id json.RawMessage
	var err error
	switch {
	case len(line) > maxLine:
		err = errTooLarge
	case !json.Valid(line):
		err = errParse
	case json.Unmarshal(line, &req) != nil || string(req["jsonrpc"]) != `"2.0"`:
		err = errRequest
	default:
		raw, ok := req["id"]
		if !ok {
			return nil // a notification gets no answer
		}
		if ch := raw[0]; ch != '"' && ch != '-' && (ch < '0' || ch > '9') {
			err = errRequest
			break
		}
		id = raw
		var method string
		if json.Unmarshal(req["method"], &method) != nil {
			err = errRequest
		} else if !utf8.Valid(line) {
			err = errInvalid
		} else {
			var result any
			if result, err = c.call(method, req["params"]); err == nil {
				return c.write(response{JSONRPC: "2.0", ID: id, Result: result})
			}
		}
	}
	var we *wireError
	if !errors.As(err, &we) {
		we = &wireError{Code: -32603, Message: "internal error: " + err.Error()}
	}
	return c.write(response{JSONRPC: "2.0", ID: id, Error: we})
}

func (c *client) write(r response) error {
	e := json.NewEncoder(c.conn) // one Write per answer
	e.SetEscapeHTML(false)
	return e.Encode(r)
}

// load reads the snapshot and replays the log after it. A torn last line, a crash mid-write,
// is dropped; any other damage refuses the start rather than lose state.
func (d *Daemon) load() error {
	logPath := filepath.Join(d.dir, "state.log")
	if data, err := os.ReadFile(filepath.Join(d.dir, "state.json")); err == nil {
		size := int64(len(data))
		d.plain = unsealed(data)
		var s snapshot
		if data, err = unseal(data); err == nil {
			err = json.Unmarshal(data, &s)
		}
		if err != nil {
			return fmt.Errorf("mesh: damaged state.json: %w", err)
		}
		if s.Seq <= 0 || s.Agents == nil {
			return errors.New("mesh: damaged state.json: invalid sequence or missing agents")
		}
		d.seq, d.agents, d.snapSize = s.Seq, s.Agents, size
		for _, a := range d.agents {
			if a.PIDSeq > d.pidSeq {
				d.pidSeq = a.PIDSeq
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	data, err := os.ReadFile(logPath)
	if errors.Is(err, os.ErrNotExist) && d.seq == 0 {
		// A new state directory: the log appears whole, with one record, or not at all.
		if data, err = json.Marshal(record{Seq: 1}); err == nil {
			data, err = seal(data)
		}
		if err == nil {
			data = append(data, '\n')
			err = replaceFile(logPath, data)
		}
	}
	if err != nil {
		return err
	}
	good := bytes.LastIndexByte(data, '\n') + 1 // drops a torn tail
	for rest := data[:good]; len(rest) > 0; {
		var line []byte
		line, rest, _ = bytes.Cut(rest, []byte("\n"))
		d.plain = d.plain || unsealed(line)
		var r record
		if line, err = unseal(line); err == nil {
			err = json.Unmarshal(line, &r)
		}
		if err != nil {
			return fmt.Errorf("mesh: damaged state.log: %w", err)
		}
		// A record the snapshot already covers is left from a crash before the log was cleared.
		d.erase = d.erase || r.Seq <= d.seq || r.Acked != nil || r.Gone != ""
		if r.Seq > d.seq+1 { // a lost or stale snapshot: the records between are gone
			return fmt.Errorf("mesh: state.log jumps from record %d to %d", d.seq, r.Seq)
		}
		if r.Seq > d.seq {
			d.apply(r)
		}
	}
	if d.seq == 0 {
		return errors.New("mesh: state.log has no complete records")
	}
	for _, a := range d.agents {
		if a.PIDSeq > d.pidSeq {
			d.pidSeq = a.PIDSeq
		}
		a.savedAt = a.LastHello
		for _, m := range a.Mail {
			a.queued += queueCharge(weight(m.Body))
		}
		d.total += a.queued
	}
	d.logSize = int64(good)
	if d.log, err = os.OpenFile(logPath, os.O_RDWR|logOpenFlags, 0o600); err == nil && good < len(data) {
		err = d.log.Truncate(int64(good))
	}
	if err == nil && (d.erase || d.plain) {
		d.compactLocked(-1)
	}
	return err
}

func (d *Daemon) apply(r record) {
	d.seq = r.Seq
	if r.Agent != nil {
		d.putAgent(r.Agent)
	}
	if a := d.agents[r.Session]; a != nil && r.Msg != nil {
		a.Mail = append(a.Mail, r.Msg)
	}
	if a := d.agents[r.Session]; a != nil && r.Acked != nil {
		acked := idSet(r.Acked)
		a.Mail = slices.DeleteFunc(a.Mail, func(m *msg) bool { return acked[m.ID] })
	}
	delete(d.agents, r.Gone)
}

// saveLocked appends one record and syncs it before the caller answers.
func (d *Daemon) saveLocked(r record) error {
	r.Seq = d.seq + 1
	if r.Agent != nil { // the mail is logged message by message
		a := *r.Agent
		a.Mail = nil
		r.Agent = &a
	}
	data, err := json.Marshal(r)
	if err == nil {
		data, err = seal(data)
	}
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err = appendLog(d.log, data); err == nil {
		err = d.log.Sync()
	}
	if err != nil { // cut a partial record so the next one does not land behind it
		_ = d.log.Truncate(d.logSize)
		_ = d.log.Sync()
		return err
	}
	d.seq, d.logSize = r.Seq, d.logSize+int64(len(data))
	d.erase = d.erase || r.Acked != nil || r.Gone != ""
	return nil
}

// Compact only after the caller has put all changes through d.seq into memory.
func (d *Daemon) compactLocked(since int64) {
	rewrite := d.plain || d.erase && d.total <= eraseAt
	if d.closing || d.seq == since || !rewrite && d.logSize <= max(compactAt, d.snapSize) {
		return
	}
	data, err := json.Marshal(snapshot{Seq: d.seq, Agents: d.agents})
	if err == nil {
		data, err = seal(data)
	}
	if err == nil {
		err = replaceFile(filepath.Join(d.dir, "state.json"), data)
	}
	if err == nil && d.log.Truncate(0) == nil && d.log.Sync() == nil {
		d.logSize, d.snapSize, d.erase, d.plain = 0, int64(len(data)), false, false
		for _, a := range d.agents {
			a.savedAt = a.LastHello
		}
	}
}

// replaceFile writes and syncs a new file before replacing the previous one.
func replaceFile(path string, data []byte) error {
	tmp := path + ".new"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = replaceSynced(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func randomHex() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

type client struct {
	id               string // session id after session(); empty for anonymous connections
	nc               net.Conn
	sc               *bufio.Scanner
	nextID           int64
	events           []*broker.Message // pushed while waiting for a response
	proto            int               // daemon protocol, once checked
	coordination     int               // negotiated optional coordination capability
	idempotency      int               // negotiated sender-scoped retry keys
	hookHold         int               // connection-owned hook delivery
	deliveryTracking int
	roleSupport      int
	reportTo         int
	taskLifecycle    int  // linked, explicitly declared task states
	fresh            bool // session() created the session: nothing has told this agent about the mesh yet
	hierarchy        *broker.HookHierarchy

	deadline time.Time
}

// rpcDeadline, when set, is the shared budget for daemon startup, dial and RPCs.
var rpcDeadline time.Time

// idleDeadline is the I/O deadline of a connection whose command sets none.
var idleDeadline = 30 * time.Second

// dial connects to the daemon, starting it if the socket is not answering.
func dial() (*client, error) {
	deadline := rpcDeadline
	if deadline.IsZero() {
		deadline = time.Now().Add(idleDeadline)
	}
	nc, err := dialDaemon(deadline)
	if err != nil {
		return nil, coded(codeUnavailable, err)
	}
	if err := nc.SetDeadline(deadline); err != nil {
		nc.Close()
		return nil, coded(codeUnavailable, err)
	}
	sc := bufio.NewScanner(nc)
	sc.Buffer(make([]byte, 4<<10), broker.MaxFrame)
	return &client{nc: nc, sc: sc, deadline: deadline}, nil
}

// Only retry before connecting: a failed RPC may already have committed.
func dialDaemon(deadline time.Time) (net.Conn, error) {
	sock := socketPath()
	d := net.Dialer{Deadline: deadline}
	nc, err := d.Dial("unix", sock)
	for i := 0; err != nil && i < 40; i++ {
		if !deadline.IsZero() && time.Until(deadline) <= 0 {
			err = os.ErrDeadlineExceeded
			break
		}
		// The first starter can lose the socket lock to a daemon draining its handlers.
		if i == 0 || i == 20 {
			if err := startDaemon(sock); err != nil {
				return nil, err
			}
		}
		pause := 50 * time.Millisecond
		if !deadline.IsZero() {
			pause = min(pause, time.Until(deadline))
		}
		time.Sleep(pause)
		nc, err = d.Dial("unix", sock)
	}
	if err != nil {
		return nil, fmt.Errorf("daemon did not come up on %s: %w; see %s", sock, err, filepath.Join(filepath.Dir(sock), "daemon.log"))
	}
	return nc, nil
}

var executable = os.Executable // a test seam: the daemon is this binary

func startDaemon(sock string) error {
	exe, err := executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		return err
	}
	logf, err := os.OpenFile(filepath.Join(filepath.Dir(sock), "daemon.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logf.Close()
	cmd := exec.Command(exe, "daemon", "-auto")
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// restart stops a running daemon and starts one from this binary. Subscribed
// adapters reconnect on their own; queued mail survives in the spool.
func restart() error {
	sock := socketPath()
	if nc, err := net.Dial("unix", sock); err == nil {
		_, _ = nc.Write([]byte(`{"id":1,"op":"shutdown"}` + "\n")) // best effort: the daemon may be gone already
		_ = nc.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, _ = io.Copy(io.Discard, nc) // returns when the daemon closes the connection
		nc.Close()
		stopped := false
		for i := 0; i < 40 && !stopped; i++ { // wait for the listener to go away
			c, err := net.Dial("unix", sock)
			if stopped = err != nil; !stopped {
				c.Close()
				time.Sleep(50 * time.Millisecond)
			}
		}
		if !stopped {
			return fmt.Errorf("daemon did not stop (older version?); stop the process listening on %s by its pid (ss -xlp on Linux, lsof on macOS)", sock)
		}
	}
	c, err := dial()
	if err != nil {
		return err
	}
	c.nc.Close()
	return nil
}

// requireID refuses a typed id that names a listed session without being its id: a
// name or a prefix would otherwise register a second session that takes that mail. It asks
// the daemon's own resolution, so it follows the same rules as a send target.
func (c *client) requireID(id string) error {
	var caps struct{ Protocol int }
	if err := c.call(broker.Request{Op: "protocol"}, &caps); err != nil {
		var be *broker.Error
		if !errors.As(err, &be) || be.Code != broker.CodeBadRequest && be.Code != broker.CodeNotRegistered {
			return err // a timeout or a lost connection is not an answer
		}
		caps.Protocol = 1 // a daemon from before the protocol op
	}
	if caps.Protocol < 2 {
		return nil // no resolve before protocol 2; the verb's own check reports an old daemon
	}
	var who broker.SessionInfo
	err := c.call(broker.Request{Op: "resolve", SendReq: broker.SendReq{To: id}}, &who)
	var e *broker.Error
	if errors.As(err, &e) && e.Code == broker.CodeUnknownTarget {
		return nil // not listed: a new session, which hello registers
	}
	if err != nil {
		return err // ambiguous, or the daemon did not answer
	}
	if who.ID != id {
		return &broker.Error{Code: broker.CodeAmbiguous, Message: fmt.Sprintf("%q is the name or prefix of session %s, not an id; pass its id", id, who.ID)}
	}
	return nil
}

// asSource says where a non-empty -as value came from (main sets it).
var asSource = "flag -as"

// identityVars: the variables a harness exports to name a session, in the order they
// are read, and the harness each implies.
var identityVars = []struct{ env, harness string }{
	// Codex runs shell commands under a shared app-server daemon, so ancestor PIDs
	// cannot tell its sessions apart. CODEX_SESSION_ID is the identity the root
	// thread and all its descendants share; a subagent's shell has its own thread
	// in CODEX_THREAD_ID, which no hook registers.
	{"CODEX_SESSION_ID", "codex"},
	{"CODEX_THREAD_ID", "codex"},
	// Antigravity exports its conversation id the same way.
	{"ANTIGRAVITY_CONVERSATION_ID", "agy"},
	// Grok Build documents the variable for hooks; when the shell tool inherits it,
	// sessions of one process are still told apart.
	{"GROK_SESSION_ID", "grok"},
	{"MUSE_SESSION_ID", "muse"},
	// pi: every tool process has it, each subagent its own value, although they
	// share one process.
	{"PI_SESSION_ID", "pi"},
}

// identify picks the session id this command acts as, where it came from, and the
// harness that named it: -as/$AGM_SESSION, an identity variable, or process
// ancestry (no harness). It does not register anything.
func (c *client) identify(as string) (id, source, harness string, err error) {
	if as != "" {
		return as, asSource, "", nil
	}
	for _, v := range identityVars {
		if id := os.Getenv(v.env); id != "" {
			return id, "env " + v.env, v.harness, nil
		}
	}
	id, pid, err := c.selfID()
	if err != nil {
		return "", "", "", err
	}
	return id, fmt.Sprintf("process ancestry (harness pid %d)", pid), "", nil
}

// session dials and says hello as the identified session: a command, or a hook on an event that can
// carry context. It counts as having told the agent about the mesh.
func session(id string, info broker.SessionInfo) (*client, error) {
	return helloAs(id, info, false, true, "")
}

// helloAs is session for a hook on an event that cannot carry context when presenceOnly is set: the
// daemon then keeps the session untold, and the first hello that can carry context still gets new.
// given: id was typed (-as or $AGM_SESSION) and may not be the name or prefix of a listed
// session; a hook's id is the one its harness chose.
func helloAs(id string, info broker.SessionInfo, presenceOnly, given bool, hierarchy string) (*client, error) {
	c, err := dial()
	if err != nil {
		return nil, err
	}
	typed := id != "" // the -as or $AGM_SESSION value itself, not an env or ancestry id
	var harness string
	if id, _, harness, err = c.identify(id); err != nil {
		c.nc.Close()
		return nil, err
	}
	if given && typed {
		if err := c.requireID(id); err != nil {
			c.nc.Close()
			return nil, err
		}
	}
	info.ID = id
	if info.Harness == "" { // a command's first hello: known as the harness that named it, until a hook says otherwise
		info.Harness = harness
	}
	var res struct {
		ID        string                `json:"id"`
		New       bool                  `json:"new"` // absent from a daemon that predates it: then false
		Hierarchy *broker.HookHierarchy `json:"hierarchy"`
	}
	req := broker.Request{Op: "hello", Session: &info, PresenceOnly: presenceOnly, HookHierarchy: hierarchy}
	if err := c.call(req, &res); err != nil {
		c.nc.Close()
		return nil, err
	}
	c.id, c.fresh, c.hierarchy = id, res.New, res.Hierarchy
	return c, nil
}

// needProtocol fails with daemon_outdated if the running daemon predates broker.Protocol:
// an older daemon silently ignores newer request fields (filters, refs, no_wait) or ops.
// Call it before sending such a request. Nothing is restarted automatically.
func (c *client) needProtocol(feature string) error {
	if c.proto >= broker.Protocol {
		return nil
	}
	var r struct {
		Protocol, Coordination, Idempotency, Role int
		HookHold                                  int `json:"hook_hold"`
		TaskLifecycle                             int `json:"task_lifecycle"`
		DeliveryTracking                          int `json:"delivery_tracking"`
		ReportTo                                  int `json:"report_to"`
	}
	err := c.call(broker.Request{Op: "protocol"}, &r)
	var be *broker.Error
	if errors.As(err, &be) && (be.Code == broker.CodeBadRequest || be.Code == broker.CodeNotRegistered) {
		// A daemon from before the protocol op: "unknown op" after hello, or
		// not_registered before it (anonymous commands such as resolve). Timeouts and
		// transport errors are not answers and stay what they are.
		r.Protocol, err = 1, nil
	}
	if err != nil {
		return err
	}
	c.coordination, c.idempotency, c.hookHold = r.Coordination, r.Idempotency, r.HookHold
	c.taskLifecycle, c.roleSupport, c.reportTo = r.TaskLifecycle, r.Role, r.ReportTo
	c.deliveryTracking = r.DeliveryTracking
	if c.proto = r.Protocol; c.proto < broker.Protocol {
		exe, _ := os.Executable()
		return coded(codeOutdated, fmt.Errorf("the running daemon (protocol %d) is older than this agm (protocol %d) and does not support %s; restart it with this binary: %s restart", r.Protocol, broker.Protocol, feature, shellQuote(cmp(exe, "agm"))))
	}
	return nil
}

func (c *client) needIdempotency() error {
	if err := c.needProtocol("-key"); err != nil {
		return err
	}
	if c.idempotency < broker.IdempotencySupport {
		exe, _ := os.Executable()
		return coded(codeOutdated, fmt.Errorf("the running daemon lacks idempotent sends; restart it with this binary: %s restart", shellQuote(cmp(exe, "agm"))))
	}
	return nil
}

// ponytail: if one harness process hosts several sessions (crush can switch sessions),
// the most recently seen one wins; pass -as when that is ambiguous.
func (c *client) selfID() (string, int, error) {
	var list []broker.SessionInfo
	if err := c.call(broker.Request{Op: "list"}, &list); err != nil {
		return "", 0, err
	}
	var id string
	pidOf := 0
	eachAncestor(func(p proc) bool {
		var best *broker.SessionInfo
		for i := range list {
			if s := &list[i]; s.PID == p.pid && (best == nil || s.LastSeen.After(best.LastSeen)) {
				best = s
			}
		}
		if best == nil {
			return false
		}
		id, pidOf = best.ID, p.pid
		return true
	})
	if id != "" {
		return id, pidOf, nil
	}
	return "", 0, coded(codeNoIdentity, errors.New("no session id: pass -as, set AGM_SESSION, or run inside a registered harness"))
}

type proc struct {
	pid  int
	comm string
}

// eachAncestor visits the parent, then the grandparent, and so on up to 8 levels,
// until visit returns true. It stops at the first match: a level costs a process
// start wherever there is no /proc, which is more than the rest of the command.
func eachAncestor(visit func(proc) bool) {
	pid := os.Getppid()
	for range 8 {
		if pid <= 1 {
			return
		}
		p, ppid, ok := parentOf(pid)
		if !ok || visit(p) {
			return
		}
		pid = ppid
	}
}

// parentOf names the process pid as ps does and gives its parent. /proc is read
// first: on Linux ps reports the same name from there, without a process start.
func parentOf(pid int) (p proc, ppid int, ok bool) {
	if data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil {
		if comm, parent, ok := parseStat(data); ok {
			return proc{pid, comm}, parent, true
		}
	}
	b, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid)).Output()
	f := strings.Fields(string(b))
	if err != nil || len(f) < 2 {
		return proc{}, 0, false
	}
	ppid, err = strconv.Atoi(f[0])
	if err != nil {
		return proc{}, 0, false
	}
	return proc{pid, filepath.Base(strings.Join(f[1:], " "))}, ppid, true
}

// parseStat reads "pid (comm) state ppid ...": comm may hold spaces and parentheses.
func parseStat(data []byte) (comm string, ppid int, ok bool) {
	open, shut := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
	if open < 0 || shut < open {
		return "", 0, false
	}
	f := strings.Fields(string(data[shut+1:])) // state ppid ...
	if len(f) < 2 {
		return "", 0, false
	}
	ppid, err := strconv.Atoi(f[1])
	if err != nil {
		return "", 0, false
	}
	return filepath.Base(string(data[open+1 : shut])), ppid, true
}

// harnessPID is the nearest non-shell ancestor: hooks run as `sh -c ...` under Claude
// Code and Codex, but directly under crush.
func harnessPID() int {
	pid := 0
	eachAncestor(func(p proc) bool {
		switch strings.TrimPrefix(p.comm, "-") {
		case "sh", "bash", "zsh", "dash", "fish", "env":
			return false
		}
		pid = p.pid
		return true
	})
	return pid
}

func (c *client) call(req broker.Request, out any) error {
	c.nextID++
	req.ID = c.nextID
	data, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if len(data) >= broker.MaxFrame { // the daemon would drop the connection
		return coded(codeTooLarge, fmt.Errorf("request is %d bytes encoded, limit %d; share big content with -ref PATH instead", len(data), broker.MaxMessage))
	}
	if _, err := c.nc.Write(append(data, '\n')); err != nil {
		return coded(codeTransport, err)
	}
	for {
		var frame struct {
			broker.Event
			ID     int64           `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *broker.Error   `json:"error"`
		}
		if err := c.next(&frame); err != nil {
			return err
		}
		if frame.Event.Event == "message" {
			c.events = append(c.events, frame.Message)
			continue
		}
		if frame.ID != req.ID {
			continue
		}
		if frame.Error != nil {
			return frame.Error
		}
		if out == nil || len(frame.Result) == 0 {
			return nil
		}
		return json.Unmarshal(frame.Result, out)
	}
}

// waitReply blocks until a message replying to msgID is pushed to this connection.
func (c *client) waitReply(msgID string, timeout time.Duration) (*broker.Message, error) {
	return c.waitReplyUntil(msgID, time.Now().Add(timeout), timeout)
}

// waitReplyUntil is waitReply with an absolute deadline (timeout is for the message).
func (c *client) waitReplyUntil(msgID string, deadline time.Time, timeout time.Duration) (*broker.Message, error) {
	if err := c.nc.SetReadDeadline(deadline); err != nil {
		return nil, coded(codeTransport, err)
	}
	for {
		for _, m := range c.events {
			if m.ReplyTo == msgID {
				return m, nil
			}
		}
		c.events = c.events[:0]
		var ev broker.Event
		if err := c.next(&ev); err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return nil, coded(codeTimeout, fmt.Errorf("no reply to %s within %s; the question stays answerable: %s wait -reply-to %s (or check %s inbox)", msgID, timeout, meshCmd(), msgID, meshCmd()))
			}
			return nil, err
		}
		if ev.Message != nil {
			c.events = append(c.events, ev.Message)
		}
	}
}

func (c *client) next(v any) error {
	if !c.sc.Scan() {
		if err := c.sc.Err(); err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return coded(codeTimeout, err)
			}
			return coded(codeTransport, err)
		}
		return coded(codeTransport, errors.New("daemon closed the connection"))
	}
	return coded(codeTransport, json.Unmarshal(c.sc.Bytes(), v))
}

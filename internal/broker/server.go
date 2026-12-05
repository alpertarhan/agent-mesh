package broker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const outQueue = 256                  // per-connection write buffer; overflow disconnects the slow client
const outBytes = 32 << 20             // at most this many queued bytes: four times the per-session mailbox cap, so a mailbox replay whose frames outgrow the counted bytes cannot close a healthy connection
const writeTimeout = 30 * time.Second // a write that stalls this long closes the connection

const hookHoldTimeout = 30 * time.Second // do not pin mail if the hook stops writing without disconnecting

// A connection is closed when it has not sent its first line by then: every real client
// speaks at once, and a silent one holds its buffers and counts as work for `agm daemon -auto`.
var firstRequestTimeout = 30 * time.Second

// lockedListener owns its lock files: an unreachable os.File is closed by Go's GC.
type lockedListener struct {
	net.Listener
	lock  atomic.Pointer[os.File] // the socket's, from Listen
	state atomic.Pointer[os.File] // the spool's, from ListenDaemon
	once  sync.Once
	err   error
}

func (l *lockedListener) Close() error {
	l.once.Do(func() {
		l.err = l.Listener.Close()
		if state := l.state.Swap(nil); state != nil {
			l.err = errors.Join(l.err, state.Close())
		}
		if lock := l.lock.Swap(nil); lock != nil {
			l.err = errors.Join(l.err, lock.Close())
		}
	})
	return l.err
}

// Listen opens the unix socket at path. A missing parent dir is created 0700; an
// existing one must be private already (no access for group or other) and is left
// as it is, like anything but a socket at path. The socket is 0600. A stale socket
// file is removed; a live one means another daemon is running.
func Listen(path string) (net.Listener, error) {
	dir := filepath.Dir(path)
	if st, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, fmt.Errorf("socket directory %s is not a directory", dir)
	} else if st.Mode()&0o077 != 0 {
		return nil, fmt.Errorf("socket directory %s has mode %o: group or other could reach the mesh socket; make it private (chmod 700) or use another socket path", dir, st.Mode()&0o777)
	}
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket == 0 {
		return nil, fmt.Errorf("%s exists and is not a socket; move it away or use another socket path", path)
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// Hold the lock for the listener's lifetime so racing starters cannot replace its socket.
	lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("daemon already running on %s", path)
	}
	_ = os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, errors.Join(err, lock.Close())
	}
	owned := &lockedListener{Listener: ln}
	owned.lock.Store(lock)
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, errors.Join(err, owned.Close())
	}
	return owned, nil
}

// ListenDaemon is Listen for a daemon that keeps its state at spool: it also takes the
// exclusive lock on spool+".lock", so one daemon uses a directory, whichever socket it
// listens on. A daemon on another socket there fails with an error naming the
// directory. The listener owns both locks: Serve releases them once the in-flight
// handlers finished, the state lock first.
func ListenDaemon(path, spool string) (net.Listener, error) {
	ln, err := Listen(path)
	if err != nil {
		return nil, err
	}
	state, err := os.OpenFile(spool+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, errors.Join(err, ln.Close())
	}
	if err := syscall.Flock(int(state.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		state.Close()
		err = fmt.Errorf("another daemon already uses the state in %s; one daemon per directory - give this socket a directory of its own", filepath.Dir(spool))
		return nil, errors.Join(err, ln.Close())
	}
	ln.(*lockedListener).state.Store(state)
	return ln, nil
}

// Serve accepts connections until ctx is done or ln fails. The locks the listener owns
// (its socket's, and for ListenDaemon the spool's) are released once the in-flight
// handlers finished.
func Serve(ctx context.Context, ln net.Listener, b *Broker) error {
	if owned, ok := ln.(*lockedListener); ok {
		// Stop accepting first, but retain the locks until in-flight mutations finish.
		if lock := owned.lock.Swap(nil); lock != nil {
			defer lock.Close()
		}
		if state := owned.state.Swap(nil); state != nil {
			defer state.Close() // deferred last, so it runs first: whoever gets the socket finds the state free
		}
	}
	go func() { <-ctx.Done(); ln.Close() }()
	var wg sync.WaitGroup
	defer wg.Wait()
	for {
		nc, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if temporaryAcceptError(err) {
				time.Sleep(5 * time.Millisecond) // as net/http does: the condition clears as connections close
				continue
			}
			return err
		}
		if !b.admit() {
			nc.Close() // draining or at the connection cap: closed without being read
			continue
		}
		wg.Add(1)
		go func() { defer wg.Done(); handle(ctx, nc, b); b.release() }()
	}
}

// temporaryAcceptError names the accept errors that pass by themselves: the file
// descriptor limit while another connection is closing, or a client that went away
// before the accept. Returning on one would end the daemon, and with it every
// waiter, presence and handoff it holds.
func temporaryAcceptError(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE) || errors.Is(err, syscall.ECONNABORTED)
}

type conn struct {
	nc      net.Conn
	out     chan []byte
	done    chan struct{}
	once    sync.Once
	queued  atomic.Int64  // bytes sitting in out, written or not yet
	timeout time.Duration // write deadline; zero means writeTimeout

	hookHold *Handoff // owned by the connection's request loop
}

func (c *conn) Push(m *Message) bool { return c.write(Event{Event: "message", Message: m}) }

// PushBytes queues an already framed event line (see framedSink in broker.go);
// the bytes are shared between connections and never mutated after framing.
func (c *conn) PushBytes(data []byte) bool { return c.enqueue(data) }

// write never blocks: a full queue closes the connection.
func (c *conn) write(v any) bool {
	data, err := json.Marshal(v)
	if err != nil {
		return false
	}
	return c.enqueue(append(data, '\n'))
}

func (c *conn) enqueue(data []byte) bool {
	// A closed connection must not report success when its queue has room:
	// with done closed and room free, the select below would pick at random.
	select {
	case <-c.done:
		return false
	default:
	}
	if c.queued.Add(int64(len(data))) > outBytes {
		c.queued.Add(-int64(len(data)))
		c.Close()
		return false
	}
	select {
	case <-c.done:
		c.queued.Add(-int64(len(data)))
		return false
	case c.out <- data:
		// done may have closed while the send raced it: do not report success
		// to a connection that is already gone.
		select {
		case <-c.done:
			return false
		default:
			return true
		}
	default:
		c.queued.Add(-int64(len(data)))
		c.Close()
		return false
	}
}

// writeLoop drains the output queue to the socket. A write stalled past the
// deadline closes the connection: a reader that stopped reading pins neither
// the queue nor this goroutine.
func (c *conn) writeLoop(ctx context.Context) {
	defer c.nc.Close() // unblocks the reader
	timeout := c.timeout
	if timeout <= 0 {
		timeout = writeTimeout
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.done:
			return
		case data := <-c.out:
			_ = c.nc.SetWriteDeadline(time.Now().Add(timeout))
			_, err := c.nc.Write(data)
			c.queued.Add(-int64(len(data)))
			if err != nil {
				c.Close()
				return
			}
		}
	}
}

func (c *conn) Close() {
	c.once.Do(func() {
		close(c.done)
		if c.nc != nil {
			c.nc.Close() // also interrupts a writer blocked by a slow reader
		}
	})
}

func handle(ctx context.Context, nc net.Conn, b *Broker) {
	c := &conn{nc: nc, out: make(chan []byte, outQueue), done: make(chan struct{})}
	stopClose := context.AfterFunc(ctx, c.Close)
	defer stopClose()
	defer nc.Close()
	go c.writeLoop(ctx)

	var self string
	defer func() {
		c.Close()
		if c.hookHold != nil {
			c.hookHold.Release()
		}
		b.UnwatchStudio(c)
		if self != "" {
			b.Detach(self, c)
		}
	}()

	sc := bufio.NewScanner(nc)
	sc.Buffer(make([]byte, 4<<10), MaxFrame)
	_ = nc.SetReadDeadline(time.Now().Add(firstRequestTimeout))
	spoke := false
	for sc.Scan() {
		if !spoke {
			spoke = true
			_ = nc.SetReadDeadline(time.Time{}) // from here the connection may stay silent as long as it likes
		}
		var req Request
		var result any
		var err error
		if err = json.Unmarshal(sc.Bytes(), &req); err != nil {
			err = errf(CodeBadRequest, "invalid json: %v", err)
		} else {
			result, err = dispatch(b, c, &self, &req)
			if err == nil && !readOnlyOp(req.Op) {
				b.StudioPing()
			}
		}
		resp := Response{ID: req.ID, Result: result}
		if err != nil {
			var me *Error
			if !errors.As(err, &me) {
				me = errf(CodeBadRequest, "%v", err)
			}
			resp.Error = me
		}
		if !c.write(resp) {
			return
		}
	}
	var ne net.Error
	if !spoke && errors.As(sc.Err(), &ne) && ne.Timeout() {
		log.Printf("mesh: closed a connection that sent no request for %s", firstRequestTimeout)
	}
}

// readOnlyOp names the ops that cannot change what Studio observes; every other op
// is followed by a ping, so a new op can never leave a viewer stale by omission.
func readOnlyOp(op string) bool {
	switch op {
	case "protocol", "list", "resolve", "studio_traffic", "studio_watch", "studio_show", "history", "show", "inbox", "wait":
		return true
	}
	return false
}

// studioWatcher is the part of a connection Studio pings go through.
type studioWatcher interface{ write(any) bool }

func dispatch(b *Broker, c *conn, self *string, req *Request) (any, error) {
	switch req.Op {
	case "list":
		return b.List(), nil
	case "protocol": // read-only: lets new clients detect an older running daemon
		return map[string]int{
			"protocol":     Protocol,
			"coordination": CoordinationSupport, "idempotency": IdempotencySupport,
			"take_ids": TakeIDsSupport, "hook_hold": HookHoldSupport,
			"task_lifecycle": TaskLifecycleSupport, "role": RoleSupport, "delivery_tracking": 1,
			"studio_traffic": StudioTrafficSupport, "studio_watch": StudioWatchSupport,
			"report_to": ReportToSupport,
		}, nil
	case "resolve": // read-only, like list
		return b.Resolve(req.To)
	case "studio_traffic": // read-only, like list
		return b.Traffic(), nil
	case "studio_watch": // this unbound connection gets studio_changed pings until it closes
		b.WatchStudio(c)
		return true, nil
	case "studio_show": // read-only, like show
		if len(req.IDs) != 1 {
			return nil, errf(CodeBadRequest, "studio_show needs exactly one id")
		}
		return b.StudioShow(req.IDs[0])
	case "shutdown":
		b.Shutdown()
		return nil, nil
	case "spawn": // parent = this connection's session, if it said hello
		name := ""
		if req.Session != nil {
			name = req.Session.Name
		}
		name, depth, err := b.Spawn(*self, name)
		if err != nil {
			return nil, err
		}
		return map[string]any{"name": name, "depth": depth}, nil
	}
	if req.Op == "hello" {
		if req.Session == nil {
			return nil, errf(CodeBadRequest, "session required")
		}
		if *self != "" && *self != req.Session.ID {
			return nil, errf(CodeBadRequest, "connection already bound to %q", *self)
		}
		// new: nothing has told this agent about the mesh yet. A hello that only reports presence
		// creates the session without telling it, so the first hello that can carry context still gets true.
		fresh := b.Untold(req.Session.ID)
		if err := b.Hello(*req.Session, c, req.Subscribe || req.Wait, req.Wait); err != nil {
			return nil, err
		}
		if !req.PresenceOnly {
			b.Tell(req.Session.ID)
		}
		*self = req.Session.ID
		result := map[string]any{"id": *self, "new": fresh}
		if req.HookHierarchy == "always" || req.HookHierarchy == "fresh" && fresh {
			if hierarchy := b.hookHierarchy(*self); hierarchy != nil {
				result["hierarchy"] = hierarchy
			}
		}
		return result, nil
	}
	if *self == "" {
		return nil, errf(CodeNotRegistered, "say hello first")
	}
	switch req.Op {
	case "observe":
		if req.Detached {
			return nil, b.ObserveDetached(*self, req.Presence, req.Progress, c)
		}
		return nil, b.Observe(*self, req.Presence, req.Progress, c)
	case "task":
		return nil, b.SetTask(*self, req.Task)
	case "role":
		return nil, b.SetRole(*self, req.Role)
	case "report_to":
		return nil, b.SetReportsTo(*self, req.Lead)
	case "send":
		return b.Send(*self, req.SendReq, c)
	case "inbox":
		return b.Inbox(*self)
	case "ack":
		return b.Ack(*self, req.IDs) // the ids actually removed
	case "take":
		return b.Take(*self, req.IDs...)
	case "hook_hold":
		if len(req.IDs) == 0 || c.hookHold != nil {
			return nil, errf(CodeBadRequest, "hook_hold requires message ids and no active hold")
		}
		h, err := b.Hold(*self, req.IDs...)
		if err != nil {
			return nil, err
		}
		if len(h.Messages()) != 0 {
			if err := c.nc.SetReadDeadline(time.Now().Add(hookHoldTimeout)); err != nil {
				h.Release()
				return nil, err
			}
			c.hookHold = h
		}
		return h.Messages(), nil
	case "hook_commit":
		h := c.hookHold
		if h == nil {
			return nil, errf(CodeBadRequest, "connection has no active hook hold")
		}
		c.hookHold = nil
		_ = c.nc.SetReadDeadline(time.Time{})
		return nil, h.commit("hook_written")
	case "history": // read-only: own sent/received messages
		return b.History(*self, req.Limit, HistoryFilter{With: req.With, Thread: req.Thread})
	case "wait": // read-only: a reply to one of your questions, now or pushed later
		if len(req.IDs) != 1 {
			return nil, errf(CodeBadRequest, "wait needs exactly one question id")
		}
		return b.Wait(*self, req.IDs[0], c)
	case "track", "seen":
		if len(req.IDs) != 1 {
			return nil, errf(CodeBadRequest, "%s needs one full message id", req.Op)
		}
		return b.Track(*self, req.IDs[0], req.Op == "seen")
	case "show": // read-only
		if len(req.IDs) != 1 {
			return nil, errf(CodeBadRequest, "show needs exactly one id")
		}
		return b.Show(*self, req.IDs[0])
	case "requeue": // hook could not hand taken mail to its harness; own mailbox only
		return nil, b.Requeue(*self, req.Messages)
	case "bye":
		log.Printf("bye %s", *self)
		b.Bye(*self)
		return nil, nil
	}
	return nil, errf(CodeBadRequest, "unknown op %q", req.Op)
}

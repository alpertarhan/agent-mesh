package studio

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// ErrUnknownMessage is returned by FetchMessage when the broker retains no
// message with the requested id.
var ErrUnknownMessage = errors.New("unknown message")

// rpcConn is one direct, unbound broker connection. Studio only ever sends
// protocol, list, studio_traffic, studio_watch and studio_show over it.
type rpcConn struct {
	conn    net.Conn
	scanner *bufio.Scanner
	nextID  int64
	stop    func() bool
}

// dialRPC never starts or wakes a daemon: a missing socket is an error. The
// connection has a 5 s deadline; ctx cancellation closes it.
func dialRPC(ctx context.Context, socketPath string) (*rpcConn, error) {
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		stop()
		conn.Close()
		return nil, err
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64<<10), broker.MaxFrame)
	return &rpcConn{conn: conn, scanner: scanner, stop: stop}, nil
}

func (c *rpcConn) close() {
	c.stop()
	c.conn.Close()
}

// readFrame returns the next line, or an error when the connection ends.
func (c *rpcConn) readFrame() ([]byte, error) {
	if c.scanner.Scan() {
		return c.scanner.Bytes(), nil
	}
	if err := c.scanner.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("daemon closed connection without a response")
}

func (c *rpcConn) call(req broker.Request) (json.RawMessage, error) {
	c.nextID++
	req.ID = c.nextID
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	if _, err := c.conn.Write(append(data, '\n')); err != nil {
		return nil, err
	}
	line, err := c.readFrame()
	if err != nil {
		return nil, err
	}
	var frame struct {
		ID     int64           `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *broker.Error   `json:"error"`
	}
	if err := json.Unmarshal(line, &frame); err != nil {
		return nil, err
	}
	if frame.ID != req.ID {
		return nil, fmt.Errorf("daemon responded out of order: got %d, want %d", frame.ID, req.ID)
	}
	if frame.Error != nil {
		return nil, frame.Error
	}
	if len(frame.Result) == 0 {
		return nil, errors.New("daemon returned no result")
	}
	return frame.Result, nil
}

func (c *rpcConn) capabilities() (map[string]int, error) {
	raw, err := c.call(broker.Request{Op: "protocol"})
	if err != nil {
		return nil, err
	}
	var caps map[string]int
	if err := json.Unmarshal(raw, &caps); err != nil {
		return nil, err
	}
	return caps, nil
}

// FetchSnapshot talks to the daemon over a direct Unix dial. It never
// starts or wakes a daemon: a missing socket is returned as an error.
func FetchSnapshot(ctx context.Context, socketPath string) (Snapshot, error) {
	c, err := dialRPC(ctx, socketPath)
	if err != nil {
		return Snapshot{}, err
	}
	defer c.close()
	caps, err := c.capabilities()
	if err != nil {
		return Snapshot{}, err
	}
	var sessions []broker.SessionInfo
	raw, err := c.call(broker.Request{Op: "list"})
	if err != nil {
		return Snapshot{}, err
	}
	if err := json.Unmarshal(raw, &sessions); err != nil {
		return Snapshot{}, err
	}
	if sessions == nil {
		sessions = []broker.SessionInfo{}
	}
	snap := Snapshot{Sessions: ViewSessions(sessions), Traffic: []TrafficRow{}}
	if caps["studio_traffic"] >= TrafficSupport {
		snap.TrafficSupported = true
		raw, err = c.call(broker.Request{Op: "studio_traffic"})
		if err != nil {
			return Snapshot{}, err
		}
		var traffic []TrafficRow
		if err := json.Unmarshal(raw, &traffic); err != nil {
			return Snapshot{}, err
		}
		if traffic == nil {
			traffic = []TrafficRow{}
		}
		snap.Traffic = traffic
	}
	return snap, nil
}

// FetchMessage returns one retained message via studio_show. It returns
// ErrUnknownMessage when the broker does not know the id.
func FetchMessage(ctx context.Context, socketPath, id string) (*broker.Message, error) {
	c, err := dialRPC(ctx, socketPath)
	if err != nil {
		return nil, err
	}
	defer c.close()
	raw, err := c.call(broker.Request{Op: "studio_show", IDs: []string{id}})
	var be *broker.Error
	if errors.As(err, &be) && be.Code == broker.CodeUnknownMsg {
		return nil, ErrUnknownMessage
	}
	if err != nil {
		return nil, err
	}
	var msg broker.Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	return &msg, nil
}

// Watcher keeps at most one broker connection and calls changed when Studio
// should refetch. changed must not block.
type Watcher struct {
	socketPath string
	changed    func()
	poll       time.Duration
}

func NewWatcher(socketPath string, changed func()) *Watcher {
	return &Watcher{socketPath: socketPath, changed: changed, poll: 2 * time.Second}
}

// Run blocks until ctx ends. It signals on a pushed studio_changed, on every
// poll tick when the daemon lacks studio_watch, and when the daemon appears
// or disappears.
func (w *Watcher) Run(ctx context.Context) {
	backoff := time.Second
	down := false
	for ctx.Err() == nil {
		connected, err := w.session(ctx, down)
		if ctx.Err() != nil {
			return
		}
		if connected {
			backoff = time.Second
		}
		if err != nil {
			if connected || !down {
				w.changed()
			}
			down = true
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if !connected && backoff < 5*time.Second {
			backoff = min(backoff*2, 5*time.Second)
		}
	}
}

// session runs one connection until it fails. connected reports whether the
// handshake succeeded.
func (w *Watcher) session(ctx context.Context, wasDown bool) (connected bool, err error) {
	c, err := dialRPC(ctx, w.socketPath)
	if err != nil {
		return false, err
	}
	defer c.close()
	caps, err := c.capabilities()
	if err != nil {
		return false, err
	}
	watch := caps["studio_watch"] >= broker.StudioWatchSupport
	if watch {
		if _, err := c.call(broker.Request{Op: "studio_watch"}); err != nil {
			return false, err
		}
	}
	if wasDown {
		w.changed()
	}
	if watch {
		_ = c.conn.SetDeadline(time.Time{})
		for {
			line, err := c.readFrame()
			if err != nil {
				return true, err
			}
			var ev struct {
				Event string `json:"event"`
			}
			if json.Unmarshal(line, &ev) == nil && ev.Event == "studio_changed" {
				w.changed()
			}
		}
	}
	// Old daemon: the poll doubles as a liveness probe of the connection.
	tick := time.NewTicker(w.poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return true, ctx.Err()
		case <-tick.C:
		}
		_ = c.conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := c.capabilities(); err != nil {
			return true, err
		}
		w.changed()
	}
}

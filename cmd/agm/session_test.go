package main

import (
	"bufio"
	"net"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// dialSock is a plain connection to a daemon's socket, with a minute per request.
func dialSock(t *testing.T, sock string) *client {
	t.Helper()
	nc, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	_ = nc.SetDeadline(time.Now().Add(time.Minute))
	sc := bufio.NewScanner(nc)
	sc.Buffer(make([]byte, 64<<10), broker.MaxFrame)
	return &client{nc: nc, sc: sc}
}

// testSession is a second agent for a test: one connection with a hello, collecting
// what is pushed to it.
type testSession struct {
	t    *testing.T
	id   string
	conn *client
	msgs []*broker.Message // pushed messages seen so far, oldest first
}

// dialSession says hello as id on its own connection to sock. With subscribe the
// session is pid-less: live only while the connection is open.
func dialSession(t *testing.T, sock, id, name, harness string, subscribe bool) *testSession {
	t.Helper()
	s := &testSession{t: t, id: id, conn: dialSock(t, sock)}
	info := broker.SessionInfo{ID: id, Name: name, Harness: harness}
	if subscribe {
		info.PID = 0
	}
	if err := s.call("hello", broker.Request{Session: &info, Subscribe: subscribe}, nil); err != nil {
		t.Fatal(err)
	}
	return s
}

// call asks one op and keeps what was pushed meanwhile.
func (s *testSession) call(op string, req broker.Request, out any) error {
	s.t.Helper()
	req.Op = op
	err := s.conn.call(req, out)
	s.msgs = append(s.msgs, s.conn.events...)
	s.conn.events = nil
	return err
}

func (s *testSession) send(r broker.SendReq) *broker.Message {
	s.t.Helper()
	var m broker.Message
	if err := s.call("send", broker.Request{SendReq: r}, &m); err != nil {
		s.t.Fatal(err)
	}
	return &m
}

// waitMsg waits for a pushed message matching pred.
func (s *testSession) waitMsg(pred func(*broker.Message) bool, what string) *broker.Message {
	s.t.Helper()
	for _, m := range s.msgs {
		if pred(m) {
			return m
		}
	}
	nc := s.conn.nc
	// One deadline for the whole wait: a scanner does not recover from a read timeout,
	// so a short deadline per attempt would fail every later read at once.
	_ = nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	defer func() { _ = nc.SetReadDeadline(time.Now().Add(time.Minute)) }()
	for {
		var ev broker.Event
		if err := s.conn.next(&ev); err != nil {
			s.t.Fatalf("waiting for %s: %v", what, err)
		}
		if ev.Message != nil {
			s.msgs = append(s.msgs, ev.Message)
			if pred(ev.Message) {
				return ev.Message
			}
		}
	}
}

// listOn returns the session list of the daemon on sock.
func listOn(t *testing.T, sock string) []broker.SessionInfo {
	t.Helper()
	var list []broker.SessionInfo
	if err := dialSock(t, sock).call(broker.Request{Op: "list"}, &list); err != nil {
		t.Fatal(err)
	}
	return list
}

// probeInbox says hello as id on a fresh connection and returns the texts queued for it.
func probeInbox(t *testing.T, sock, id string) []string {
	t.Helper()
	s := dialSession(t, sock, id, "", "", false)
	var msgs []*broker.Message
	if err := s.call("inbox", broker.Request{}, &msgs); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, m := range msgs {
		out = append(out, m.Text)
	}
	return out
}

// findSession returns the first session of list that satisfies pred, or nil.
func findSession(list []broker.SessionInfo, pred func(broker.SessionInfo) bool) *broker.SessionInfo {
	for i := range list {
		if pred(list[i]) {
			return &list[i]
		}
	}
	return nil
}

// slowTiming skips, under -short, a test that waits seconds of real time.
func slowTiming(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("skipped under -short: waits 1.5 s or more of real time; run go test without -short to include it")
	}
}

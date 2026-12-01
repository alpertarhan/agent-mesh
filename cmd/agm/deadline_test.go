package main

import (
	"bytes"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// A daemon that accepts and never answers must not hang a command: a connection whose
// command sets no deadline of its own gets idleDeadline.
func TestDialBoundsASilentDaemon(t *testing.T) {
	old := idleDeadline
	idleDeadline = 200 * time.Millisecond
	t.Cleanup(func() { idleDeadline = old })
	sock := filepath.Join(t.TempDir(), "hang.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var held []net.Conn // kept open, so the client's writes succeed
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			held = append(held, c)
		}
	}()
	t.Setenv("AGM_SOCKET", sock)
	done := make(chan error, 1)
	go func() { done <- run("a", "inbox", nil) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("inbox returned no error on a daemon that never answers")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("inbox hung on a daemon that accepts and never answers")
	}
}

// hook --wait listens after its hello for as long as the harness runs: its connection
// must outlive the deadline a command gets.
func TestHookWaitOutlivesTheDialDeadline(t *testing.T) {
	old := idleDeadline
	idleDeadline = 150 * time.Millisecond
	t.Cleanup(func() { idleDeadline = old })
	b, _ := testBroker(t)
	b.Hello(broker.SessionInfo{ID: "peer", Name: "peer"}, nil, false, false)
	var errOut bytes.Buffer
	done := make(chan error, 1)
	go func() { done <- wait("waiter", broker.SessionInfo{}, &errOut) }()
	ready := time.Now().Add(5 * time.Second)
	for !subscribed(b, "waiter") {
		if time.Now().After(ready) {
			t.Fatal("hook --wait never registered")
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(3 * idleDeadline)
	if _, err := b.Send("peer", broker.SendReq{To: "waiter", Text: "still here"}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var code exitCode
		if !errors.As(err, &code) || int(code) != 2 || !strings.Contains(errOut.String(), "still here") {
			t.Fatalf("hook --wait ended with %v and %q", err, errOut.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hook --wait did not deliver")
	}
}

func subscribed(b *broker.Broker, id string) bool {
	for _, s := range b.List() {
		if s.ID == id {
			return s.Live
		}
	}
	return false
}

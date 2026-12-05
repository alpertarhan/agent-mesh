package main

import (
	"os"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// 3c: link and bridge sessions ("/" ids) are never woken on this host, even
// with a locally-wakeable harness and a live pid.
func TestWakeSkipsLinkIDs(t *testing.T) {
	b, _ := testBroker(t)
	link := broker.SessionInfo{ID: "srv/x", Harness: "codex", PID: os.Getpid()}
	local := broker.SessionInfo{ID: "c", Harness: "codex", PID: os.Getpid()}
	b.Hello(link, nil, false, false)
	b.Hello(local, nil, false, false)
	b.Hello(broker.SessionInfo{ID: "sender"}, nil, false, false)
	if _, err := b.Send("sender", broker.SendReq{To: "srv/x", Text: "hi"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send("sender", broker.SendReq{To: "c", Text: "hi"}, nil); err != nil {
		t.Fatal(err)
	}
	woken := 0
	old := codexDeliver
	t.Cleanup(func() { codexDeliver = old })
	codexDeliver = func(id, text string) error { woken++; return nil }
	w := &waker{b: b}
	w.wake(link)
	if woken != 0 {
		t.Fatalf("a / id was woken %d times", woken)
	}
	w.wake(local)
	if woken != 1 {
		t.Fatalf("a local id was not woken (%d)", woken)
	}
	if mail, _ := b.Inbox("srv/x"); len(mail) != 1 {
		t.Fatalf("the link session's mail did not stay queued: %v", mail)
	}
}

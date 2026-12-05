package main

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

type hookWriterFunc func([]byte) (int, error)

func (f hookWriterFunc) Write(p []byte) (int, error) { return f(p) }

func TestHookCommitsMailOnlyAfterWriting(t *testing.T) {
	for _, name := range []string{"written", "broken stdout"} {
		t.Run(name, func(t *testing.T) {
			b, _ := testBroker(t)
			for _, id := range []string{"sender", "target"} {
				if err := b.Hello(broker.SessionInfo{ID: id}, nil, false, false); err != nil {
					t.Fatal(err)
				}
			}
			msg, err := b.Send("sender", broker.SendReq{To: "target", Text: "handoff canary"}, nil)
			if err != nil {
				t.Fatal(err)
			}
			wrote := false
			out := hookWriterFunc(func(p []byte) (int, error) {
				wrote = true
				if !strings.Contains(string(p), msg.ID) {
					t.Errorf("hook output omitted message %s", msg.ID)
				}
				tracked, err := b.Track("sender", msg.ID, false)
				if err != nil || !tracked.Queued || tracked.Delivery != "unknown" {
					t.Errorf("before stdout completed: track = %+v, %v; want queued and unconfirmed", tracked, err)
				}
				inbox, err := b.Inbox("target")
				if err != nil || len(inbox) != 0 {
					t.Errorf("while output is in flight, another hook can take it: %+v, %v", inbox, err)
				}
				if name == "broken stdout" {
					return 0, io.ErrClosedPipe
				}
				return len(p), nil
			})
			payload := strings.NewReader(`{"session_id":"target","hook_event_name":"UserPromptSubmit"}`)
			if err := hook("claude", nil, payload, out, io.Discard); err != nil || !wrote {
				t.Fatalf("hook did not try to deliver: wrote = %t, err = %v", wrote, err)
			}
			tracked, err := b.Track("sender", msg.ID, false)
			if name == "written" {
				if err != nil || tracked.Queued || tracked.Delivery != "hook_written" {
					t.Fatalf("after stdout completed: track = %+v, %v; want hook_written", tracked, err)
				}
				return
			}
			if err != nil || !tracked.Queued || tracked.Delivery != "unknown" {
				t.Fatalf("after failed stdout: track = %+v, %v; want queued and unconfirmed", tracked, err)
			}
			waitForReleasedHookMail(t, b, msg.ID)
		})
	}
}

func TestHookHoldReleasesOnDisconnect(t *testing.T) {
	b, _ := testBroker(t)
	if err := b.Hello(broker.SessionInfo{ID: "sender"}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	owner, err := session("target", broker.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	defer owner.nc.Close()
	msg, err := b.Send("sender", broker.SendReq{To: "target", Text: "handoff canary"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	var held struct {
		Messages []*broker.Message `json:"messages"`
		Queued   int               `json:"queued"`
	}
	if err := owner.call(broker.Request{Op: "hook_hold", IDs: []string{msg.ID}}, &held); err != nil {
		t.Fatal(err)
	}
	if len(held.Messages) != 1 || held.Messages[0].ID != msg.ID || held.Queued != 0 {
		t.Fatalf("hold returned %+v, want %s and no queued mail", held, msg.ID)
	}

	other, err := session("target", broker.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	defer other.nc.Close()
	if err := other.call(broker.Request{Op: "hook_commit"}, nil); err == nil {
		t.Fatal("a second connection committed the first connection's hold")
	}
	owner.nc.Close()
	waitForReleasedHookMail(t, b, msg.ID)
	tracked, err := b.Track("sender", msg.ID, false)
	if err != nil || !tracked.Queued || tracked.Delivery != "unknown" {
		t.Fatalf("after disconnect: track = %+v, %v; want queued and unconfirmed", tracked, err)
	}
}

func TestHookHoldFitsWireFrame(t *testing.T) {
	b, _ := testBroker(t)
	if err := b.Hello(broker.SessionInfo{ID: "sender"}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	c, err := session("target", broker.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.nc.Close()
	ids := make([]string, 0, 2)
	for range 2 {
		msg, err := b.Send("sender", broker.SendReq{To: "target", Text: strings.Repeat("x", 600_000)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, msg.ID)
	}
	var held struct {
		Messages []*broker.Message `json:"messages"`
		Queued   int               `json:"queued"`
	}
	if err := c.call(broker.Request{Op: "hook_hold", IDs: ids}, &held); err != nil {
		t.Fatalf("hold response did not fit a wire frame: %v", err)
	}
	if len(held.Messages) != 1 || held.Messages[0].ID != ids[0] || held.Queued != 1 {
		t.Fatalf("hold reserved %d messages, want only %s with one queued", len(held.Messages), ids[0])
	}
	inbox, err := b.Inbox("target")
	if err != nil || len(inbox) != 1 || inbox[0].ID != ids[1] {
		t.Fatalf("mail outside the response frame is no longer available: %v, %v", inbox, err)
	}
}

func waitForReleasedHookMail(t *testing.T, b *broker.Broker, id string) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		inbox, err := b.Inbox("target")
		if err != nil {
			t.Fatal(err)
		}
		if len(inbox) == 1 && inbox[0].ID == id {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("mail %s was not released, inbox = %+v", id, inbox)
		}
		time.Sleep(time.Millisecond)
	}
}

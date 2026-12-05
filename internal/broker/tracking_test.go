package broker

import (
	"path/filepath"
	"testing"
	"time"
)

func TestTrackFollowsCommittedEvidence(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	load := func() *Broker {
		t.Helper()
		b, err := New(DefaultLimits(), spool)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	b := load()
	hello(t, b, "alice", "alice")
	hello(t, b, "bob", "bob")
	ids := sendMany(t, b, "take me", "ack me", "host delivery")
	id := ids[0]
	check := func(id, stage string, queued, seen bool) {
		t.Helper()
		r, err := b.Track("alice", id, false)
		if err != nil || r.Queued != queued || (r.SeenAt != nil) != seen || r.Delivery != stage {
			t.Fatalf("status: %+v %v", r, err)
		}
	}
	if _, err := b.Track("alice", id, true); code(err) != CodeUnknownMsg {
		t.Fatalf("sender marked seen: %v", err)
	}
	if _, err := b.Track("stranger", id, false); code(err) != CodeUnknownMsg {
		t.Fatalf("foreign track: %v", err)
	}
	unblock := failJournalAppends(t)
	if _, err := b.Track("bob", id, true); code(err) != CodePersistence {
		t.Fatal(err)
	}
	if _, err := b.Take("bob", id); code(err) != CodePersistence {
		t.Fatal(err)
	}
	check(id, "unknown", true, false)
	unblock()
	r, err := b.Track("bob", id, true)
	if err != nil {
		t.Fatal(err)
	}
	b = load()
	again, err := b.Track("bob", id, true)
	if err != nil || !again.SeenAt.Equal(*r.SeenAt) {
		t.Fatal(again, err)
	}
	check(id, "unknown", true, true)
	msgs, err := b.Take("bob", id)
	if err != nil {
		t.Fatal(err)
	}
	b.Requeue("bob", msgs)
	check(id, "taken", true, true)
	if _, err := b.Ack("bob", []string{ids[1]}); err != nil {
		t.Fatal(err)
	}
	h, err := b.Hold("bob", ids[2])
	if err != nil {
		t.Fatal(err)
	}
	check(ids[2], "unknown", true, false)
	if err := h.Commit(); err != nil {
		t.Fatal(err)
	}
	reply, err := b.Send("bob", SendReq{ReplyTo: id, Text: "done"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	b = load()
	check(ids[1], "acked", false, false)
	check(ids[2], "host_accepted", false, false)
	got, err := b.Track("alice", id, false)
	if err != nil || got.ReplyID != reply.ID {
		t.Fatal(got, err)
	}
}

// Mail that dies with its session in the sweep leaves evidence, on disk too: the
// sender's track then says the queue expired, not that delivery is unknown.
func TestTrackSaysExpiredAfterTheSweep(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	hello(t, b, "alice", "alice")
	if err := b.Hello(SessionInfo{ID: "bob", Name: "bob"}, nil, false, false); err != nil { // offline: no connection, no PID
		t.Fatal(err)
	}
	id := sendMany(t, b, "still queued when bob expired")[0]
	now := time.Now()
	b.now = func() time.Time { return now }
	now = now.Add(b.lim.MailTTL + time.Minute)
	if gone := b.Sweep(); len(gone) != 1 || gone[0] != "bob" {
		t.Fatalf("sweep removed %v, want [bob]", gone)
	}
	if b, err = New(DefaultLimits(), spool); err != nil {
		t.Fatal(err)
	}
	r, err := b.Track("alice", id, false)
	if err != nil || r.Queued || r.Delivery != "expired" {
		t.Fatalf("after the sweep: %+v %v", r, err)
	}
}

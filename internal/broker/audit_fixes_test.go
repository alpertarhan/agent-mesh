package broker

import (
	"os"
	"path/filepath"
	"testing"
)

// Finding 1: a requeue whose spool write fails must not leave the mail only in
// memory; it stays not-queued, exactly as before the call, so a restart cannot
// lose what the caller was told is back in the mailbox.
func TestRequeueReportsPersistenceFailure(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	hello(t, b, "alice", "alice")
	hello(t, b, "bob", "bob")
	m, err := b.Send("alice", SendReq{To: "bob", Text: "hi"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	taken, err := b.Take("bob", m.ID)
	if err != nil || len(taken) != 1 {
		t.Fatalf("take: %v %d", err, len(taken))
	}
	if err := os.Mkdir(spool+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := b.Requeue("bob", taken); code(err) != CodePersistence {
		t.Fatalf("failed requeue error = %v, want persistence_failed", err)
	}
	if in, _ := b.Inbox("bob"); len(in) != 0 {
		t.Fatalf("failed requeue left %d messages in the in-memory mailbox", len(in))
	}
	restored, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if in, _ := restored.Inbox("bob"); len(in) != 0 {
		t.Fatalf("failed requeue left %d messages on disk", len(in))
	}
	if err := os.Remove(spool + ".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := b.Requeue("bob", taken); err != nil {
		t.Fatalf("requeue after recovery: %v", err)
	}
	if in, _ := b.Inbox("bob"); len(in) != 1 {
		t.Fatalf("requeue after recovery queued %d, want 1", len(in))
	}
}

// Finding 3: a connection that is already closed must never report a push as
// delivered; Send trusts Push and otherwise leaves the reply out of the mailbox.
func TestClosedConnPushReportsGone(t *testing.T) {
	c := &conn{out: make(chan []byte, 64), done: make(chan struct{})}
	c.Close()
	for i := 0; i < 64; i++ {
		if c.Push(&Message{Text: "reply"}) {
			t.Fatalf("push %d to a closed connection reported success", i)
		}
	}
	if len(c.out) != 0 {
		t.Fatalf("closed connection queued %d pushes", len(c.out))
	}
}

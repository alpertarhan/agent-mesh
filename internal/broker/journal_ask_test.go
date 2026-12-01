package broker

import (
	"path/filepath"
	"testing"
	"time"
)

// An ask that expired while the daemon was down is dropped by replay, like
// snapshot load drops it: it must not count toward asks in flight or close a
// waitsOn cycle afterwards.
func TestJournalReplayDropsExpiredAsks(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	writeJournal(t, spool,
		journalRecord{Seq: 1, Op: "put", Box: "sessions", Key: "a", Session: &SessionInfo{ID: "a", Name: "a"}},
		journalRecord{Seq: 2, Op: "put", Box: "sessions", Key: "b", Session: &SessionInfo{ID: "b", Name: "b"}},
		journalRecord{Seq: 3, Op: "put", Box: "asks", Key: "q1", Ask: &pendingAsk{From: "a", To: "b", Deadline: time.Now().Add(-time.Minute)}},
	)
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.asks) != 0 {
		t.Fatalf("expired ask survived replay: %v", b.asks)
	}
	sinkA := hello(t, b, "a", "a")
	hello(t, b, "b", "b")
	if _, err := b.Send("a", SendReq{To: "b", Text: "blocking?", ExpectsReply: true}, sinkA); err != nil {
		t.Fatalf("a later blocking ask was refused after replay: %v", err)
	}
}

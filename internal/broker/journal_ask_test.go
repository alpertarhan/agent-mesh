package broker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An ask that expired while the daemon was down is dropped by replay, like
// snapshot load drops it: it must not count toward asks in flight or close a
// waitsOn cycle afterwards.
func TestJournalReplayDropsExpiredAsks(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "spool.json")
	recs := []journalRecord{
		{Seq: 1, Op: "put", Box: "sessions", Key: "a", Session: &SessionInfo{ID: "a", Name: "a"}},
		{Seq: 2, Op: "put", Box: "sessions", Key: "b", Session: &SessionInfo{ID: "b", Name: "b"}},
		{Seq: 3, Op: "put", Box: "asks", Key: "q1", Ask: &pendingAsk{From: "a", To: "b", Deadline: time.Now().Add(-time.Minute)}},
	}
	var log []byte
	for _, r := range recs {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		log = append(log, data...)
		log = append(log, byte(10))
	}
	if err := os.WriteFile(filepath.Join(dir, "spool.log"), log, 0o600); err != nil {
		t.Fatal(err)
	}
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

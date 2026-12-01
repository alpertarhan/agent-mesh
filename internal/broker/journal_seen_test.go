package broker

import (
	"path/filepath"
	"testing"
)

// A seen reset with an empty map must replay as an empty map, not nil: the
// next routed message writes into it.
func TestJournalSeenResetWithEmptyMap(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	writeJournal(t, spool,
		journalRecord{Seq: 1, Op: "put", Box: "sessions", Key: "a", Session: &SessionInfo{ID: "a", Name: "a"}},
		journalRecord{Seq: 2, Op: "put", Box: "sessions", Key: "b", Session: &SessionInfo{ID: "b", Name: "b"}},
		journalRecord{Seq: 3, Op: "reset", Box: "seen", SeenMap: map[string]seenMsg{}, Ring: nil},
	)
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	hello(t, b, "a", "a")
	hello(t, b, "b", "b")
	if _, err := b.Send("a", SendReq{To: "b", Text: "after an empty seen reset"}, nil); err != nil {
		t.Fatalf("send after an empty seen reset: %v", err)
	}
}

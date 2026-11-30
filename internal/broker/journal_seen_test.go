package broker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A seen reset with an empty map must replay as an empty map, not nil: the
// next routed message writes into it.
func TestJournalSeenResetWithEmptyMap(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "spool.json")
	recs := []journalRecord{
		{Seq: 1, Op: "put", Box: "sessions", Key: "a", Session: &SessionInfo{ID: "a", Name: "a"}},
		{Seq: 2, Op: "put", Box: "sessions", Key: "b", Session: &SessionInfo{ID: "b", Name: "b"}},
		{Seq: 3, Op: "reset", Box: "seen", SeenMap: map[string]seenMsg{}, Ring: nil},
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
	hello(t, b, "a", "a")
	hello(t, b, "b", "b")
	if _, err := b.Send("a", SendReq{To: "b", Text: "after an empty seen reset"}, nil); err != nil {
		t.Fatalf("send after an empty seen reset: %v", err)
	}
}

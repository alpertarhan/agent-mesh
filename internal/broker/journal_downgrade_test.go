package broker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// An older daemon rewrites the snapshot without journal_seq and knows no
// journal. Its snapshot is newer than every journal record, so the next load
// discards the journal instead of replaying stale records on top of it.
func TestLoadDiscardsJournalBehindOlderSnapshot(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "spool.json")
	snap, err := json.Marshal(snapshot{Sessions: []SessionInfo{{ID: "kept", Name: "kept"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spool, snap, 0o600); err != nil {
		t.Fatal(err)
	}
	var log []byte
	for _, r := range []journalRecord{
		{Seq: 1, Op: "put", Box: "mailboxes", Key: "kept", Mail: []*Message{{ID: "m1", From: "x", To: "kept", Text: "stale mail"}}},
		{Seq: 2, Op: "put", Box: "sessions", Key: "ghost", Session: &SessionInfo{ID: "ghost", Name: "ghost"}},
	} {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		log = append(log, data...)
		log = append(log, byte(10))
	}
	logPath := filepath.Join(dir, "spool.log")
	if err := os.WriteFile(logPath, log, 0o600); err != nil {
		t.Fatal(err)
	}
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	rows := b.List()
	if len(rows) != 1 || rows[0].ID != "kept" {
		t.Fatalf("stale journal records were replayed: %+v", rows)
	}
	if in, err := b.Inbox("kept"); err != nil || len(in) != 0 {
		t.Fatalf("stale mailbox put was replayed: %v, %v", in, err)
	}
	if st, err := os.Stat(logPath); err != nil || st.Size() != 0 {
		t.Fatalf("journal not discarded: %v (%v)", st, err)
	}
	// And the mesh continues from the snapshot alone.
	hello(t, b, "kept2", "kept2")
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if len(reloaded.List()) != 2 {
		t.Fatalf("state after the discard did not persist: %+v", reloaded.List())
	}
}

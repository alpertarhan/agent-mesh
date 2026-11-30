package broker

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// The ordinary upgrade path: a legacy directory (snapshot without
// journal_seq, no journal) must be compacted at the first startup, so the
// journal written afterwards is not discarded as stale at the next one.
func TestJournalLegacySnapshotSurvivesUpgradeRestart(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	b.mu.Lock()
	if err := b.compactLocked(); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
	// Make the directory legacy: strip journal_seq, take the journal away.
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	var snap map[string]any
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	delete(snap, "journal_seq")
	legacy, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spool, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(spool), "spool.log")); err != nil {
		t.Fatal(err)
	}
	upgraded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	m, err := upgraded.Send("a", SendReq{To: "b", Text: "written after the upgrade"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	restarted, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	shown, err := restarted.Show("b", m.ID)
	if err != nil || shown.Text != "written after the upgrade" {
		t.Fatalf("the post-upgrade send was lost at the next start: %v, %v", shown, err)
	}
}

// If that first legacy compaction cannot write, the daemon must not serve:
// serving would journal on top of a legacy snapshot and lose it all at the
// next start.
func TestJournalLegacyCompactionFailureFailsStart(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	b.mu.Lock()
	if err := b.compactLocked(); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
	data, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}
	var snap map[string]any
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	delete(snap, "journal_seq")
	legacy, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spool, legacy, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(spool), "spool.log")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(spool+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := New(DefaultLimits(), spool); err == nil {
		t.Fatal("startup served on a legacy snapshot it could not compact")
	}
}

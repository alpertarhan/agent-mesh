package broker

import (
	"errors"
	"os"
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
	makeLegacy(t, spool)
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
	makeLegacy(t, spool)
	if err := os.Mkdir(spool+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := New(DefaultLimits(), spool); err == nil {
		t.Fatal("startup served on a legacy snapshot it could not compact")
	}
}

// A directory that cannot be synced must not stop that start: the snapshot is written
// and gains journal_seq, the journal is kept, and the next start replays it.
func TestJournalLegacySnapshotStartsWithoutDirSync(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	b.mu.Lock()
	if err := b.compactLocked(); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
	makeLegacy(t, spool)
	inner := syncDir
	syncDir = func(string) error { return errors.New("operation not supported") }
	t.Cleanup(func() { syncDir = inner })
	upgraded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatalf("a legacy start on a directory that cannot be synced: %v", err)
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

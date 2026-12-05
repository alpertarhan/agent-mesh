package broker

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func journalFiles(t *testing.T, spool string) (snapBytes, logBytes int64, seq int64) {
	t.Helper()
	if data, err := os.ReadFile(spool); err == nil {
		snapBytes = int64(len(data))
		var s snapshot
		if err := json.Unmarshal(data, &s); err == nil && s.JournalSeq != nil {
			seq = *s.JournalSeq
		}
	}
	if st, err := os.Stat(filepath.Join(filepath.Dir(spool), "spool.log")); err == nil {
		logBytes = st.Size()
	}
	return snapBytes, logBytes, seq
}

func TestJournalCompactionThresholds(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	// Record-count threshold: the next commit folds the journal away.
	b.mu.Lock()
	b.journalCount = 10001
	b.mu.Unlock()
	if err := b.SetTask("b", &TaskInfo{Summary: "trigger"}); err != nil {
		t.Fatal(err)
	}
	_, logBytes, seq := journalFiles(t, spool)
	if logBytes != 0 || seq == 0 {
		t.Fatalf("after record threshold: journal %d bytes, snapshot seq %d", logBytes, seq)
	}
	// Byte threshold, relative to the snapshot just written.
	b.mu.Lock()
	b.journalSize = max(1<<20, 2*b.snapSize) + 1
	b.mu.Unlock()
	if err := b.SetTask("b", &TaskInfo{Summary: "trigger 2"}); err != nil {
		t.Fatal(err)
	}
	if _, logBytes, _ := journalFiles(t, spool); logBytes != 0 {
		t.Fatalf("after byte threshold: journal %d bytes", logBytes)
	}
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
		t.Fatal("state differs after compaction and reload")
	}
}

func TestJournalStartupCompaction(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	if _, logBytes, _ := journalFiles(t, spool); logBytes == 0 {
		t.Fatal("no journal to compact at startup")
	}
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	snapBytes, logBytes, seq := journalFiles(t, spool)
	if snapBytes == 0 || logBytes != 0 || seq == 0 {
		t.Fatalf("startup left snapshot %d bytes, journal %d bytes, seq %d", snapBytes, logBytes, seq)
	}
	if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
		t.Fatal("state differs after startup compaction")
	}
}

// The crash window between writing the snapshot and truncating the journal:
// the journal still holds records the snapshot includes, and replay skips them.
func TestJournalCrashBetweenSnapshotAndTruncate(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	b.mu.Lock()
	if err := b.store(); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
	if _, logBytes, _ := journalFiles(t, spool); logBytes == 0 {
		t.Fatal("journal was truncated: no crash window to test")
	}
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
		t.Fatal("records already in the snapshot were applied twice")
	}
}

// A long random run of operations, with compaction forced at random points
// and a fresh broker loading the directory at random points, must always
// reload to exactly the live state.
func TestJournalEquivalenceRandomOps(t *testing.T) {
	// Shrink the three ring caps so eviction (and the reset records and
	// evidence deletion it drives) actually happens in a short run.
	oldMax, oldBytes, oldSeen, oldKeys := HistoryMax, HistoryBytes, seenCap, sendKeyCap
	HistoryMax, HistoryBytes, seenCap, sendKeyCap = 8, 64<<10, 8, 8
	t.Cleanup(func() { HistoryMax, HistoryBytes, seenCap, sendKeyCap = oldMax, oldBytes, oldSeen, oldKeys })
	spool := filepath.Join(t.TempDir(), "spool.json")
	lim := DefaultLimits()
	lim.SendBurst = 100000
	lim.AskTimeout = time.Hour // no wall-clock expiry inside the random mix; the step-600 segment does that on purpose
	b, err := New(lim, spool)
	if err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(1))
	ids := []string{"s0", "s1", "s2", "s3", "s4", "s5"}
	for _, id := range ids {
		if err := b.Hello(SessionInfo{ID: id, Name: id}, nil, false, false); err != nil {
			t.Fatal(err)
		}
	}
	reload := func(step int) {
		t.Helper()
		reloaded, err := New(lim, spool)
		if err != nil {
			t.Fatalf("step %d reload: %v", step, err)
		}
		if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
			t.Fatalf("step %d: reloaded state differs\ngot  %s\nwant %s", step, got, want)
		}
		// The reloaded broker stands in for a process that then exits: its ask
		// timers die with it, or they would journal from a stale disk summary.
		reloaded.mu.Lock()
		for _, a := range reloaded.asks {
			if a.timer != nil {
				a.timer.Stop()
			}
		}
		reloaded.mu.Unlock()
	}
	for i := 0; i < 1200; i++ {
		if i == 600 { // one real timer expiry: the reaper drops the ask and journals the drop
			b.lim.AskTimeout = time.Millisecond
			_, _ = b.Send(ids[0], SendReq{To: ids[1], Text: "expires", ExpectsReply: true, NoWait: true}, nil)
			b.lim.AskTimeout = time.Hour
			time.Sleep(10 * time.Millisecond)
		}
		from, to := ids[rng.Intn(len(ids))], ids[rng.Intn(len(ids))]
		switch rng.Intn(14) {
		case 0, 1, 2: // send (sometimes keyed, sometimes an async ask)
			if from != to {
				req := SendReq{To: to, Text: fmt.Sprintf("msg %d %s", i, string(rune('a'+rng.Intn(26))))}
				if rng.Intn(3) == 0 {
					req.RequestKey = fmt.Sprintf("rk%d", i)
				}
				if rng.Intn(4) == 0 {
					req.ExpectsReply, req.NoWait = true, true
				}
				_, _ = b.Send(from, req, nil)
			}
		case 3: // take
			_, _ = b.Take(to)
		case 4: // ack what is queued
			if msgs, err := b.Inbox(to); err == nil && len(msgs) > 0 {
				_, _ = b.Ack(to, []string{msgs[rng.Intn(len(msgs))].ID})
			}
		case 5: // take and put back
			if msgs, err := b.Take(to); err == nil && len(msgs) > 0 {
				_ = b.Requeue(to, msgs)
			}
		case 6: // bye, and maybe hello again
			b.Bye(to)
			if rng.Intn(2) == 0 {
				_ = b.Hello(SessionInfo{ID: to, Name: to}, nil, false, false)
			}
		case 7: // task and sweep
			_ = b.SetTask(to, &TaskInfo{Summary: fmt.Sprintf("job %d", i), Scope: []string{"/tmp"}})
			b.Sweep()
		case 8: // forced compaction
			b.mu.Lock()
			_ = b.compactLocked()
			b.mu.Unlock()
		case 9: // reload and compare
			reload(i)
		case 10: // track, role, report-to
			if n := len(b.history); n > 0 {
				m := b.history[rng.Intn(n)]
				_, _ = b.Track(m.To, m.ID, true)
			}
			if rng.Intn(2) == 0 {
				_ = b.SetRole(to, &RoleInfo{Name: "role", Description: "does things"})
			} else {
				_ = b.SetRole(to, &RoleInfo{})
			}
			if other := ids[rng.Intn(len(ids))]; other != to {
				_ = b.SetReportsTo(to, other)
			}
		case 11: // a handoff, committed or released
			if msgs, err := b.Inbox(to); err == nil && len(msgs) > 0 {
				heldIDs := make([]string, len(msgs))
				for j, m := range msgs {
					heldIDs[j] = m.ID
				}
				if h, err := b.Hold(to, heldIDs...); err == nil {
					if rng.Intn(2) == 0 {
						_ = h.Commit()
					} else {
						h.Release()
					}
				}
			}
		case 12: // a blocking ask and its reply (either may be refused or late)
			if from != to {
				if q, err := b.Send(from, SendReq{To: to, Text: "blocking?", ExpectsReply: true}, nil); err == nil {
					_, _ = b.Send(to, SendReq{ReplyTo: q.ID, Text: "answer"}, nil)
				}
			}
		case 13: // uncommitted ring growth past the cap, then one commit: reset records
			for j := 0; j < 10; j++ {
				m := &Message{ID: fmt.Sprintf("burst%d-%d", i, j), From: from, To: to, Text: "burst"}
				b.remember(m)
				b.archive(m)
				b.rememberSendKey(keyedSend{Key: fmt.Sprintf("bk%d-%d", i, j), Fingerprint: "x", Message: Message{ID: m.ID, From: from}})
			}
			b.mu.Lock() // one commit of the whole burst: the rings' disk tails are gone, so this must reset them
			b.save()
			b.mu.Unlock()
		}
	}
	reload(1200)
}

// A compaction that keeps failing is retried every 1000 records, not on every
// commit: otherwise each commit pays a full snapshot marshal and write attempt.
func TestJournalCompactionBacksOffAfterFailure(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	if err := os.Mkdir(spool+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.journalCount = 10001
	b.mu.Unlock()
	if err := b.SetTask("b", &TaskInfo{Summary: "over threshold, compaction fails"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(spool + ".tmp"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetTask("b", &TaskInfo{Summary: "still backing off"}); err != nil {
		t.Fatal(err)
	}
	if _, logBytes, _ := journalFiles(t, spool); logBytes == 0 {
		t.Fatal("compaction retried on the very next commit after a failure")
	}
	b.mu.Lock()
	b.journalCount += 1000
	b.mu.Unlock()
	if err := b.SetTask("b", &TaskInfo{Summary: "retry point reached"}); err != nil {
		t.Fatal(err)
	}
	if _, logBytes, _ := journalFiles(t, spool); logBytes != 0 {
		t.Fatal("compaction did not run again after 1000 more records")
	}
}

// Compaction syncs the spool directory between the snapshot rename and the journal
// truncation. Only then does a power loss lose no more than the unsynced journal tail:
// without it the truncation can survive while the rename does not, and the old snapshot
// then lacks every journaled change.
func TestCompactionSyncsDirBeforeTruncating(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	_, logBytes, _ := journalFiles(t, spool)
	if logBytes == 0 {
		t.Fatal("no journal to truncate")
	}
	var syncs int
	inner := syncDir
	syncDir = func(dir string) error {
		syncs++
		snapBytes, _, seq := journalFiles(t, spool)
		if snapBytes == 0 || seq == 0 {
			t.Errorf("directory synced before the new snapshot was in place: %d bytes, seq %d", snapBytes, seq)
		}
		if _, logNow, _ := journalFiles(t, spool); logNow < logBytes { // the trigger's own record made it longer
			t.Errorf("journal is %d bytes at the directory sync, was %d: truncated too early", logNow, logBytes)
		}
		return inner(dir)
	}
	t.Cleanup(func() { syncDir = inner })
	b.mu.Lock()
	b.journalCount = 10001 // the next commit folds the journal away
	b.mu.Unlock()
	if err := b.SetTask("b", &TaskInfo{Summary: "trigger"}); err != nil {
		t.Fatal(err)
	}
	if syncs == 0 {
		t.Fatal("the spool directory was not synced")
	}
	if _, logBytes, _ := journalFiles(t, spool); logBytes != 0 {
		t.Fatalf("journal not truncated: %d bytes", logBytes)
	}
}

// A directory that cannot be synced keeps the journal whole: the save stands, nothing is
// truncated, the state reloads equal, and the next compaction that can sync folds the
// journal away.
func TestCompactionKeepsTheJournalWhenTheDirCannotBeSynced(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	inner := syncDir
	syncDir = func(string) error { return errors.New("operation not supported") }
	t.Cleanup(func() { syncDir = inner })
	b.mu.Lock()
	b.journalCount = 10001 // the next commit wants to compact
	b.mu.Unlock()
	if err := b.SetTask("b", &TaskInfo{Summary: "still saved"}); err != nil {
		t.Fatalf("the save must stand: %v", err)
	}
	if _, logBytes, seq := journalFiles(t, spool); logBytes == 0 || seq == 0 {
		t.Fatalf("snapshot seq %d, journal %d bytes: want the snapshot written and the journal kept", seq, logBytes)
	}
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
		t.Fatal("state differs after a reload with the journal kept")
	}
	syncDir = inner
	b.mu.Lock()
	b.journalCount = b.compactRetryAt // past the back-off, so the next commit compacts again
	b.mu.Unlock()
	if err := b.SetTask("b", &TaskInfo{Summary: "compact now"}); err != nil {
		t.Fatal(err)
	}
	if _, logBytes, _ := journalFiles(t, spool); logBytes != 0 {
		t.Fatalf("journal not truncated once the directory can be synced: %d bytes", logBytes)
	}
}

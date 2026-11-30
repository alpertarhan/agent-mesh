package broker

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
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
	spool := filepath.Join(t.TempDir(), "spool.json")
	lim := DefaultLimits()
	lim.SendBurst = 100000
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
	}
	for i := 0; i < 1200; i++ {
		from, to := ids[rng.Intn(len(ids))], ids[rng.Intn(len(ids))]
		switch rng.Intn(10) {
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
		}
	}
	reload(1200)
}

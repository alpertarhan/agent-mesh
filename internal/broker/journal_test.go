package broker

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"
)

// canonicalState renders everything the spool persists, so a reloaded broker
// can be compared with the live one byte for byte.
func canonicalState(t *testing.T, b *Broker) string {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	type canon struct {
		Sessions  []SessionInfo
		Mailboxes map[string][]*Message
		Asks      map[string]*pendingAsk
		Seen      map[string]seenMsg
		SeenRing  []string
		History   []*Message
		SendKeys  []keyedSend
		Evidence  map[string]DeliveryEvidence
	}
	c := canon{
		Mailboxes: map[string][]*Message{}, Asks: map[string]*pendingAsk{}, Seen: b.seen,
		SeenRing: b.seenRing, History: b.history, Evidence: b.evidence,
	}
	for id, a := range b.asks { // expired asks are dropped by load and by the reaper alike; they are not durable state
		if a.Deadline.After(time.Now()) {
			c.Asks[id] = a
		}
	}
	ids := make([]string, 0, len(b.sessions))
	for id := range b.sessions {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		s := b.sessions[id]
		info := s.info
		info.LastSeen = time.Time{} // hello checkpoints freshness lazily; the journal contract excludes its lag
		c.Sessions = append(c.Sessions, info)
		if len(s.mailbox) > 0 {
			c.Mailboxes[id] = s.mailbox
		}
	}
	for _, k := range b.sendKeyRing {
		c.SendKeys = append(c.SendKeys, b.sendKeys[k])
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// failJournalAppends makes every journal append fail until the returned
// function runs: the failure injection that replaced blocking spool.json.tmp
// once commits stopped rewriting the snapshot.
func failJournalAppends(t *testing.T) func() {
	t.Helper()
	old := journalOpen
	journalOpen = func(string) (io.WriteCloser, error) { return nil, errors.New("journal appends blocked by test") }
	return func() { journalOpen = old }
}

func journalBroker(t *testing.T) (*Broker, string) {
	t.Helper()
	spool := filepath.Join(t.TempDir(), "spool.json")
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	return b, spool
}

func journalOps(t *testing.T, b *Broker) {
	t.Helper()
	hello(t, b, "a", "alice")
	hello(t, b, "b", "bob")
	m, err := b.Send("a", SendReq{To: "b", Text: "one", RequestKey: "k1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send("b", SendReq{To: "a", Text: "two"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.SetTask("b", &TaskInfo{Summary: "work", Scope: []string{"/tmp"}}); err != nil {
		t.Fatal(err)
	}
	taken, err := b.Take("b", m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Requeue("b", taken); err != nil {
		t.Fatal(err)
	}
}

func TestJournalSessionChangesSurviveSendAndReload(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	if err := b.SetRole("a", &RoleInfo{Name: "reviewer", Description: "reviews changes"}); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send("a", SendReq{To: "b", Text: "three"}, nil); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
		t.Fatalf("state differs after send and reload\n got %s\nwant %s", got, want)
	}
}

// writeJournal puts records into spool.log as the daemon writes them, for a load.
func writeJournal(t *testing.T, spool string, recs ...journalRecord) {
	t.Helper()
	var log []byte
	for _, r := range recs {
		data, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		log = append(log, data...)
		log = append(log, '\n')
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(spool), "spool.log"), log, 0o600); err != nil {
		t.Fatal(err)
	}
}

// makeLegacy turns a compacted directory into what an older daemon leaves
// behind: a snapshot without journal_seq and no journal.
func makeLegacy(t *testing.T, spool string) {
	t.Helper()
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
}

// journalOnly makes the journal the only record of the state: commits still
// write the snapshot at this step, so the disk summary is rewound to the
// empty load-time one and both spool files are removed before the commit.
func journalOnly(t *testing.T, b *Broker, spool string) {
	t.Helper()
	b.mu.Lock()
	b.disk = diskSummary{sessions: map[string]uint64{}, mailboxes: map[string]uint64{}, asks: map[string]uint64{}, evidence: map[string]uint64{}}
	b.journalSize, b.journalCount = 0, 0
	if err := os.Remove(spool); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(spool), "spool.log")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := b.journalCommitLocked(); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
}

func TestJournalRoundtrip(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	journalOnly(t, b, spool)
	if st, err := os.Stat(filepath.Join(filepath.Dir(spool), "spool.log")); err != nil || st.Size() == 0 {
		t.Fatalf("journal missing or empty: %v", err)
	}
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
		t.Fatalf("reloaded state differs:\n got %s\nwant %s", got, want)
	}
}

func TestJournalTornLastLineIgnored(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	journalOnly(t, b, spool)
	logPath := filepath.Join(filepath.Dir(spool), "spool.log")
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("{\"seq\":999,\"op\":\"put\",\"box\":\"sess"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
		t.Fatal("torn last line changed the reloaded state")
	}
	// Later writes stay readable: a send after the torn load reloads exactly,
	// and a fresh journal commit rebuilds the state on its own.
	if _, err := reloaded.Send("a", SendReq{To: "b", Text: "after torn"}, nil); err != nil {
		t.Fatal(err)
	}
	again, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, again), canonicalState(t, reloaded); got != want {
		t.Fatal("state after a post-torn send differs after reload")
	}
	journalOnly(t, reloaded, spool)
	third, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, third), canonicalState(t, reloaded); got != want {
		t.Fatal("state after a post-torn journal commit differs after reload")
	}
}

func TestJournalLoadsOldDirectoryWithoutJournal(t *testing.T) {
	b, spool := journalBroker(t)
	journalOps(t, b)
	// An old directory has only the snapshot: write it and take the journal away.
	b.mu.Lock()
	if err := b.store(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(filepath.Dir(spool), "spool.log")); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
	reloaded, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := canonicalState(t, reloaded), canonicalState(t, b); got != want {
		t.Fatal("old directory without a journal loaded differently")
	}
}

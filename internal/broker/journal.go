package broker

import (
	"bytes"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
)

// The journal is an append-only log (spool.log next to spool.json) in front of
// the snapshot: a commit writes only the records that changed since the state
// last known to be on disk, and replaying the records newer than the
// snapshot's journal_seq rebuilds the rest. A reset record carries a whole
// container, so a diff can miss nothing: at worst it is bigger than needed.

type journalRecord struct {
	Seq     int64              `json:"seq"`
	Op      string             `json:"op"`  // append | put | delete | reset
	Box     string             `json:"box"` // sessions | mailboxes | asks | evidence | history | seen | sendkeys
	Key     string             `json:"key,omitempty"`
	Session *SessionInfo       `json:"session,omitempty"`
	Mail    []*Message         `json:"mail,omitempty"` // mailbox put; history append or reset
	Ask     *pendingAsk        `json:"ask,omitempty"`
	Ev      *DeliveryEvidence  `json:"ev,omitempty"`
	Seen    []seenEntry        `json:"seen,omitempty"` // seen append
	SeenMap map[string]seenMsg `json:"seen_map"`       // seen reset: no omitempty, an empty reset must stay a map
	Ring    []string           `json:"ring,omitempty"` // seen reset
	Keys    []keyedSend        `json:"keys,omitempty"` // send key append or reset
}

type seenEntry struct {
	ID   string `json:"id"`
	From string `json:"from"`
	Hop  int    `json:"hop"`
}

// diskSummary is the light picture of the state known to be on disk (snapshot
// plus journal) that a commit diffs against: fingerprints per map key and the
// tail id of each ring.
type diskSummary struct {
	seq         int64
	sessions    map[string]uint64
	mailboxes   map[string]uint64
	asks        map[string]uint64
	evidence    map[string]uint64
	historyTail string
	seenTail    string
	keyTail     string
}

func (d diskSummary) clone() diskSummary {
	return diskSummary{
		seq: d.seq, sessions: maps.Clone(d.sessions), mailboxes: maps.Clone(d.mailboxes),
		asks: maps.Clone(d.asks), evidence: maps.Clone(d.evidence),
		historyTail: d.historyTail, seenTail: d.seenTail, keyTail: d.keyTail,
	}
}

func hashOf(parts ...string) uint64 {
	h := fnv.New64a()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return h.Sum64()
}

func sessionFP(info SessionInfo) uint64 {
	data, _ := json.Marshal(info)
	h := fnv.New64a()
	h.Write(data)
	return h.Sum64()
}

// Messages are immutable once routed, so length plus the end ids fingerprint a
// mailbox: every mutation appends, prepends or removes, all of which move one.
func mailboxFP(mail []*Message) uint64 {
	if len(mail) == 0 {
		return 0
	}
	return hashOf(mail[0].ID, mail[len(mail)-1].ID, strconv.Itoa(len(mail)))
}

func askFP(a *pendingAsk) uint64 {
	async := "s"
	if a.Async {
		async = "a"
	}
	return hashOf(a.From, a.To, strconv.Itoa(a.Hop), a.Deadline.Format("2006-01-02T15:04:05.999999999Z07:00"), async)
}

func evidenceFP(e DeliveryEvidence) uint64 {
	seen := ""
	if e.SeenAt != nil {
		seen = e.SeenAt.Format("2006-01-02T15:04:05.999999999Z07:00")
	}
	return hashOf(e.Delivery, seen)
}

func (b *Broker) journalPath() string {
	return filepath.Join(filepath.Dir(b.spool), "spool.log")
}

// summarizeLocked builds the disk summary of the broker's current state.
func (b *Broker) summarizeLocked(seq int64) diskSummary {
	sum := diskSummary{
		seq: seq, sessions: map[string]uint64{}, mailboxes: map[string]uint64{},
		asks: map[string]uint64{}, evidence: map[string]uint64{},
	}
	for id, s := range b.sessions {
		sum.sessions[id] = sessionFP(s.info)
		if len(s.mailbox) > 0 {
			sum.mailboxes[id] = mailboxFP(s.mailbox)
		}
	}
	for id, a := range b.asks {
		sum.asks[id] = askFP(a)
	}
	for id, e := range b.evidence {
		sum.evidence[id] = evidenceFP(e)
	}
	if n := len(b.history); n > 0 {
		sum.historyTail = b.history[n-1].ID
	}
	if n := len(b.seenRing); n > 0 {
		sum.seenTail = b.seenRing[n-1]
	}
	if n := len(b.sendKeyRing); n > 0 {
		sum.keyTail = b.sendKeyRing[n-1]
	}
	return sum
}

// journalDiffLocked computes the records that take the disk state to the
// current state, plus the summary that will describe the disk afterwards.
// Caller holds b.mu.
func (b *Broker) journalDiffLocked() ([]journalRecord, diskSummary) {
	sum := b.summarizeLocked(b.disk.seq)
	var recs []journalRecord
	put := func(box, key string) journalRecord { return journalRecord{Op: "put", Box: box, Key: key} }
	del := func(box, key string) journalRecord { return journalRecord{Op: "delete", Box: box, Key: key} }

	for id, s := range b.sessions {
		if old, ok := b.disk.sessions[id]; !ok || old != sum.sessions[id] {
			r := put("sessions", id)
			info := s.info
			r.Session = &info
			recs = append(recs, r)
		}
		if len(s.mailbox) > 0 {
			if old, ok := b.disk.mailboxes[id]; !ok || old != sum.mailboxes[id] {
				r := put("mailboxes", id)
				r.Mail = s.mailbox
				recs = append(recs, r)
			}
		} else if _, ok := b.disk.mailboxes[id]; ok {
			recs = append(recs, del("mailboxes", id))
		}
	}
	for id := range b.disk.sessions {
		if _, ok := b.sessions[id]; !ok {
			recs = append(recs, del("sessions", id))
		}
	}
	for id := range b.disk.mailboxes {
		if _, ok := b.sessions[id]; !ok {
			recs = append(recs, del("mailboxes", id))
		}
	}
	for id, a := range b.asks {
		if old, ok := b.disk.asks[id]; !ok || old != sum.asks[id] {
			r := put("asks", id)
			r.Ask = a
			recs = append(recs, r)
		}
	}
	for id := range b.disk.asks {
		if _, ok := b.asks[id]; !ok {
			recs = append(recs, del("asks", id))
		}
	}
	for id, e := range b.evidence {
		if old, ok := b.disk.evidence[id]; !ok || old != sum.evidence[id] {
			r := put("evidence", id)
			ev := e
			r.Ev = &ev
			recs = append(recs, r)
		}
	}
	for id := range b.disk.evidence {
		if _, ok := b.evidence[id]; !ok {
			recs = append(recs, del("evidence", id))
		}
	}
	// Rings: append what came after the disk tail, or reset when the tail is
	// gone (evicted past, or the ring was rebuilt).
	if b.disk.historyTail == "" {
		if len(b.history) > 0 {
			recs = append(recs, journalRecord{Op: "append", Box: "history", Mail: b.history})
		}
	} else if i := slices.IndexFunc(b.history, func(m *Message) bool { return m.ID == b.disk.historyTail }); i < 0 {
		recs = append(recs, journalRecord{Op: "reset", Box: "history", Mail: b.history})
	} else if i+1 < len(b.history) {
		recs = append(recs, journalRecord{Op: "append", Box: "history", Mail: b.history[i+1:]})
	}
	if b.disk.seenTail == "" {
		if len(b.seenRing) > 0 {
			recs = append(recs, journalRecord{Op: "append", Box: "seen", Seen: seenEntries(b, b.seenRing)})
		}
	} else if i := slices.Index(b.seenRing, b.disk.seenTail); i < 0 {
		recs = append(recs, journalRecord{Op: "reset", Box: "seen", SeenMap: maps.Clone(b.seen), Ring: slices.Clone(b.seenRing)})
	} else if i+1 < len(b.seenRing) {
		recs = append(recs, journalRecord{Op: "append", Box: "seen", Seen: seenEntries(b, b.seenRing[i+1:])})
	}
	if b.disk.keyTail == "" {
		if len(b.sendKeyRing) > 0 {
			recs = append(recs, journalRecord{Op: "append", Box: "sendkeys", Keys: keyEntries(b, b.sendKeyRing)})
		}
	} else if i := slices.Index(b.sendKeyRing, b.disk.keyTail); i < 0 {
		recs = append(recs, journalRecord{Op: "reset", Box: "sendkeys", Keys: keyEntries(b, b.sendKeyRing)})
	} else if i+1 < len(b.sendKeyRing) {
		recs = append(recs, journalRecord{Op: "append", Box: "sendkeys", Keys: keyEntries(b, b.sendKeyRing[i+1:])})
	}
	return recs, sum
}

func seenEntries(b *Broker, ids []string) []seenEntry {
	out := make([]seenEntry, 0, len(ids))
	for _, id := range ids {
		s := b.seen[id]
		out = append(out, seenEntry{ID: id, From: s.From, Hop: s.Hop})
	}
	return out
}

func keyEntries(b *Broker, keys []string) []keyedSend {
	out := make([]keyedSend, 0, len(keys))
	for _, k := range keys {
		out = append(out, b.sendKeys[k])
	}
	return out
}

// journalOpen opens the journal for appending; tests replace it to fail writes.
var journalOpen = func(path string) (io.WriteCloser, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
}

// syncDir makes the newest rename in dir durable. Compaction renames the snapshot over
// the old one before it truncates the journal; without this a power loss can keep the
// truncation and lose the rename, and with it every change the old snapshot lacks.
// Journal appends stay unsynced: power loss loses the journal tail since the last
// compaction and nothing else.
var syncDir = func(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

// appendJournalLocked assigns sequence numbers and appends the records in one
// write. On failure the journal is truncated back to its previous size, so a
// failed commit leaves no complete record behind. Caller holds b.mu.
func (b *Broker) appendJournalLocked(recs []journalRecord, sum diskSummary) error {
	if b.spool == "" {
		return nil
	}
	// Even an empty diff is appended (and can fail): DrainIfIdle must prove it
	// can write before it closes the door.
	seq := b.disk.seq
	var buf []byte
	for i := range recs {
		seq++
		recs[i].Seq = seq
		data, err := json.Marshal(recs[i])
		if err != nil {
			return errf(CodePersistence, "message state could not be saved: %v", err)
		}
		buf = append(buf, data...)
		buf = append(buf, '\n')
	}
	f, err := journalOpen(b.journalPath())
	if err != nil {
		return errf(CodePersistence, "message state could not be saved: %v", err)
	}
	_, werr := f.Write(buf)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Truncate(b.journalPath(), b.journalSize) // best effort: a torn tail would be ignored anyway
		return errf(CodePersistence, "message state could not be saved: %v", err)
	}
	b.journalSize += int64(len(buf))
	b.journalCount += len(recs)
	sum.seq = seq
	b.disk = sum
	return nil
}

// journalCommitLocked diffs the current state against the disk summary and
// appends the result. Caller holds b.mu.
func (b *Broker) journalCommitLocked() error {
	recs, sum := b.journalDiffLocked()
	if err := b.appendJournalLocked(recs, sum); err != nil {
		return err
	}
	b.maybeCompactLocked()
	return nil
}

// compactLocked writes the snapshot (with journal_seq set to the last appended
// record), makes the rename durable and truncates the journal. A crash between
// the snapshot and the truncation is safe: replay skips records the snapshot
// already includes. Caller holds b.mu.
func (b *Broker) compactLocked() error {
	if b.spool == "" {
		return nil
	}
	if err := b.store(); err != nil {
		return err
	}
	return b.truncateJournalLocked()
}

// truncateJournalLocked truncates the journal once the snapshot rename is durable.
// When the directory cannot be synced nothing is truncated: the journal stays whole
// and replay skips what the snapshot has, so the caller can try again later.
// Caller holds b.mu.
func (b *Broker) truncateJournalLocked() error {
	if err := syncDir(filepath.Dir(b.spool)); err != nil {
		return errf(CodePersistence, "snapshot directory could not be synced: %v", err)
	}
	if err := os.Truncate(b.journalPath(), 0); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	b.journalSize, b.journalCount = 0, 0
	return nil
}

func (b *Broker) maybeCompactLocked() {
	if b.journalSize <= max(1<<20, 2*b.snapSize) && b.journalCount <= 10000 {
		return
	}
	if b.journalCount < b.compactRetryAt {
		return // a failed compaction is retried after 1000 more records, or at the next startup
	}
	if err := b.compactLocked(); err != nil {
		log.Printf("mesh: spool compaction: %v", err)
		b.compactRetryAt = b.journalCount + 1000
		return
	}
	b.compactRetryAt = 0
}

// replayJournalLocked applies the records newer than seq (the snapshot's
// journal_seq) and adopts the replayed state as the disk summary. It reports
// how many records it applied. Caller holds b.mu (during load, uncontended).
func (b *Broker) replayJournalLocked(seq int64) (int, error) {
	path := b.journalPath()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		b.disk = b.summarizeLocked(seq)
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	// A torn last line (no trailing newline) is ignored, and truncated away so
	// later appends do not glue onto it.
	complete := data
	if n := len(data); n > 0 && data[n-1] != '\n' {
		complete = data[:lastNewline(data)+1]
		if err := os.Truncate(path, int64(len(complete))); err != nil {
			return 0, err
		}
	}
	b.journalSize = int64(len(complete))
	maxSeq := seq
	applied := 0
	var offset int64
	lines := bytes.Split(complete, []byte{'\n'})
	for li, line := range lines {
		if len(line) == 0 {
			continue
		}
		b.journalCount++
		var r journalRecord
		if err := json.Unmarshal(line, &r); err != nil {
			// A line that does not parse ends the replay: records are absolute
			// or appends, so the state so far is consistent. Truncate the bad
			// line and everything after it instead of refusing to start.
			dropped := 0
			for _, rest := range lines[li+1:] {
				if len(rest) > 0 {
					dropped++
				}
			}
			log.Printf("mesh: journal replay stopped at offset %d: %v; truncating there, dropping %d record(s) after it", offset, err, dropped)
			if terr := os.Truncate(path, offset); terr != nil {
				return applied, terr
			}
			b.journalSize = offset
			break
		}
		offset += int64(len(line)) + 1
		if r.Seq <= seq {
			continue
		}
		b.applyJournalLocked(r)
		if r.Seq > maxSeq {
			maxSeq = r.Seq
		}
		applied++
	}
	// Ask timers for asks the journal added or replaced; one that expired
	// while the daemon was down is dropped, as snapshot load drops it.
	for id, a := range b.asks {
		if a.timer != nil {
			continue
		}
		if a.Deadline.After(b.now()) {
			b.addAsk(id, a)
		} else {
			delete(b.asks, id)
		}
	}
	b.trimHistory()
	b.rebuildTrafficLocked()
	b.disk = b.summarizeLocked(maxSeq)
	return applied, nil
}

func lastNewline(data []byte) int {
	for i := len(data) - 1; i >= 0; i-- {
		if data[i] == '\n' {
			return i
		}
	}
	return -1
}

func (b *Broker) applyJournalLocked(r journalRecord) {
	switch r.Box {
	case "sessions":
		if r.Op == "delete" {
			delete(b.sessions, r.Key)
		} else if r.Session != nil {
			s := b.ensure(r.Key)
			info := *r.Session
			info.Live, info.Queued = false, 0
			info.Presence, info.Activity, info.Connected = nil, "", false
			s.info = info
		}
	case "mailboxes":
		if r.Op == "delete" {
			if s, ok := b.sessions[r.Key]; ok {
				s.mailbox = nil
			}
		} else if s, ok := b.sessions[r.Key]; ok {
			s.mailbox = r.Mail
		}
	case "asks":
		if r.Op == "delete" {
			b.dropAsk(r.Key)
		} else if r.Ask != nil {
			if old, ok := b.asks[r.Key]; ok && old.timer != nil {
				old.timer.Stop()
			}
			a := *r.Ask
			b.asks[r.Key] = &a
		}
	case "evidence":
		if r.Op == "delete" {
			delete(b.evidence, r.Key)
		} else if r.Ev != nil {
			b.evidence[r.Key] = *r.Ev
		}
	case "history":
		if r.Op == "reset" {
			b.history = r.Mail
			b.historyBytes = 0
			for _, m := range b.history {
				b.historyBytes += msgSize(m)
			}
		} else {
			for _, m := range r.Mail {
				if m != nil {
					b.history = append(b.history, m)
					b.historyBytes += msgSize(m)
				}
			}
		}
	case "seen":
		if r.Op == "reset" {
			b.seen = maps.Clone(r.SeenMap)
			if b.seen == nil { // a reset written before the field was always present
				b.seen = map[string]seenMsg{}
			}
			b.seenRing = slices.Clone(r.Ring)
		} else {
			for _, e := range r.Seen {
				b.remember(&Message{ID: e.ID, From: e.From, Hop: e.Hop})
			}
		}
	case "sendkeys":
		if r.Op == "reset" {
			b.sendKeys = map[string]keyedSend{}
			b.sendKeyRing = nil
		}
		for _, k := range r.Keys {
			b.rememberSendKey(k)
		}
	}
}

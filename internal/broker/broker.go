package broker

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode"
)

type Limits struct {
	MailboxCap int
	// Mailbox byte bounds: one session's queued mail, and every mailbox together.
	// A message counts its text plus inline attachment content; a ref counts none.
	MailboxBytes   int
	MailBytesTotal int
	SendPerMin     float64
	SendBurst      float64
	MaxHops        int
	AskTimeout     time.Duration
	AsksInFlight   int
	// GC of sessions with no subscriber and no live PID: removed after IdleTTL with an
	// empty mailbox (immediately if their PID is known dead), after MailTTL otherwise.
	IdleTTL time.Duration
	MailTTL time.Duration
	// Spawned sessions: at most SpawnMax live (or pending) at once, nested at most
	// SpawnDepth deep (user-started agents are depth 0).
	SpawnMax   int
	SpawnDepth int
	// Open daemon connections at once; a further one is closed without being read.
	MaxConns int
}

// DefaultMaxConns is the default cap on open daemon connections: far below the file-descriptor limit of
// a machine that still has 1024, and well above what hooks and adapters open at once.
const DefaultMaxConns = 256

func DefaultLimits() Limits {
	return Limits{MailboxCap: 256, MailboxBytes: 8 << 20, MailBytesTotal: 64 << 20, SendPerMin: 20, SendBurst: 10, MaxHops: 8, AskTimeout: 120 * time.Second, AsksInFlight: 4,
		IdleTTL: 10 * time.Minute, MailTTL: 24 * time.Hour, SpawnMax: 8, SpawnDepth: 2, MaxConns: DefaultMaxConns}
}

// Sink receives pushed messages. Push must not block; false means the sink is gone.
// A sink may also take a pre-marshalled frame via framedSink, so one marshal
// serves every subscriber of the same message.
type Sink interface {
	Push(*Message) bool
	Close()
}

// framedSink is the optional Sink extension for sinks that can take an
// already marshalled event frame (the socket connection does).
type framedSink interface {
	PushBytes([]byte) bool
}

// eventPush pushes one message to many sinks, marshalling the event frame at
// most once, lazily, for the framed sinks among them.
type eventPush struct {
	m      *Message
	frame  []byte
	failed bool
}

func (p *eventPush) push(s Sink) bool {
	if fs, ok := s.(framedSink); ok {
		if p.frame == nil && !p.failed {
			if data, err := json.Marshal(Event{Event: "message", Message: p.m}); err == nil {
				p.frame = append(data, '\n')
			} else {
				p.failed = true
			}
		}
		if p.frame != nil {
			return fs.PushBytes(p.frame)
		}
	}
	return s.Push(p.m)
}

type session struct {
	info          SessionInfo
	fingerprint   uint64
	fingerprintOK bool
	helloSaved    time.Time // last successful hello checkpoint, not the last connection
	mailbox       []*Message
	held          map[string]bool // message ids reserved for a Handoff: left out of inbox, take, ack and replay
	subs          map[Sink]bool   // value: exclusive (at most one per session, newest wins)
	tokens        float64
	refill        time.Time
	presence      *Presence // ephemeral: never serialized into the spool
	presenceOwner Sink
	presenceHook  bool // reported by hooks: no owning connection, longer expiry
}

func (s *session) dirty() { s.fingerprint, s.fingerprintOK = 0, false }
func (s *session) fingerprintValue() uint64 {
	if !s.fingerprintOK {
		s.fingerprint, s.fingerprintOK = sessionFP(s.info), true
	}
	return s.fingerprint
}

type pendingAsk struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	Hop      int       `json:"hop"`
	Deadline time.Time `json:"deadline"`
	Async    bool      `json:"async,omitempty"` // asker does not wait: never a deadlock edge, reply always queued
	timer    *time.Timer
	sink     Sink // connection waiting for the reply, if still alive
}

type seenMsg struct {
	From string `json:"from"`
	Hop  int    `json:"hop"`
}

var seenCap = 4096 // a variable so tests can shrink the ring

type Broker struct {
	mu          sync.Mutex
	lim         Limits
	sessions    map[string]*session
	asks        map[string]*pendingAsk
	seen        map[string]seenMsg // recent message id → sender/hop, for reply routing
	seenRing    []string
	sendKeys    map[string]keyedSend // sender + request key → accepted message header/fingerprint
	sendKeyRing []string
	spool       string
	now         func() time.Time
	alive       func(pid int) bool
	spawns      map[string]*spawnRec // pending spawns by lowercased name
	quit        chan struct{}
	quitOnce    sync.Once
	// history: capped copies of routed messages, oldest first (see history.go).
	history      []*Message
	historyBytes int
	trafficCache []TrafficEntry // one entry per history message, built at archive time
	evidence     map[string]DeliveryEvidence
	// watchers: question id → connections of `wait` (value: the session that asked).
	// In memory only; a matching reply is pushed to them in addition to normal delivery.
	watchers map[string]map[Sink]string
	// studioWatchers: unbound connections sent studio_changed pings; studioFP is the
	// last observable state they were told about.
	studioWatchers map[studioWatcher]bool
	studioFP       []byte
	// Waker schedules delivery under the broker lock: it must not block or call the broker.
	// Register work before returning so no scheduled delivery can race the idle checkpoint.
	Waker func(SessionInfo)

	// Journal state (see journal.go): the summary of what is on disk, and the
	// size of spool.log since the last compaction.
	disk           diskSummary
	journalSize    int64
	journalCount   int
	snapSize       int64
	compactRetryAt int // journalCount at which a failed compaction is retried

	// Daemon lifecycle: see Activity, Idle and DrainIfIdle.
	draining  bool
	conns     int       // accepted connections whose handler has not returned
	capLogged time.Time // when the connection cap was last logged
	lastDone  time.Time // when the last handler returned; the start before the first
	finished  uint64    // handlers returned so far
}

// New creates a broker. If spool is non-empty, state is loaded from and saved to it.
func New(lim Limits, spool string) (*Broker, error) {
	if lim.MaxConns <= 0 {
		lim.MaxConns = DefaultMaxConns // a hand-built Limits would otherwise refuse every connection
	}
	b := &Broker{
		evidence:       map[string]DeliveryEvidence{},
		lim:            lim,
		sessions:       map[string]*session{},
		asks:           map[string]*pendingAsk{},
		seen:           map[string]seenMsg{},
		sendKeys:       map[string]keyedSend{},
		spool:          spool,
		now:            time.Now,
		alive:          pidAlive,
		spawns:         map[string]*spawnRec{},
		watchers:       map[string]map[Sink]string{},
		studioWatchers: map[studioWatcher]bool{},
		quit:           make(chan struct{}),
		lastDone:       time.Now(),
	}
	return b, b.load()
}

// dirtyRune reports whitespace/control/format runes: session ids may not contain them
// (ids are identities and are never rewritten, so hello rejects them instead).
func dirtyRune(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

// CleanLine returns s reduced to one visible line: every whitespace, control and
// format rune (unicode.Cf: bidi overrides, zero-width marks) becomes a space, runs
// collapse, ends trim, and at most max runes survive (0 = no cap). Peer-supplied
// identity fields pass through it, so they cannot forge line or message structure.
func CleanLine(s string, max int) string {
	var b strings.Builder
	sp := false
	for _, r := range s {
		if dirtyRune(r) || unicode.IsSpace(r) {
			sp = b.Len() > 0
			continue
		}
		if sp {
			b.WriteByte(' ')
			sp = false
		}
		b.WriteRune(r)
	}
	out := b.String()
	if max > 0 {
		if rs := []rune(out); len(rs) > max {
			out = string(rs[:max])
		}
	}
	return strings.TrimRight(out, " ") // the cap can cut right after a space
}

// Hello registers or refreshes a session. Non-empty fields overwrite stored ones.
// With subscribe, sink receives new messages and the current mailbox is replayed to it.
// An exclusive subscriber closes the previous exclusive one (e.g. background waiters
// that a harness spawns once per turn without dedup).
func (b *Broker) Hello(info SessionInfo, sink Sink, subscribe, exclusive bool) error {
	if strings.TrimSpace(info.ID) == "" {
		return errf(CodeBadRequest, "session id required")
	}
	if len(info.ID) > 256 || CleanLine(info.ID, 0) != info.ID {
		return errf(CodeBadRequest, "session id must be one clean line of at most 256 bytes")
	}
	// Identity fields are peer-supplied and printed everywhere: one clean line each.
	// A harness is matched in lower case everywhere (mail mode, waking, Studio), so that is how it is kept.
	info.Name, info.Harness = CleanLine(info.Name, 64), strings.ToLower(CleanLine(info.Harness, 32))
	info.Cwd, info.Pane = CutUTF8(CleanLine(info.Cwd, 0), 4096), CleanLine(info.Pane, 64)
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.ensure(info.ID)
	before := s.info // ensure already refreshed LastSeen; compare only changes made below
	if info.Harness != "" {
		s.info.Harness = info.Harness
	}
	if info.Name != "" {
		s.info.Name = info.Name
	}
	if rec, ok := b.spawns[strings.ToLower(s.info.Name)]; ok {
		if b.now().Sub(rec.At) > spawnPendingTTL {
			delete(b.spawns, strings.ToLower(s.info.Name)) // stale: a late hello is not the reserved spawn
		} else if s.info.Name != "" && s.info.Parent == "" && s.info.Depth == 0 {
			s.info.Parent, s.info.Depth = rec.Parent, rec.Depth
			delete(b.spawns, strings.ToLower(s.info.Name))
		}
	}
	if s.info.Name == "" {
		s.info.Name = genName(s.info.ID, func(n string) bool {
			for _, o := range b.sessions {
				if o != s && strings.EqualFold(o.info.Name, n) {
					return true
				}
			}
			return false
		})
	}
	if info.Cwd != "" {
		s.info.Cwd = info.Cwd
	}
	if info.PID != 0 {
		s.info.PID = info.PID
	}
	if info.Pane != "" {
		s.info.Pane = info.Pane
	}
	if subscribe && sink != nil {
		if exclusive {
			for old, ex := range s.subs {
				if ex && old != sink {
					delete(s.subs, old)
					old.Close()
				}
			}
		}
		s.subs[sink] = exclusive
		for _, m := range s.mailbox {
			if s.held[m.ID] { // reserved for a delivery in flight: not this subscriber's yet
				continue
			}
			if !(&eventPush{m: m}).push(sink) {
				delete(s.subs, sink)
				break
			}
		}
	}
	// Rebinding for inbox reads changes only LastSeen. Bound its disk lag without
	// deferring identity changes or adding a background flush timer.
	age := s.info.LastSeen.Sub(s.helloSaved)
	if s.info != before || s.helloSaved.IsZero() || age >= 30*time.Second || age < 0 {
		if b.save() {
			s.helloSaved = s.info.LastSeen
		} else {
			s.helloSaved = time.Time{} // retry even if the next hello omits the changed fields
		}
	}
	return nil
}

// Untold reports whether nothing has yet said agent-mesh to this agent in its own context: the
// session is unknown, or known and not told.
func (b *Broker) Untold(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sessions[id]
	return s == nil || !s.info.Told
}

// Tell marks that agent-mesh has been said to this agent in its own context (SessionInfo.Told).
func (b *Broker) Tell(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.sessions[id]; s != nil && !s.info.Told {
		s.info.Told = true
		s.dirty()
		b.save() // with the hello checkpoint, so a restart does not report the session as new again
	}
}

func (b *Broker) ensure(id string) *session {
	s, ok := b.sessions[id]
	if !ok {
		s = &session{info: SessionInfo{ID: id}, subs: map[Sink]bool{}, tokens: b.lim.SendBurst, refill: b.now()}
		b.sessions[id] = s
	}
	s.info.LastSeen = b.now()
	s.dirty()
	return s
}

// Detach removes sink from session id. Asks waiting on it fall back to the mailbox.
func (b *Broker) Detach(id string, sink Sink) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s, ok := b.sessions[id]; ok {
		delete(s.subs, sink)
		if s.presenceOwner == sink {
			s.presenceOwner = nil
		}
		s.info.LastSeen = b.now()
		s.dirty()
	}
	for _, a := range b.asks {
		if a.sink == sink {
			a.sink = nil
		}
	}
	b.unwatch(sink)
}

// Shutdown asks the daemon to exit (e.g. `agm restart` after an upgrade).
func (b *Broker) Shutdown()             { b.quitOnce.Do(func() { close(b.quit) }) }
func (b *Broker) Quit() <-chan struct{} { return b.quit }

// Bye ends session id: subscribers are closed; the session is removed, or, if mail
// is queued, it carries a label (reports_to, task, role) or another session reports
// to it, kept without PID for the sweep (the harness may resume it): pi says bye on
// every shutdown and session switch and comes back with the same id.
func (b *Broker) Bye(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return
	}
	for sink := range s.subs {
		sink.Close()
	}
	clear(s.subs)
	s.presenceOwner = nil
	if len(s.mailbox) == 0 && !labeled(s) && !b.isLeadLocked(id) {
		delete(b.sessions, id)
	} else {
		s.info.PID = 0
		s.dirty()
	}
	b.save()
}

// Sweep garbage-collects stale sessions (see Limits.IdleTTL/MailTTL). Returns removed ids.
func (b *Broker) Sweep() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.now()
	expired := map[string]bool{}
	for id, s := range b.sessions {
		if b.live(s) {
			continue
		}
		idle := now.Sub(s.info.LastSeen)
		dead := s.info.PID != 0 // and not alive, per live()
		if idle >= b.lim.MailTTL || (len(s.mailbox) == 0 && !labeled(s) && (dead || idle >= b.lim.IdleTTL)) {
			expired[id] = true
		}
	}
	// A kept session's lead stays too, and so on up the line: after a reboot nobody says
	// bye, and an unlabeled lead must not vanish from under its workers. So no kept
	// session ever points at a removed one.
	for changed := true; changed; {
		changed = false
		for id, s := range b.sessions {
			if lead := s.info.ReportsTo; !expired[id] && expired[lead] {
				delete(expired, lead)
				changed = true
			}
		}
	}
	gone := slices.Sorted(maps.Keys(expired))
	for _, id := range gone {
		b.expireMailLocked(b.sessions[id])
		delete(b.sessions, id)
	}
	if len(gone) > 0 {
		b.save()
	}
	return gone
}

func (b *Broker) isLeadLocked(id string) bool {
	for _, s := range b.sessions {
		if s.info.ReportsTo == id {
			return true
		}
	}
	return false
}

func labeled(s *session) bool {
	return s.info.ReportsTo != "" || s.info.Task != nil || s.info.Role != nil
}

// expireMailLocked records that the session's queued mail died with it, so a sender's
// track says expired and not unknown. A client may have taken that mail and put it
// back; what the broker knows is that it was queued when the session went.
// Caller holds b.mu and saves.
func (b *Broker) expireMailLocked(s *session) {
	if len(s.mailbox) == 0 {
		return
	}
	queued := make(map[string]bool, len(s.mailbox))
	for _, m := range s.mailbox {
		queued[m.ID] = true
	}
	for _, m := range b.history {
		if m.To == s.info.ID && queued[m.ID] {
			ev := b.evidence[m.ID]
			ev.Delivery = "expired"
			b.evidence[m.ID] = ev
		}
	}
}

// ponytail: kill(pid, 0) is fooled by PID reuse; a reused PID only delays GC, it never deletes a live session.
func (b *Broker) live(s *session) bool {
	return len(s.subs) > 0 || s.presenceOwner != nil || (s.info.PID != 0 && b.alive(s.info.PID))
}

func pidAlive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func (b *Broker) List() []SessionInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.list()
}

func (b *Broker) list() []SessionInfo {
	out := make([]SessionInfo, 0, len(b.sessions))
	for _, s := range b.sessions {
		out = append(out, b.sessionInfo(s))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (b *Broker) hookHierarchy(id string) *HookHierarchy {
	const shown = 8
	b.mu.Lock()
	defer b.mu.Unlock()
	self := b.sessions[id]
	if self == nil {
		return nil
	}
	leadOf := func(s *session) *session {
		for _, id := range []string{s.info.ReportsTo, s.info.Parent} {
			if l := b.sessions[id]; l != nil && l != s {
				return l
			}
		}
		return nil
	}
	label := func(s *session) HookPeer {
		info := b.sessionInfo(s)
		state := info.Activity
		if !info.Live && !info.Connected {
			state = "offline"
		}
		if state == "" {
			state = "unknown"
		}
		return HookPeer{Name: info.Name, State: state}
	}
	note := HookHierarchy{}
	if lead := leadOf(self); lead != nil {
		peer := label(lead)
		note.Lead = &peer
	}
	var reports []*session
	for _, s := range b.sessions {
		if leadOf(s) == self {
			reports = append(reports, s)
		}
	}
	if len(reports) == 0 && note.Lead == nil {
		return nil
	}
	sort.Slice(reports, func(i, j int) bool {
		a, b := strings.ToLower(reports[i].info.Name), strings.ToLower(reports[j].info.Name)
		return a < b || a == b && reports[i].info.ID < reports[j].info.ID
	})
	note.More = max(0, len(reports)-shown)
	for _, s := range reports[:min(shown, len(reports))] {
		note.Reports = append(note.Reports, label(s))
	}
	return &note
}

// Send routes a message from session `from`. sink is the caller's connection; it
// receives the reply directly if r.ExpectsReply and the connection is still alive.
func (b *Broker) Send(from string, r SendReq, sink Sink) (*Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var wake *SessionInfo
	defer func() {
		if wake != nil && b.Waker != nil {
			b.Waker(*wake)
		}
	}()
	src, ok := b.sessions[from]
	if !ok {
		return nil, errf(CodeNotRegistered, "session %q has not said hello", from)
	}
	if strings.TrimSpace(r.Text) == "" {
		return nil, errf(CodeBadRequest, "text required")
	}
	if err := checkRefs(r.Attachments); err != nil {
		return nil, err
	}
	key, replay, err := b.prepareSendKey(from, r)
	if err != nil || replay != nil {
		return replay, err
	}
	hop := 0
	if r.ReplyTo != "" {
		orig, ok := b.seen[r.ReplyTo]
		if !ok {
			return nil, errf(CodeUnknownMsg, "unknown message %q", r.ReplyTo)
		}
		if r.To == "" {
			r.To = orig.From
		}
		hop = orig.Hop + 1
		if r.To == orig.From && b.resurrect(orig.From) {
			defer func() { // the reply failed: leave no empty offline session behind
				if s := b.sessions[orig.From]; s != nil && len(s.mailbox) == 0 && len(s.subs) == 0 {
					delete(b.sessions, orig.From)
				}
			}()
		}
	}
	dst, err := b.resolve(r.To)
	if err != nil {
		return nil, err
	}
	if dst == src {
		return nil, errf(CodeBadRequest, "cannot send to self")
	}
	if hop > b.lim.MaxHops {
		return nil, errf(CodeHopLimit, "reply chain exceeded %d hops", b.lim.MaxHops)
	}
	ask := b.asks[r.ReplyTo]
	if ask != nil && !ask.Deadline.After(b.now()) {
		b.dropAsk(r.ReplyTo) // expired: the reaper may still be waiting for this lock
		ask = nil
	}
	answersAsk := ask != nil && ask.From == dst.info.ID && ask.To == src.info.ID
	if !answersAsk {
		if len(dst.mailbox) >= b.lim.MailboxCap {
			return nil, errf(CodeMailboxFull, "mailbox of %q is full (%d)", dst.info.ID, b.lim.MailboxCap)
		}
		size := messageBytes(r.Text, r.Attachments)
		if used := mailboxBytes(dst); used+size > b.lim.MailboxBytes {
			return nil, errf(CodeMailboxFull, "mailbox of %q would hold %d bytes (%d queued + %d new), limit %d", dst.info.ID, used+size, used, size, b.lim.MailboxBytes)
		}
		total := 0
		for _, s := range b.sessions {
			total += mailboxBytes(s)
		}
		if total+size > b.lim.MailBytesTotal {
			return nil, errf(CodeMailboxFull, "mailboxes together would hold %d bytes (%d queued + %d new), limit %d", total+size, total, size, b.lim.MailBytesTotal)
		}
	}
	if r.NoWait && !r.ExpectsReply {
		return nil, errf(CodeBadRequest, "no_wait needs expects_reply")
	}
	if r.ExpectsReply {
		n := 0 // async asks count too: at most AsksInFlight open questions per sender
		for _, a := range b.asks {
			if a.From == src.info.ID {
				n++
			}
		}
		if n >= b.lim.AsksInFlight {
			return nil, errf(CodeTooManyAsks, "%d asks already pending", n)
		}
		if !r.NoWait && b.waitsOn(dst.info.ID, src.info.ID) { // an async asker never blocks
			return nil, errf(CodeDeadlock, "%q is already waiting on %q; use ask -no-wait (the reply arrives as a message)", dst.info.ID, src.info.ID)
		}
	}
	m := &Message{
		ID: newID(), From: src.info.ID, FromName: src.info.Name, To: dst.info.ID,
		Text: r.Text, Attachments: r.Attachments, ReplyTo: r.ReplyTo, ExpectsReply: r.ExpectsReply,
		Hop: hop, At: b.now(),
	}
	if err := checkSize(m); err != nil {
		return nil, err
	}
	if !b.take(src) {
		return nil, errf(CodeRateLimited, "send rate limit: %.0f messages at once, then %.0f a minute", b.lim.SendBurst, b.lim.SendPerMin)
	}
	var nextAsk *pendingAsk
	if r.ExpectsReply {
		nextAsk = &pendingAsk{From: m.From, To: m.To, Hop: hop, Deadline: m.At.Add(b.lim.AskTimeout), Async: r.NoWait, sink: sink}
		if r.NoWait {
			nextAsk.sink = nil
		}
	}
	answered := ""
	if answersAsk {
		answered = r.ReplyTo
	}
	if key != nil {
		key.Message = *m
	}
	if err := b.persistSend(
		m,
		nextAsk,
		answered,
		key,
	); err != nil {
		src.tokens++ // a rejected send did not consume the sender's allowance
		return nil, err
	}
	if key != nil {
		b.rememberSendKey(*key)
	}
	b.remember(m)
	b.archive(m)
	b.notifyWatchers(m)
	if nextAsk != nil {
		b.addAsk(m.ID, nextAsk)
	}
	if answersAsk {
		b.dropAsk(r.ReplyTo)
		// ponytail: a reply pushed to the waiting ask connection is not queued. It was
		// archived above, so if that process dies before printing it, `wait -reply-to`
		// and `history` still find it until history evicts it. Enqueue + ack if that matters.
		if ask.sink != nil && (&eventPush{m: m}).push(ask.sink) {
			// The durable queue copy was committed before delivery. A failed cleanup
			// can replay it after restart, but cannot lose it.
			b.save()
			return m, nil
		}
	}
	dst.mailbox = append(dst.mailbox, m)
	push := &eventPush{m: m}
	for s := range dst.subs {
		if !push.push(s) {
			delete(dst.subs, s)
		}
	}
	if len(dst.subs) == 0 {
		info := dst.info
		wake = &info
	}
	return m, nil
}

type spawnRec struct {
	Parent string
	Depth  int
	At     time.Time
}

const spawnPendingTTL = 2 * time.Minute // a spawned agent must register within this

// resurrect recreates session id (an asker that GC collected before the reply arrived)
// as an offline mailbox with a generated name, so the reply is queued until that id
// says hello again (MailTTL applies). It reports whether it created the session, so a
// reply that fails later can roll it back; a plain send to a missing target still
// fails with unknown_target.
func (b *Broker) resurrect(id string) (created bool) {
	if _, ok := b.sessions[id]; ok {
		return false
	}
	s := b.ensure(id)
	s.info.Name = genName(s.info.ID, func(n string) bool {
		for _, o := range b.sessions {
			if o != s && strings.EqualFold(o.info.Name, n) {
				return true
			}
		}
		return false
	})
	s.dirty()
	return true
}

// Spawn reserves name for an agent that parent (a session id, or "" for the user)
// is about to start. An empty name gets a generated one. The session that later
// says hello with this name is linked to parent. Returns the name and depth.
func (b *Broker) Spawn(parent, name string) (string, int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	name = CleanLine(name, 64) // same rule as hello, so the later hello still matches
	depth := 1
	if parent != "" {
		p, ok := b.sessions[parent]
		if !ok {
			return "", 0, errf(CodeNotRegistered, "session %q has not said hello", parent)
		}
		depth = p.info.Depth + 1
	}
	if depth > b.lim.SpawnDepth {
		return "", 0, errf(CodeSpawnLimit, "spawn depth %d exceeds %d (spawned agents may spawn only %d level(s) deep)", depth, b.lim.SpawnDepth, b.lim.SpawnDepth-1)
	}
	now := b.now()
	n := 0
	for k, rec := range b.spawns {
		if now.Sub(rec.At) > spawnPendingTTL {
			delete(b.spawns, k)
			continue
		}
		n++
	}
	for _, s := range b.sessions {
		if s.info.Depth > 0 && b.live(s) {
			n++
		}
	}
	if n >= b.lim.SpawnMax {
		return "", 0, errf(CodeSpawnLimit, "%d spawned agents already running (max %d)", n, b.lim.SpawnMax)
	}
	taken := func(n string) bool {
		if _, ok := b.spawns[strings.ToLower(n)]; ok {
			return true
		}
		for _, s := range b.sessions {
			if strings.EqualFold(s.info.Name, n) && b.live(s) {
				return true
			}
		}
		return false
	}
	if name == "" {
		name = genName(newID(), taken)
	} else if taken(name) {
		return "", 0, errf(CodeNameTaken, "a live session or pending spawn is already named %q", name)
	}
	b.spawns[strings.ToLower(name)] = &spawnRec{Parent: parent, Depth: depth, At: now}
	return name, depth, nil
}

// Requeue puts msgs back at the front of session id's mailbox after a failed delivery.
// Only retained mail that was routed to this session goes back, once, under the
// mailbox cap: the client-supplied copies are never trusted, so a requeue cannot
// forge, duplicate or overfill mail. The prepend is saved before success is
// reported: on a failed save the mailbox is exactly as it was, so taken mail is
// never only in memory when a restart hits.
func (b *Broker) Requeue(id string, msgs []*Message) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok || len(msgs) == 0 {
		return nil
	}
	retained := make(map[string]*Message, len(b.history))
	for _, m := range b.history {
		if m.To == id {
			retained[m.ID] = m
		}
	}
	queued := make(map[string]bool, len(s.mailbox))
	for _, m := range s.mailbox {
		queued[m.ID] = true
	}
	var accepted []*Message
	dropped := 0
	for _, m := range msgs {
		if m == nil {
			dropped++
			continue
		}
		r, ok := retained[m.ID]
		if !ok || queued[m.ID] || len(s.mailbox)+len(accepted) >= b.lim.MailboxCap {
			dropped++
			continue
		}
		queued[m.ID] = true
		accepted = append(accepted, r)
	}
	if dropped > 0 {
		// The wire result has no place for this; one line names the loss.
		log.Printf("requeue %s: dropped %d message(s) not retained for this session, already queued, or past the mailbox cap", id, dropped)
	}
	if len(accepted) == 0 {
		return nil
	}
	prev := s.mailbox
	s.mailbox = append(append([]*Message(nil), accepted...), s.mailbox...)
	return b.commit(func() { s.mailbox = prev })
}

// Pending lists sessions with queued mail and no subscriber (candidates for the Waker).
func (b *Broker) Pending() []SessionInfo {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []SessionInfo
	for _, s := range b.sessions {
		if len(s.mailbox) > 0 && len(s.subs) == 0 {
			out = append(out, s.info)
		}
	}
	return out
}

// Inbox returns the oldest queued messages of session id that fit one frame. Messages
// reserved for a delivery in flight (see Hold) are left out.
func (b *Broker) Inbox(id string) ([]*Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return nil, errf(CodeNotRegistered, "session %q has not said hello", id)
	}
	return append([]*Message(nil), batch(unheld(s))...), nil
}

// unheld returns the queued messages no Handoff has reserved. Caller holds b.mu.
func unheld(s *session) []*Message {
	if len(s.held) == 0 {
		return s.mailbox
	}
	free := make([]*Message, 0, len(s.mailbox))
	for _, m := range s.mailbox {
		if !s.held[m.ID] {
			free = append(free, m)
		}
	}
	return free
}

// TakeIDsSupport advertises atomic selection of queued message ids.
const TakeIDsSupport = 1

// Take atomically removes one frame-sized batch and saves that removal. Nonempty ids
// select only those messages, in mailbox order; concurrent takers cannot consume the
// same entry twice. A failed save leaves the mailbox as it was and returns
// persistence_failed: the caller must treat the mail as not taken.
func (b *Broker) Take(id string, ids ...string) ([]*Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return nil, errf(CodeNotRegistered, "session %q has not said hello", id)
	}
	candidates := unheld(s)
	if len(ids) > 0 {
		wanted := make(map[string]bool, len(ids))
		for _, id := range ids {
			wanted[id] = true
		}
		candidates = make([]*Message, 0, min(len(ids), len(candidates)))
		for _, m := range unheld(s) {
			if wanted[m.ID] {
				candidates = append(candidates, m)
				delete(wanted, m.ID)
			}
		}
	}
	msgs := append([]*Message(nil), batch(candidates)...)
	if len(msgs) == 0 {
		return msgs, nil
	}
	remove := make(map[string]int, len(msgs))
	for _, m := range msgs {
		remove[m.ID]++
	}
	if err := b.dropMailbox(s, "taken", func(m *Message) bool {
		if remove[m.ID] > 0 {
			remove[m.ID]--
			return true
		}
		return false
	}); err != nil {
		return nil, err
	}
	return msgs, nil
}

// Ack removes the given delivered messages from session id's mailbox, saves that
// removal and returns the ids it actually removed. Ids not queued there (unknown,
// foreign, already gone, reserved for a delivery in flight) are ignored. A failed save
// leaves the mailbox as it was and returns persistence_failed.
func (b *Broker) Ack(id string, ids []string) ([]string, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return nil, errf(CodeNotRegistered, "session %q has not said hello", id)
	}
	drop := make(map[string]bool, len(ids))
	for _, id := range ids {
		drop[id] = true
	}
	for id := range drop {
		if s.held[id] {
			delete(drop, id)
		}
	}
	removed := []string{}
	for _, m := range s.mailbox {
		if drop[m.ID] {
			removed = append(removed, m.ID)
		}
	}
	if err := b.dropMailbox(s, "acked", func(m *Message) bool { return drop[m.ID] }); err != nil {
		return nil, err
	}
	return removed, nil
}

// dropMailbox removes the messages for which drop reports true and saves. On a failed
// save the mailbox is exactly as it was, order included, so nothing is handed over
// that is not also gone from disk. Caller holds b.mu.
func (b *Broker) dropMailbox(s *session, stage string, drop func(*Message) bool) error {
	prev := s.mailbox
	removed := map[string]bool{}
	kept := make([]*Message, 0, len(prev))
	for _, m := range prev {
		if drop(m) {
			removed[m.ID] = true
		} else {
			kept = append(kept, m)
		}
	}
	if len(kept) == len(prev) {
		return nil
	}
	previousEvidence := b.evidence
	b.evidence = maps.Clone(previousEvidence)
	for _, m := range b.history {
		if m.To == s.info.ID && removed[m.ID] {
			ev := b.evidence[m.ID]
			ev.Delivery = stage
			b.evidence[m.ID] = ev
		}
	}
	s.mailbox = kept
	return b.commit(func() {
		s.mailbox = prev
		b.evidence = previousEvidence
	})
}

// HookHoldSupport advertises a connection-owned hold for shell hook output.
const HookHoldSupport = 1

// Handoff keeps delivered messages queued and on disk until committed, so a daemon
// crash on the way only replays them. A restart ends every in-memory handoff.
type Handoff struct {
	b    *Broker
	s    *session // as it was when held: a replaced session is never touched through it
	msgs []*Message
}

// Hold reserves the given queued messages of session id for one delivery. While they
// are reserved, inbox, take, ack and a new subscriber's replay leave them out, so a
// hook firing on the same turn cannot deliver them a second time. Nothing is saved.
func (b *Broker) Hold(id string, ids ...string) (*Handoff, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return nil, errf(CodeNotRegistered, "session %q has not said hello", id)
	}
	h := &Handoff{b: b, s: s}
	for _, m := range s.mailbox {
		if s.held[m.ID] || !slices.Contains(ids, m.ID) {
			continue
		}
		h.msgs = append(h.msgs, m)
	}
	h.msgs = batch(h.msgs)
	if s.held == nil && len(h.msgs) != 0 {
		s.held = map[string]bool{}
	}
	for _, m := range h.msgs {
		s.held[m.ID] = true
	}
	return h, nil
}

// Messages returns the reserved messages in mailbox order.
func (h *Handoff) Messages() []*Message { return h.msgs }

// Release ends the handoff without removing anything: the host did not take the mail.
func (h *Handoff) Release() {
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	h.unhold()
}

// Commit ends the handoff after the host took the mail: it removes the messages and
// saves that. When the save fails they stay queued and are delivered again.
func (h *Handoff) Commit() error {
	return h.commit("host_accepted")
}

func (h *Handoff) commit(delivery string) error {
	h.b.mu.Lock()
	defer h.b.mu.Unlock()
	defer h.unhold()
	if h.b.sessions[h.s.info.ID] != h.s {
		return nil // the session was replaced meanwhile: its mailbox is not ours to change
	}
	// Only this handoff's own messages: another handoff may hold others meanwhile.
	return h.b.dropMailbox(h.s, delivery, func(m *Message) bool { return slices.Contains(h.msgs, m) })
}

// unhold drops the reservation. Caller holds b.mu.
func (h *Handoff) unhold() {
	for _, m := range h.msgs {
		delete(h.s.held, m.ID)
	}
}

// Resolve returns the session that a message to `to` would reach (same rules as
// Send). Read-only.
func (b *Broker) Resolve(to string) (SessionInfo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, err := b.resolve(to)
	if err != nil {
		return SessionInfo{}, err
	}
	return b.sessionInfo(s), nil
}

// resolve finds a session by exact id, name (case-insensitive, optionally
// qualified as name@harness), or unique id prefix. When several match, live ones
// win; still several = ambiguous.
func (b *Broker) resolve(to string) (*session, error) {
	if to == "" {
		return nil, errf(CodeBadRequest, "target required")
	}
	if s, ok := b.sessions[to]; ok {
		return s, nil
	}
	name, harness := to, ""
	if i := strings.LastIndexByte(to, '@'); i > 0 {
		name, harness = to[:i], to[i+1:]
	}
	var byName, byPrefix []*session
	for id, s := range b.sessions {
		if strings.EqualFold(s.info.Name, name) && (harness == "" || strings.EqualFold(s.info.Harness, harness)) {
			byName = append(byName, s)
		}
		if strings.HasPrefix(id, to) {
			byPrefix = append(byPrefix, s)
		}
	}
	for _, cands := range [][]*session{byName, byPrefix} {
		if len(cands) > 1 {
			var live []*session
			for _, s := range cands {
				if b.live(s) {
					live = append(live, s)
				}
			}
			if len(live) > 0 {
				cands = live
			}
		}
		switch len(cands) {
		case 0:
			continue
		case 1:
			return cands[0], nil
		}
		desc := make([]string, len(cands))
		for i, s := range cands {
			desc[i] = fmt.Sprintf("%s (%s, %s)", s.info.ID, s.info.Harness, s.info.Cwd)
		}
		sort.Strings(desc)
		return nil, errf(CodeAmbiguous, "%q matches %d sessions, use an id: %s", to, len(cands), strings.Join(desc, "; "))
	}
	var live []string
	for _, s := range b.sessions {
		if b.live(s) {
			live = append(live, s.info.Name+"@"+s.info.Harness)
		}
	}
	sort.Strings(live)
	if len(live) > 12 {
		live = append(live[:12], "...")
	}
	return nil, errf(CodeUnknownTarget, "no session %q; live sessions: %s", to, strings.Join(live, ", "))
}

// waitsOn reports whether `from` transitively waits (via pending blocking asks) on `target`.
func (b *Broker) waitsOn(from, target string) bool {
	seen := map[string]bool{}
	stack := []string{from}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cur == target {
			return true
		}
		if seen[cur] {
			continue
		}
		seen[cur] = true
		for _, a := range b.asks {
			if a.From == cur && !a.Async {
				stack = append(stack, a.To)
			}
		}
	}
	return false
}

// messageBytes is what one message costs a mailbox: its text plus the bytes of
// its inline attachments. A ref carries no content; the receiver reads the file.
func messageBytes(text string, atts []Attachment) int {
	n := len(text)
	for _, a := range atts {
		if a.Type != "ref" {
			n += len(a.Content)
		}
	}
	return n
}

func mailboxBytes(s *session) int {
	n := 0
	for _, m := range s.mailbox {
		n += messageBytes(m.Text, m.Attachments)
	}
	return n
}

func (b *Broker) take(s *session) bool {
	now := b.now()
	s.tokens = min(b.lim.SendBurst, s.tokens+now.Sub(s.refill).Minutes()*b.lim.SendPerMin)
	s.refill = now
	if s.tokens < 1 {
		return false
	}
	s.tokens--
	return true
}

func (b *Broker) remember(m *Message) {
	b.seen[m.ID] = seenMsg{From: m.From, Hop: m.Hop}
	b.seenRing = append(b.seenRing, m.ID)
	if len(b.seenRing) > seenCap {
		delete(b.seen, b.seenRing[0])
		delete(b.watchers, b.seenRing[0]) // a reply to an evicted id can no longer be routed to them
		b.seenRing = b.seenRing[1:]
	}
}

func (b *Broker) addAsk(id string, a *pendingAsk) {
	b.asks[id] = a
	a.timer = time.AfterFunc(time.Until(a.Deadline), func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.asks[id] == a {
			b.dropAsk(id)
			b.save()
		}
	})
}

func (b *Broker) dropAsk(id string) {
	if a, ok := b.asks[id]; ok {
		if a.timer != nil { // an ask replayed from the journal has none until the fixup
			a.timer.Stop()
		}
		delete(b.asks, id)
	}
}

func newID() string {
	var buf [8]byte
	_, _ = rand.Read(buf[:])
	return hex.EncodeToString(buf[:])
}

// --- spool ---

type snapshot struct {
	// A pointer, written at every compaction even when zero: a snapshot without
	// the key comes from an older daemon that knows no journal (see load).
	JournalSeq *int64                      `json:"journal_seq,omitempty"`
	Evidence   map[string]DeliveryEvidence `json:"delivery_evidence,omitempty"`
	Sessions   []SessionInfo               `json:"sessions"`
	Mailboxes  map[string][]*Message       `json:"mailboxes"`
	Asks       map[string]*pendingAsk      `json:"asks"`
	Seen       map[string]seenMsg          `json:"seen"`
	SeenRing   []string                    `json:"seen_ring"`
	History    []*Message                  `json:"history,omitempty"`
	SendKeys   []keyedSend                 `json:"send_keys,omitempty"`
}

// persistSend commits a private copy before exposing a message to subscribers or
// reply watchers. Copy only mutated containers; message bodies stay immutable.
func (b *Broker) persistSend(m *Message, ask *pendingAsk, answered string, key *keyedSend) error {
	if b.spool == "" {
		return nil
	}
	staged := &Broker{
		evidence: b.evidence, spool: b.spool, sessions: maps.Clone(b.sessions), asks: b.asks,
		disk: b.disk, journalSize: b.journalSize, journalCount: b.journalCount, snapSize: b.snapSize, compactRetryAt: b.compactRetryAt,
		seen: maps.Clone(b.seen), seenRing: slices.Clone(b.seenRing),
		history: slices.Clone(b.history), historyBytes: b.historyBytes,
		sendKeys: b.sendKeys, sendKeyRing: b.sendKeyRing,
	}
	// Change containers only when this staged commit writes them.
	if ask != nil || answered != "" {
		staged.asks = maps.Clone(b.asks)
	}
	if len(b.history)+1 > HistoryMax || b.historyBytes+msgSize(m) > HistoryBytes {
		staged.evidence = maps.Clone(b.evidence)
	}
	if key != nil {
		staged.sendKeys = maps.Clone(b.sendKeys)
		staged.sendKeyRing = slices.Clone(b.sendKeyRing)
		staged.rememberSendKey(*key)
	}
	dst := *b.sessions[m.To]
	dst.mailbox = append(slices.Clone(dst.mailbox), m)
	staged.sessions[m.To] = &dst
	staged.remember(m)
	staged.archive(m)
	if ask != nil {
		staged.asks[m.ID] = ask
	}
	delete(staged.asks, answered)
	if err := staged.journalCommitLocked(); err != nil {
		return err
	}
	b.disk, b.journalSize, b.journalCount, b.snapSize, b.compactRetryAt = staged.disk, staged.journalSize, staged.journalCount, staged.snapSize, staged.compactRetryAt
	return nil
}

// commit is the strict persistence behaviour: it journals the change and, when
// the append fails, runs restore so the caller's state is exactly as it was,
// then returns the error. persistSend does not use it: it stages a private copy
// and exposes the message only after its write. Callers hold b.mu.
func (b *Broker) commit(restore func()) error {
	if err := b.journalCommitLocked(); err != nil {
		if restore != nil {
			restore()
		}
		return err
	}
	return nil
}

// save is the best-effort persistence behaviour: it logs a failed journal
// append for mutations that must not fail their caller (hello, bye, sweep,
// tell, ask expiry) and reports whether the state reached disk.
func (b *Broker) save() bool {
	if err := b.journalCommitLocked(); err != nil {
		log.Printf("mesh: spool save: %v", err)
		return false
	}
	return true
}

// shortcut: rewrites the whole snapshot, O(state); use an append-only log if profiles require it.
func (b *Broker) store() error {
	if b.spool == "" {
		return nil
	}
	seq := b.disk.seq
	snap := snapshot{JournalSeq: &seq, Evidence: b.evidence, Mailboxes: map[string][]*Message{}, Asks: b.asks, Seen: b.seen, SeenRing: b.seenRing, History: b.history}
	for _, key := range b.sendKeyRing {
		snap.SendKeys = append(snap.SendKeys, b.sendKeys[key])
	}
	for id, s := range b.sessions {
		snap.Sessions = append(snap.Sessions, s.info)
		if len(s.mailbox) > 0 {
			snap.Mailboxes[id] = s.mailbox
		}
	}
	data, err := json.Marshal(snap)
	if err == nil {
		// Sync before the rename: compaction truncates the journal right after,
		// and on power loss the rename must not become visible before the bytes.
		tmp := b.spool + ".tmp"
		var f *os.File
		if f, err = os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600); err == nil {
			if _, err = f.Write(data); err == nil {
				err = f.Sync()
			}
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		if err == nil {
			err = os.Rename(tmp, b.spool)
		}
	}
	if err != nil {
		return errf(CodePersistence, "message state could not be saved: %v", err)
	}
	b.snapSize = int64(len(data))
	b.disk = b.summarizeLocked(b.disk.seq) // the snapshot on disk is now exactly this state
	return nil
}

func (b *Broker) load() error {
	if b.spool == "" {
		return nil
	}
	var snap snapshot
	data, err := os.ReadFile(b.spool)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(data, &snap); err != nil {
			return err
		}
		b.snapSize = int64(len(data))
	}
	for _, info := range snap.Sessions {
		s := b.ensure(info.ID)
		info.Live, info.Queued = false, 0
		info.Presence, info.Activity, info.Connected = nil, "", false
		s.info = info
		s.mailbox = snap.Mailboxes[info.ID]
	}
	if snap.Seen != nil {
		b.seen, b.seenRing = snap.Seen, snap.SeenRing
	}
	for _, m := range snap.History {
		if m != nil {
			if ev, ok := snap.Evidence[m.ID]; ok {
				b.evidence[m.ID] = ev
			}
			b.history = append(b.history, m)
			b.historyBytes += msgSize(m)
		}
	}
	b.trimHistory()
	b.rebuildTrafficLocked()
	for _, key := range snap.SendKeys {
		b.rememberSendKey(key)
	}
	for id, a := range snap.Asks {
		if a.Deadline.After(b.now()) {
			b.addAsk(id, a)
		}
	}
	seq := int64(0)
	legacy := data != nil && snap.JournalSeq == nil // written by an older daemon, or by this one before journal_seq
	if snap.JournalSeq != nil {
		seq = *snap.JournalSeq
	} else if data != nil {
		// The snapshot exists but has no journal_seq: an older daemon rewrote
		// it, so it is newer than every journal record. Discard the journal
		// rather than replay stale records on top of it.
		if _, err := os.Stat(b.journalPath()); err == nil {
			if err := os.Truncate(b.journalPath(), 0); err != nil {
				return err
			}
			log.Printf("mesh: discarded %s: an older daemon rewrote the snapshot without journal_seq; continuing from the snapshot", b.journalPath())
		}
	}
	applied, err := b.replayJournalLocked(seq)
	if err != nil {
		return err
	}
	if applied > 0 || legacy {
		// Fold a replayed journal into the snapshot once, so the next start is
		// cheap; a legacy snapshot must gain journal_seq now, or the journal
		// written from here on would be discarded as stale at the next start.
		// Only a snapshot that cannot be written stops a legacy start: a directory
		// that cannot be synced just keeps the journal, and replay handles that.
		cerr := b.store()
		if legacy && cerr != nil {
			return cerr // serving would lose the journal at the next start
		}
		if cerr == nil {
			cerr = b.truncateJournalLocked()
		}
		if cerr != nil {
			log.Printf("mesh: spool compaction at startup: %v", cerr)
		}
	}
	return nil
}

// admit counts a connection the daemon accepted. It refuses once the broker drains,
// and past MaxConns: that connection is then closed without being read, so no request
// reaches a daemon on its way out, and silent connections cannot pile up.
func (b *Broker) admit() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.draining {
		return false
	}
	if b.conns >= b.lim.MaxConns {
		// At most one line a minute: a saturated daemon with churn refuses every hook.
		if now := b.now(); now.Sub(b.capLogged) >= time.Minute {
			log.Printf("mesh: %d connections open, closing new ones without reading them", b.lim.MaxConns)
			b.capLogged = now
		}
		return false
	}
	b.conns++
	return true
}

// release marks a connection's handler done. The visit counts as activity even when
// it began and ended between two daemon ticks.
func (b *Broker) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.conns--
	b.finished++
	b.lastDone = time.Now()
}

// WakeWork is the daemon's wake bookkeeping for an idle exit. Every method is
// called with the broker lock held and must not call back into the broker.
type WakeWork interface {
	Busy() bool                                // a wake is scheduled or in flight
	Done() time.Time                           // when the last delivery handed mail over
	Owed(info SessionInfo, newest string) bool // the newest queued message still needs a wake
}

// tailLocked is the id of the session's newest queued message, or "" without mail.
// Idle compares with it.
func tailLocked(s *session) string {
	if len(s.mailbox) == 0 {
		return ""
	}
	return s.mailbox[len(s.mailbox)-1].ID
}

// Tail is the id of the session's newest queued message, or "" without mail.
func (b *Broker) Tail(id string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sessions[id]
	if s == nil {
		return ""
	}
	return tailLocked(s)
}

// Idle reports whether a daemon exit now would cut nothing short: the grace has
// passed since the last connection handler or wake delivery ended; no connection is
// accepted and not handled yet (a client that never says hello and a watch-only
// subscriber count); no unexpired ask or spawn reservation (one that expired but
// was not purged yet does not); and no queued mail that work still owes a wake.
// Offline mail and history alone are not work. Everything is checked under the
// broker lock, so nothing starts or ends between the question and the answer.
func (b *Broker) Idle(now time.Time, grace time.Duration, work WakeWork) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.idleLocked(now, grace, work)
}

func (b *Broker) idleLocked(now time.Time, grace time.Duration, work WakeWork) bool {
	if b.draining || b.conns > 0 || now.Sub(b.lastDone) < grace {
		return false
	}
	// Check Busy first: if a delivery just finished, Done includes that completion.
	if work != nil && (work.Busy() || now.Sub(work.Done()) < grace) {
		return false
	}
	for _, a := range b.asks {
		if a.Deadline.After(now) {
			return false
		}
	}
	for _, rec := range b.spawns {
		if now.Sub(rec.At) < spawnPendingTTL {
			return false
		}
	}
	for _, s := range b.sessions {
		if newest := tailLocked(s); newest != "" && len(s.subs) == 0 && work != nil && work.Owed(s.info, newest) {
			return false
		}
	}
	return true
}

// DrainIfIdle saves the state and stops admitting connections in one step under the
// broker lock, and only when Idle holds. Nothing is queued, accepted or changed
// between the save and the drain, so nothing in memory is left out of the spool.
// A failed save changes nothing and returns the error: the caller stays up and
// tries again. It reports whether this call drained the broker.
func (b *Broker) DrainIfIdle(now time.Time, grace time.Duration, work WakeWork) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.idleLocked(now, grace, work) {
		return false, nil
	}
	if err := b.commit(nil); err != nil {
		return false, err
	}
	b.draining = true
	return true, nil
}

package broker

import (
	"context"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Finding 1: a requeue whose spool write fails must not leave the mail only in
// memory; it stays not-queued, exactly as before the call, so a restart cannot
// lose what the caller was told is back in the mailbox.
func TestRequeueReportsPersistenceFailure(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	hello(t, b, "alice", "alice")
	hello(t, b, "bob", "bob")
	m, err := b.Send("alice", SendReq{To: "bob", Text: "hi"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	taken, err := b.Take("bob", m.ID)
	if err != nil || len(taken) != 1 {
		t.Fatalf("take: %v %d", err, len(taken))
	}
	unblock := failJournalAppends(t)
	if err := b.Requeue("bob", taken); code(err) != CodePersistence {
		t.Fatalf("failed requeue error = %v, want persistence_failed", err)
	}
	if in, _ := b.Inbox("bob"); len(in) != 0 {
		t.Fatalf("failed requeue left %d messages in the in-memory mailbox", len(in))
	}
	restored, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if in, _ := restored.Inbox("bob"); len(in) != 0 {
		t.Fatalf("failed requeue left %d messages on disk", len(in))
	}
	unblock()
	if err := b.Requeue("bob", taken); err != nil {
		t.Fatalf("requeue after recovery: %v", err)
	}
	if in, _ := b.Inbox("bob"); len(in) != 1 {
		t.Fatalf("requeue after recovery queued %d, want 1", len(in))
	}
}

// Finding 3: a connection that is already closed must never report a push as
// delivered; Send trusts Push and otherwise leaves the reply out of the mailbox.
func TestClosedConnPushReportsGone(t *testing.T) {
	c := &conn{out: make(chan []byte, 64), done: make(chan struct{})}
	c.Close()
	for i := 0; i < 64; i++ {
		if c.Push(&Message{Text: "reply"}) {
			t.Fatalf("push %d to a closed connection reported success", i)
		}
	}
	if len(c.out) != 0 {
		t.Fatalf("closed connection queued %d pushes", len(c.out))
	}
}

// Finding 5: a spawn reservation lives for spawnPendingTTL; a hello that arrives
// after it must register as a plain session, not as the reserved spawn.
func TestHelloIgnoresExpiredSpawnReservation(t *testing.T) {
	b := newBroker(t, nil)
	now := time.Now()
	b.now = func() time.Time { return now }
	hello(t, b, "parent", "parent")
	if _, _, err := b.Spawn("parent", "late-worker"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(spawnPendingTTL + time.Second)
	if err := b.Hello(SessionInfo{ID: "worker", Name: "late-worker"}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	got, err := b.Resolve("worker")
	if err != nil {
		t.Fatal(err)
	}
	if got.Parent != "" || got.Depth != 0 {
		t.Fatalf("expired reservation linked the session: parent=%q depth=%d", got.Parent, got.Depth)
	}
}

// Finding 6: a reply that arrives after the ask deadline falls back to the
// mailbox, even when the reaper timer has not removed the ask yet.
func TestReplyToExpiredAskGoesToMailbox(t *testing.T) {
	b := newBroker(t, nil)
	now := time.Now()
	b.now = func() time.Time { return now }
	asker := hello(t, b, "parent", "parent")
	hello(t, b, "worker", "worker")
	q, err := b.Send("parent", SendReq{To: "worker", Text: "question", ExpectsReply: true}, asker)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(b.lim.AskTimeout + time.Second)
	if _, err := b.Send("worker", SendReq{ReplyTo: q.ID, Text: "late answer"}, nil); err != nil {
		t.Fatal(err)
	}
	if in, _ := b.Inbox("parent"); len(in) != 1 {
		t.Fatalf("expired ask reply queued %d, want 1 (mailbox fallback)", len(in))
	}
}

// Finding 8: once a session has been told about the mesh, that fact is durable:
// a daemon restart must not make the next hello report the session as new again.
func TestToldSurvivesRestart(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	hello(t, b, "agent", "agent")
	b.Tell("agent")
	restored, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Untold("agent") {
		t.Fatal("told flag was not saved with the hello checkpoint")
	}
}

// Finding 10: when the reply-routing ring evicts a question id, its wait
// watchers can never fire again and must go with it.
func TestWatchersEvictedWithRoutingRing(t *testing.T) {
	b := newBroker(t, nil)
	if err := b.Hello(SessionInfo{ID: "parent"}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	s := &sink{}
	for i := 0; i < 2*seenCap; i++ {
		id := fmt.Sprintf("q%d", i)
		b.remember(&Message{ID: id, From: "parent", To: "worker", Text: "q", ExpectsReply: true})
		if _, err := b.Wait("parent", id, s); err != nil {
			t.Fatal(err)
		}
	}
	if len(b.watchers) != seenCap {
		t.Fatalf("watchers = %d, want %d (the routing ring size)", len(b.watchers), seenCap)
	}
	if _, ok := b.watchers["q0"]; ok {
		t.Fatal("evicted question id still has watchers")
	}
}

// Finding 2: requeue only puts back retained mail that was routed to the
// caller. Forged ids, tampered copies of a real id, duplicates and mail past
// the mailbox cap are dropped, never queued.
func TestRequeueAcceptsOnlyRetainedMailForCaller(t *testing.T) {
	b := newBroker(t, func(l *Limits) { l.MailboxCap = 2 })
	hello(t, b, "alice", "alice")
	hello(t, b, "bob", "bob")
	m, err := b.Send("alice", SendReq{To: "bob", Text: "original"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	taken, err := b.Take("bob", m.ID)
	if err != nil || len(taken) != 1 {
		t.Fatalf("take: %v %d", err, len(taken))
	}
	// The same taken message twice in one call queues once.
	if err := b.Requeue("bob", []*Message{taken[0], taken[0]}); err != nil {
		t.Fatal(err)
	}
	if in, _ := b.Inbox("bob"); len(in) != 1 {
		t.Fatalf("duplicate requeue queued %d, want 1", len(in))
	}
	// Already queued: not queued again. Never sent: not queued at all.
	if err := b.Requeue("bob", taken); err != nil {
		t.Fatal(err)
	}
	if err := b.Requeue("bob", []*Message{nil, {ID: "forged0000000001", From: "alice", To: "bob", Text: "never sent"}}); err != nil {
		t.Fatal(err)
	}
	if in, _ := b.Inbox("bob"); len(in) != 1 {
		t.Fatalf("forged or duplicate requeue queued %d, want 1", len(in))
	}
	// A tampered copy of a real id comes back with the retained body.
	if _, err := b.Take("bob", m.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.Requeue("bob", []*Message{{ID: m.ID, From: "alice", To: "bob", Text: "tampered"}}); err != nil {
		t.Fatal(err)
	}
	in, _ := b.Inbox("bob")
	if len(in) != 1 || in[0].Text != "original" {
		t.Fatalf("requeued body = %v, want the retained original", in)
	}
	// Mailbox cap still applies to requeued mail.
	if _, err := b.Send("alice", SendReq{To: "bob", Text: "filler"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Take("bob", m.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.Requeue("bob", taken); err != nil {
		t.Fatal(err)
	}
	if in, _ := b.Inbox("bob"); len(in) != 2 {
		t.Fatalf("mailbox after capped requeue = %d, want 2", len(in))
	}
}

// Finding 4: a hello cwd is capped at 4096 bytes and the summed task scope
// paths at 4096 bytes, so one session's metadata cannot push a list response
// past the frame limit.
func TestHelloCapsCwdAndTaskScopeTotal(t *testing.T) {
	b := newBroker(t, nil)
	long := "/" + strings.Repeat("a", 4999)
	if err := b.Hello(SessionInfo{ID: "agent", Cwd: long}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	got, err := b.Resolve("agent")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Cwd) > 4096 {
		t.Fatalf("cwd kept %d bytes, want at most 4096", len(got.Cwd))
	}
	p := "/" + strings.Repeat("b", 2999) // 3000 bytes each: legal alone, 6000 summed
	if err := b.SetTask("agent", &TaskInfo{Summary: "work", Scope: []string{p, p}}); code(err) != CodeBadRequest {
		t.Fatalf("scope summing 6000 bytes: err = %v, want bad_request", err)
	}
	q := "/" + strings.Repeat("c", 1999) // 2000 bytes each: 4000 summed, accepted
	if err := b.SetTask("agent", &TaskInfo{Summary: "work", Scope: []string{q, q}}); err != nil {
		t.Fatalf("scope summing 4000 bytes: %v", err)
	}
}

// Finding 7: the Studio fingerprint covers the presence model and provider,
// which Studio displays; a model change under an unchanged state still pings.
func TestStudioWatchSeesAModelChange(t *testing.T) {
	_, sock, _ := served(t)
	_, pinged := watched(t, sock)
	a := dialRaw(t, sock)
	a.ask(t, rawHelloA)
	pinged(true, "hello")
	a.ask(t, "{\"id\":2,\"op\":\"observe\",\"presence\":{\"state\":\"busy\",\"model\":\"first\"}}")
	pinged(true, "the first report")
	a.ask(t, "{\"id\":3,\"op\":\"observe\",\"presence\":{\"state\":\"busy\",\"model\":\"second\"}}")
	pinged(true, "a model change")
	a.ask(t, "{\"id\":4,\"op\":\"observe\",\"presence\":{\"state\":\"busy\",\"model\":\"second\"}}")
	pinged(false, "an identical report")
}

// Finding 9: clearing report_to falls back to the spawning parent as the
// effective lead, so a clear that would close a lead cycle is refused like a
// set that would.
func TestReportsToClearCannotCloseLeadCycle(t *testing.T) {
	b := newBroker(t, nil)
	hello(t, b, "parent", "parent")
	hello(t, b, "third", "third")
	if _, _, err := b.Spawn("parent", "child"); err != nil {
		t.Fatal(err)
	}
	if err := b.Hello(SessionInfo{ID: "child", Name: "child"}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	if err := b.SetReportsTo("child", "third"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetReportsTo("parent", "child"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetReportsTo("child", ""); code(err) != CodeReportCycle {
		t.Fatalf("clear closing a lead cycle: err = %v, want report_cycle", err)
	}
	got, err := b.Resolve("child")
	if err != nil {
		t.Fatal(err)
	}
	if got.ReportsTo != "third" {
		t.Fatalf("refused clear changed reports_to to %q", got.ReportsTo)
	}
	// A clear that closes no cycle still works.
	if err := b.SetReportsTo("parent", ""); err != nil {
		t.Fatal(err)
	}
	if err := b.SetReportsTo("child", ""); err != nil {
		t.Fatalf("harmless clear: %v", err)
	}
}

// Wave 2A: a mailbox is bounded in bytes per session, and all mailboxes
// together, counting text plus inline attachment content (a ref counts none).
func TestSendMailboxBytesPerSession(t *testing.T) {
	b := newBroker(t, func(l *Limits) { l.MailboxBytes = 10 })
	hello(t, b, "alice", "alice")
	hello(t, b, "bob", "bob")
	if _, err := b.Send("alice", SendReq{To: "bob", Text: "123456"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send("alice", SendReq{To: "bob", Text: "123456"}, nil); code(err) != CodeMailboxFull {
		t.Fatalf("second 6-byte message into a 10-byte mailbox: err = %v, want mailbox_full", err)
	}
	// Inline attachment content counts; a ref carries no content and does not.
	b2 := newBroker(t, func(l *Limits) { l.MailboxBytes = 10 })
	hello(t, b2, "alice", "alice")
	hello(t, b2, "bob", "bob")
	if _, err := b2.Send("alice", SendReq{To: "bob", Text: "1234567890", Attachments: []Attachment{{Type: "ref", Name: "f", Path: "/tmp/f"}}}, nil); err != nil {
		t.Fatalf("10 bytes of text plus a ref: %v", err)
	}
	b3 := newBroker(t, func(l *Limits) { l.MailboxBytes = 10 })
	hello(t, b3, "alice", "alice")
	hello(t, b3, "bob", "bob")
	if _, err := b3.Send("alice", SendReq{To: "bob", Text: "ab", Attachments: []Attachment{{Type: "snippet", Name: "s", Content: "123456789"}}}, nil); code(err) != CodeMailboxFull {
		t.Fatalf("2 bytes of text plus 9 of attachment into a 10-byte mailbox: err = %v, want mailbox_full", err)
	}
}

func TestSendMailboxBytesTotal(t *testing.T) {
	b := newBroker(t, func(l *Limits) { l.MailboxBytes = 1 << 20; l.MailBytesTotal = 10 })
	hello(t, b, "alice", "alice")
	hello(t, b, "bob", "bob")
	hello(t, b, "carol", "carol")
	if _, err := b.Send("alice", SendReq{To: "bob", Text: "123456"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send("alice", SendReq{To: "carol", Text: "123456"}, nil); code(err) != CodeMailboxFull {
		t.Fatalf("second mailbox past the 10-byte total: err = %v, want mailbox_full", err)
	}
}

func TestSendMailboxBytesExceptWaitingAsker(t *testing.T) {
	b := newBroker(t, func(l *Limits) { l.MailboxBytes = 10 })
	asker := hello(t, b, "asker", "asker")
	hello(t, b, "worker", "worker")
	q, err := b.Send("asker", SendReq{To: "worker", Text: "q?", ExpectsReply: true}, asker)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"123456", "1234"} { // fill the asker's mailbox to the cap
		if _, err := b.Send("worker", SendReq{To: "asker", Text: text}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Send("worker", SendReq{ReplyTo: q.ID, Text: "answer!"}, nil); err != nil {
		t.Fatalf("reply to a waiting asker past the byte cap: %v", err)
	}
}

// Wave 3, task 2: a message pushed to framed sinks (socket connections) is
// marshalled once and shared as bytes; plain sinks still get Push.
type framedSinkFake struct {
	sink
	frames [][]byte
}

func (f *framedSinkFake) PushBytes(d []byte) bool { f.frames = append(f.frames, d); return true }

func TestSendMarshalsOnceForFramedSinks(t *testing.T) {
	b := newBroker(t, nil)
	hello(t, b, "a", "alice")
	f1, f2 := &framedSinkFake{}, &framedSinkFake{}
	for _, f := range []*framedSinkFake{f1, f2} {
		if err := b.Hello(SessionInfo{ID: "b", Name: "bob"}, f, true, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.Send("a", SendReq{To: "b", Text: "fanout"}, nil); err != nil {
		t.Fatal(err)
	}
	for i, f := range []*framedSinkFake{f1, f2} {
		if len(f.frames) != 1 {
			t.Fatalf("framed sink %d got %d frames, want 1", i, len(f.frames))
		}
		if f.len() != 0 {
			t.Fatalf("framed sink %d also got %d Push calls", i, f.len())
		}
	}
	if string(f1.frames[0]) != string(f2.frames[0]) || !strings.Contains(string(f1.frames[0]), "fanout") {
		t.Fatalf("frames differ or lack the message: %q vs %q", f1.frames[0], f2.frames[0])
	}
}

// Wave 3, task 4: the per-connection output queue is bounded in bytes as well
// as frames, so a reader that stops reading cannot pin unbounded memory. The
// bound is four times the per-session mailbox byte cap: a subscribing hello
// replays a full mailbox whose frames run larger than the counted bytes
// (envelope plus escaping), and a healthy connection must survive that.
func TestConnQueueBoundedByBytes(t *testing.T) {
	c := &conn{out: make(chan []byte, outQueue), done: make(chan struct{})}
	frame := make([]byte, 1<<20)
	for i := 0; i < 32; i++ {
		if !c.PushBytes(frame) {
			t.Fatalf("frame %d of 1 MiB refused under the 32 MiB queue bound", i)
		}
	}
	if c.PushBytes(frame) {
		t.Fatal("33rd 1 MiB frame accepted past the 32 MiB queue bound")
	}
	select {
	case <-c.done:
	default:
		t.Fatal("over-bound queue did not close the connection")
	}
}

// A writer whose reader stops reading is closed by the write deadline.
func TestConnWriteDeadlineClosesStalledWriter(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	c := &conn{nc: server, out: make(chan []byte, 4), done: make(chan struct{}), timeout: 50 * time.Millisecond}
	finished := make(chan struct{})
	go func() { c.writeLoop(context.Background()); close(finished) }()
	if !c.PushBytes([]byte("stuck frame\n")) {
		t.Fatal("frame refused")
	}
	select {
	case <-finished:
	case <-time.After(2 * time.Second):
		t.Fatal("stalled writer was not closed by the deadline")
	}
	select {
	case <-c.done:
	default:
		t.Fatal("stalled writer did not close the connection")
	}
}

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func eventually(t *testing.T, description string, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", description)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type pair struct {
	ep  endpoints
	dir string
	t   *testing.T
}

func startDaemon(t *testing.T, dir string) string {
	t.Helper()
	sock := filepath.Join(dir, "agm.sock")
	d, err := mesh.Start(sock, dir)
	check(t, err)
	t.Cleanup(func() { check(t, d.Close()) })
	return sock
}

func newPair(t *testing.T) *pair {
	t.Helper()
	// On macOS even a single t.TempDir can exceed sockaddr_un.sun_path.
	root, err := os.MkdirTemp("/tmp", "agmb-")
	check(t, err)
	t.Cleanup(func() { check(t, os.RemoveAll(root)) })
	ep := endpoints{Target: "test", LocalLabel: "left", RemoteLabel: "right",
		LocalSocket: startDaemon(t, filepath.Join(root, "a")), RemoteSocket: startDaemon(t, filepath.Join(root, "b"))}
	p := &pair{ep: ep, dir: filepath.Join(root, "state"), t: t}
	lock, err := lockDir(p.dir)
	check(t, err)
	t.Cleanup(func() { check(t, lock.Close()) })
	return p
}

func (p *pair) connect(sock string) *client {
	p.t.Helper()
	c, err := dial(sock)
	check(p.t, err)
	p.t.Cleanup(func() { closeResource(c) })
	return c
}

func (p *pair) agent(side side, name string) *client {
	p.t.Helper()
	socket := p.ep.LocalSocket
	if side == remote {
		socket = p.ep.RemoteSocket
	}
	c := p.connect(socket)
	got, err := c.hello(helloParams{Session: name, Harness: "test", Name: name, State: "idle", Live: true})
	check(p.t, err)
	if got != name {
		p.t.Fatalf("got name %q, want %q", got, name)
	}
	return c
}

func (p *pair) start() func() {
	p.t.Helper()
	s, err := openStore(p.dir, p.ep)
	check(p.t, err)
	ctx, cancel := context.WithCancel(p.t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := runSession(ctx, s, p.ep.RemoteSocket, 10*time.Millisecond)
		done <- err
	}()
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		err := <-done
		if !errors.Is(err, context.Canceled) {
			p.t.Errorf("session: %v", err)
		}
		check(p.t, s.journal.Close())
	}
	p.t.Cleanup(stop)
	return stop
}

func status(t *testing.T, c *client, name string) agent {
	t.Helper()
	list, err := c.list()
	check(t, err)
	for _, a := range list {
		if a.Name == name {
			return a
		}
	}
	return agent{}
}

func proxy(t *testing.T, c *client, name string) {
	t.Helper()
	eventually(t, name, func() bool { return status(t, c, name).Harness == "bridge" })
}

func drained(t *testing.T, c *client, name string) {
	t.Helper()
	eventually(t, "empty "+name, func() bool {
		a := status(t, c, name)
		return a.Pending != nil && *a.Pending == 0
	})
}

func send(t *testing.T, c *client, p sendParams) string {
	t.Helper()
	id, err := c.send(p)
	check(t, err)
	return id
}

func receive(t *testing.T, c *client) message {
	t.Helper()
	var got message
	eventually(t, "one message", func() bool {
		mail, err := c.inbox()
		check(t, err)
		if len(mail) == 0 {
			return false
		}
		if len(mail) != 1 {
			t.Fatalf("got %d messages, want one", len(mail))
		}
		got = mail[0]
		check(t, c.ack(got.ID))
		return true
	})
	return got
}

func TestSameLabelSeparateBridges(t *testing.T) {
	p := newPair(t)
	root := filepath.Dir(p.dir)
	q := &pair{ep: p.ep, t: t, dir: filepath.Join(root, "state2")}
	q.ep.RemoteSocket = startDaemon(t, filepath.Join(root, "c"))
	lock, err := lockDir(q.dir)
	check(t, err)
	t.Cleanup(func() { check(t, lock.Close()) })
	a := p.agent(local, "alice")
	first, second := p.agent(remote, "bob"), q.agent(remote, "bob")
	left, right := p.session(), q.session()
	one, two := left.peers[remote].active["bob"], right.peers[remote].active["bob"]
	if one.Session == two.Session || one.Name == two.Name {
		t.Fatalf("shared proxy: sessions %q / %q, names %q / %q", one.Session, two.Session, one.Name, two.Name)
	}
	send(t, a, sendParams{To: one.Name, Body: "first"})
	send(t, a, sendParams{To: two.Name, Body: "second"})
	check(t, right.cycle(t.Context()))
	check(t, left.cycle(t.Context()))
	if m := receive(t, first); m.Body != "first" {
		t.Fatal(m)
	}
	if m := receive(t, second); m.Body != "second" {
		t.Fatal(m)
	}
}

func TestPruneRetiredAndMirrorReusedName(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "right-old"), p.agent(remote, "bob")
	s, err := openStore(p.dir, p.ep)
	check(t, err)
	for _, name := range []string{"old", "missing", "unassigned", "renamed", "taken"} {
		r := s.newRow(remote, name)
		r.State, r.Retired = "idle", true
		if name != "unassigned" {
			r.Name = r.Wish
		}
		if name == "taken" {
			c := p.connect(p.ep.LocalSocket)
			_, err := c.hello(helloParams{Session: "different-bridge", Name: r.Name, Harness: "bridge"})
			check(t, err)
		}
		if name == "renamed" {
			c := p.connect(p.ep.LocalSocket)
			_, err := c.hello(helloParams{Session: r.Session, Name: "different", Harness: "bridge"})
			check(t, err)
		}
		s.Rows = append(s.Rows, r)
	}
	check(t, s.save())
	check(t, s.journal.Close())
	bridge := p.session()
	saved, err := readState(p.dir, p.ep)
	check(t, err)
	var retained int
	for _, r := range saved.Rows {
		if r.Retired {
			retained++
			if r.Real != "renamed" || r.Name != "different" {
				t.Errorf("stale row retained: %+v", r)
			}
		}
	}
	if retained != 1 {
		t.Errorf("retained %d retired rows, want only the still-bound session", retained)
	}
	if status(t, b, "left-right-old").Harness != "bridge" {
		t.Fatal("real agent with former proxy name not mirrored")
	}
	send(t, a, sendParams{To: "right-bob", Body: "from real agent"})
	check(t, bridge.cycle(t.Context()))
	if m := receive(t, b); m.From != "left-right-old" {
		t.Fatal(m)
	}
}

func TestRetiredRechecksSessionAfterAnotherBridgeTakesName(t *testing.T) {
	p := newPair(t)
	a := p.agent(local, "alice")
	b := p.session()
	r := b.newRow(remote, "old")
	r.State, r.Retired, r.Name = "idle", true, r.Wish
	b.Rows = append(b.Rows, r)
	owner := p.connect(p.ep.LocalSocket)
	_, err := owner.hello(helloParams{Session: r.Session, Name: r.Wish, Harness: "bridge"})
	check(t, err)
	check(t, owner.bye())
	check(t, b.cycle(t.Context()))
	if r.verifyAt.IsZero() || r.conn != nil {
		t.Fatal("retired session must be verified and released")
	}
	check(t, owner.call("rename", map[string]string{"name": "new-owner-name"}, &struct{}{}))
	other := p.connect(p.ep.LocalSocket)
	_, err = other.hello(helloParams{Session: "other", Name: r.Wish, Harness: "bridge"})
	check(t, err)
	r.verifyAt = time.Now().Add(-time.Second)
	check(t, b.cycle(t.Context()))
	if r.Name != "new-owner-name" || status(t, a, r.Name).State != "offline" {
		t.Fatal("verification lost or revived the retired proxy")
	}

	gone := b.newRow(remote, "expired")
	gone.State, gone.Retired, gone.Name = "idle", true, r.Wish
	gone.verifyAt = time.Now().Add(time.Hour)
	b.Rows = append(b.Rows, gone)
	check(t, b.save())
	send(t, a, sendParams{To: r.Wish, Body: "other bridge's mail"})
	check(t, b.cycle(t.Context()))
	if !gone.gone {
		t.Fatal("drain did not record failed bind")
	}
	check(t, b.cycle(t.Context()))
	saved, err := readState(p.dir, p.ep)
	check(t, err)
	for _, row := range saved.Rows {
		if row.Session == gone.Session {
			t.Fatal("did not prune vanished session on next reconcile")
		}
	}
	if m := receive(t, other); m.Body != "other bridge's mail" {
		t.Fatal(m)
	}
}

func TestSymmetryAndLoopGuard(t *testing.T) {
	p := newPair(t)
	alice, bob := p.agent(local, "alice"), p.agent(remote, "bob")
	p.agent(local, "right-bob") // Force an assigned name different from the wish.
	other := p.connect(p.ep.LocalSocket)
	_, err := other.hello(helloParams{Session: "another", Name: "third", Harness: "bridge"})
	check(t, err)
	p.start()
	proxy(t, alice, "right-bob-2")
	proxy(t, bob, "left-alice")
	send(t, alice, sendParams{To: "right-bob-2", Body: "a\nb"})
	send(t, bob, sendParams{To: "left-alice", Body: "c"})
	if m := receive(t, bob); m.From != "left-alice" || m.Body != "a\nb" {
		t.Fatalf("on right: %+v", m)
	}
	if m := receive(t, alice); m.From != "right-bob-2" || m.Body != "c" {
		t.Fatalf("on left: %+v", m)
	}
	send(t, other, sendParams{To: "right-bob-2", Body: "do not chain"})
	drained(t, alice, "right-bob-2")
	drained(t, alice, "third")
	drained(t, bob, "bob")
	list, err := bob.list()
	check(t, err)
	for _, a := range list {
		if a.Name != "bob" && a.Name != "left-alice" && a.Name != "left-right-bob" {
			t.Fatalf("unexpected mirror: %+v", a)
		}
	}
}

func TestReplyAfterRenameAndOwnFollowup(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	stop := p.start()
	proxy(t, a, "right-bob")
	id := send(t, a, sendParams{To: "right-bob", Body: "why?", Ask: true})
	q := receive(t, b)
	if !q.Ask || q.From != "left-alice" || q.Body != "why?" {
		t.Fatalf("question: %+v", q)
	}
	send(t, a, sendParams{To: "right-bob", ReplyTo: id, Body: "more"})
	if m := receive(t, b); m.ReplyTo != q.ID || m.Body != "more" {
		t.Fatalf("follow-up: %+v", m)
	}
	check(t, a.call("rename", map[string]string{"name": "ann"}, &struct{}{}))
	proxy(t, b, "left-ann")
	follow := send(t, a, sendParams{To: "right-bob", ReplyTo: id, Body: "after rename"})
	if m := receive(t, b); m.ReplyTo != q.ID || m.Body != "after rename" || m.From != "left-alice" {
		t.Fatalf("follow-up after rename: %+v", m)
	}
	drained(t, a, "right-bob")
	stop()
	p.start()
	send(t, a, sendParams{To: "right-bob", ReplyTo: follow, Body: "after restart"})
	if m := receive(t, b); m.From != "left-alice" || m.Body != "after restart" {
		t.Fatal(m)
	}
	send(t, b, sendParams{ReplyTo: q.ID, Body: "because"})
	if m := receive(t, a); m.From != "right-bob" || m.ReplyTo != id || m.Ask || m.Body != "because" {
		t.Fatalf("reply to renamed sender: %+v", m)
	}
	send(t, b, sendParams{To: "left-alice", Body: "stale name"})
	if m := receive(t, b); m.From != "left-alice" || !strings.Contains(m.Body, "no longer mirrored") {
		t.Fatalf("stale direct mail: %+v", m)
	}
}

func TestRestartQueuedBothWaysAndDeduplicate(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	stop := p.start()
	proxy(t, a, "right-bob")
	id := send(t, a, sendParams{To: "right-bob", Body: "question", Ask: true})
	q := receive(t, b)
	drained(t, a, "right-bob")
	stop()

	send(t, b, sendParams{ReplyTo: q.ID, Body: "queued reply"})
	already := send(t, a, sendParams{To: "right-bob", Body: "sent before crash"})
	// Simulate losing the ack after the map was synced.
	s, err := openStore(p.dir, p.ep)
	check(t, err)
	check(t, s.append(mapRecord(s, already, "opaque")))
	check(t, s.journal.Close())
	send(t, a, sendParams{To: "right-bob", Body: "queued direct"})
	p.start()
	if m := receive(t, b); m.Body != "queued direct" || m.From != "left-alice" {
		t.Fatalf("direct: %+v", m)
	}
	if m := receive(t, a); m.Body != "queued reply" || m.ReplyTo != id {
		t.Fatalf("reply: %+v", m)
	}
	drained(t, a, "right-bob")
	drained(t, b, "bob")
}

func TestOfflineAndUnknown(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	check(t, b.bye())
	p.start()
	eventually(t, "offline proxy", func() bool { return status(t, a, "right-bob").State == "offline" })
	send(t, a, sendParams{To: "right-bob", Body: "later"})
	eventually(t, "offline queue", func() bool {
		s := status(t, b, "bob")
		return s.State == "offline" && *s.Pending == 1
	})
	_, err := b.hello(helloParams{Session: "bob", Harness: "test", State: "waiting", Cwd: "/other/dir", TTL: 1})
	check(t, err)
	if m := receive(t, b); m.Body != "later" {
		t.Fatal(m)
	}
	eventually(t, "waiting with cwd", func() bool {
		s := status(t, a, "right-bob")
		return s.State == "waiting" && s.Cwd == "/other/dir"
	})
	eventually(t, "unknown without heartbeat", func() bool { return status(t, a, "right-bob").State == "unknown" })
}

func TestUnmappedReplyBouncesOnce(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	p.start()
	proxy(t, a, "right-bob")
	own := send(t, a, sendParams{To: "alice", Body: "local only"})
	receive(t, a)
	id := send(t, a, sendParams{To: "right-bob", ReplyTo: own, Body: "private question", Ask: true})
	bounce := receive(t, a)
	if bounce.From != "right-bob" || bounce.ReplyTo != id || bounce.Ask ||
		!strings.Contains(bounce.Body, "not mapped") || strings.Contains(bounce.Body, "private question") {
		t.Fatalf("bounce: %+v", bounce)
	}
	send(t, a, sendParams{ReplyTo: bounce.ID, Body: "do not bounce this"})
	drained(t, a, "right-bob")
	drained(t, a, "alice")
	drained(t, b, "bob")
}

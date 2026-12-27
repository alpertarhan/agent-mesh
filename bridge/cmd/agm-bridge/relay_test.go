package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

// Step a session by hand so the tests can inspect leases between polls.
func (p *pair) session() *session {
	p.t.Helper()
	s, err := openStore(p.dir, p.ep)
	check(p.t, err)
	b := &session{store: s, peers: map[side]*peer{}}
	for side, sock := range map[side]string{local: p.ep.LocalSocket, remote: p.ep.RemoteSocket} {
		b.peers[side] = &peer{socket: sock, control: p.connect(sock), sender: p.connect(sock)}
	}
	p.t.Cleanup(func() {
		for _, r := range s.Rows {
			r.close()
		}
		closeResource(s.journal)
	})
	check(p.t, b.cycle(p.t.Context()))
	return b
}

func responses(t *testing.T, results ...string) *client {
	conn, server := net.Pipe()
	t.Cleanup(func() { closeResource(conn); closeResource(server) })
	go func() {
		defer closeResource(server)
		in := bufio.NewReader(server)
		for _, result := range results {
			var req struct{ ID int }
			// Consume the newline too: net.Pipe writes have no buffering.
			line, err := in.ReadBytes('\n')
			if err != nil || json.Unmarshal(line, &req) != nil {
				return
			}
			if _, err := fmt.Fprintf(server, "{\"jsonrpc\":\"2.0\",\"id\":%d,%s}\n", req.ID, result); err != nil {
				return
			}
		}
	}()
	return &client{Conn: conn, in: bufio.NewReader(conn)}
}

func TestMailboxFullReleasesWholeBatchAndOtherRowsContinue(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	bridge := p.session()
	first := send(t, a, sendParams{To: "right-bob", Body: "first"})
	second := send(t, a, sendParams{To: "right-bob", Body: "second"})
	send(t, b, sendParams{To: "left-alice", Body: "other direction"})
	dest := bridge.peers[remote]
	real := dest.sender
	// Only the congested sender is simulated. The daemons own the leases.
	dest.sender = responses(t,
		fmt.Sprintf(`"result":{"session":%q,"name":"left-alice"}`, bridge.peers[local].active["alice"].Session),
		`"error":{"code":4,"message":"mailbox_full"}`,
	)
	check(t, bridge.cycle(t.Context()))
	dest.sender = real
	if m := receive(t, a); m.Body != "other direction" {
		t.Fatal(m)
	}
	r := dest.active["bob"]
	if r.head != first || r.retry.IsZero() {
		t.Fatal("missing head or backoff")
	}
	reader := p.connect(p.ep.LocalSocket)
	_, err := reader.bind(r.Session)
	check(t, err)
	eventually(t, "release of both leases", func() bool {
		mail, err := reader.inbox()
		check(t, err)
		if len(mail) == 0 {
			return false
		}
		if len(mail) != 2 || mail[0].ID != first || mail[1].ID != second {
			t.Fatalf("leased out of order: %+v", mail)
		}
		return true
	})
	check(t, reader.Close())
	r.retry = time.Time{}
	eventually(t, "retry", func() bool {
		check(t, bridge.cycle(t.Context()))
		return *status(t, b, "bob").Pending == 2
	})
	mail, err := b.inbox()
	check(t, err)
	if len(mail) != 2 || mail[0].Body != "first" || mail[1].Body != "second" {
		t.Fatalf("retry: %+v", mail)
	}
	drained(t, a, "right-bob")
}

func TestLegacyTranslationBouncesAndContinues(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	s := p.session()
	proxy := s.peers[local].active["alice"]
	id := send(t, proxy.conn, sendParams{To: "bob", Body: "legacy"})
	receive(t, b)
	check(t, s.append(mapRecord(s.store, "0123456789abcdef", id)))
	bad := send(t, b, sendParams{ReplyTo: id, Body: "no return address"})
	send(t, b, sendParams{To: "left-alice", Body: "new mail"})
	check(t, s.cycle(t.Context()))
	if m := receive(t, b); m.ReplyTo != bad || m.From != "left-alice" {
		t.Fatal(m)
	}
	if m := receive(t, a); m.Body != "new mail" {
		t.Fatal(m)
	}
	drained(t, b, "left-alice")
}

func TestUnusableSenderSessionBouncesAndContinues(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	s := p.session()
	id := send(t, a, sendParams{To: "alice", Body: "old mail"})
	receive(t, a)
	link := mapRecord(s.store, id, "1234567890abcdef1234567890abcdef")
	link.SenderSession = s.newRow(local, "expired").Session
	check(t, s.append(link))
	bad := send(t, a, sendParams{To: "right-bob", ReplyTo: id, Body: "follow-up"})
	send(t, a, sendParams{To: "right-bob", Body: "new mail"})
	check(t, s.cycle(t.Context()))
	if m := receive(t, a); m.ReplyTo != bad || m.From != "right-bob" {
		t.Fatal(m)
	}
	if m := receive(t, b); m.Body != "new mail" {
		t.Fatal(m)
	}
	drained(t, a, "right-bob")
}

func TestRejectedMappedIDIsTerminal(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	s := p.session()
	id := send(t, a, sendParams{To: "right-bob", Body: "initial"})
	check(t, s.cycle(t.Context()))
	receive(t, b)
	bad := send(t, a, sendParams{To: "right-bob", ReplyTo: id, Body: "follow-up"})
	s.peers[remote].sender = responses(t,
		fmt.Sprintf(`"result":{"session":%q,"name":"left-alice"}`, s.newRow(local, "alice").Session),
		`"error":{"code":-32602,"message":"invalid params"}`,
	)
	check(t, s.cycle(t.Context()))
	if m := receive(t, a); m.ReplyTo != bad || m.From != "right-bob" {
		t.Fatal(m)
	}
	drained(t, a, "right-bob")
}

func TestRetiredTargetOwnFollowup(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	s := p.session()
	id := send(t, a, sendParams{To: "right-bob", Body: "initial"})
	check(t, s.cycle(t.Context()))
	receive(t, b)
	check(t, b.call("rename", map[string]string{"name": "bill"}, &struct{}{}))
	check(t, s.cycle(t.Context()))
	replacement := p.connect(p.ep.RemoteSocket)
	_, err := replacement.hello(helloParams{Session: "unrelated", Name: "bob", Harness: "test"})
	check(t, err)
	// Rename/reuse between the list and the send must not leak the follow-up.
	followup := send(t, a, sendParams{To: "right-bob", ReplyTo: id, Body: "confidential"})
	for _, r := range s.Rows {
		if r.Real == "bob" && r.Origin == remote {
			check(t, s.drain(t.Context(), r))
		}
	}
	if *status(t, replacement, "bob").Pending != 0 {
		t.Fatal("follow-up delivered to replacement")
	}
	if m := receive(t, a); m.ReplyTo != followup {
		t.Fatal(m)
	}
}

func TestVanishedDeferredHeadRecovers(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	s := p.session()
	r := s.peers[remote].active["bob"]
	r.head, r.headSince = "gone", time.Now()
	send(t, a, sendParams{To: "right-bob", Body: "next"})
	check(t, s.cycle(t.Context()))
	if *status(t, b, "bob").Pending != 0 {
		t.Fatal("skipped a recently leased head")
	}
	r.headSince = time.Now().Add(-6 * time.Second)
	eventually(t, "delivery after vanished head", func() bool {
		check(t, s.cycle(t.Context()))
		return *status(t, b, "bob").Pending == 1
	})
	if m := receive(t, b); m.Body != "next" || r.head != "" || !r.headSince.IsZero() {
		t.Fatal("head did not recover")
	}
}

func TestMissingSenderGraceAndTerminalBounce(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	bridge := p.session()
	id := send(t, a, sendParams{To: "right-bob", Body: "before rename"})
	check(t, a.call("rename", map[string]string{"name": "ann"}, &struct{}{}))
	check(t, bridge.cycle(t.Context()))
	r := bridge.peers[remote].active["bob"]
	if r.head != id || r.missingSince.IsZero() || *status(t, a, "right-bob").Pending != 1 {
		t.Fatal("missing sender must defer")
	}
	r.missingSince = time.Now().Add(-senderGrace)
	eventually(t, "terminal bounce", func() bool {
		check(t, bridge.cycle(t.Context()))
		return *status(t, a, "ann").Pending == 1
	})
	if m := receive(t, a); m.ReplyTo != id || m.From != "right-bob" {
		t.Fatal(m)
	}
	drained(t, a, "right-bob")
	drained(t, b, "bob")
}

func TestProtocolMismatchAndIncompleteSnapshot(t *testing.T) {
	c := responses(t, `"error":{"code":5,"message":"protocol","data":{"protocol":4}}`)
	err := c.probe()
	rpc, ok := errors.AsType[*rpcError](err)
	if !ok || rpc.Code != 5 || rpc.Data.Protocol != 4 {
		t.Fatalf("probe: %v", err)
	}

	p := newPair(t)
	p.agent(local, "alice")
	p.agent(remote, "bob")
	b := p.session()
	for _, result := range []string{`"result":{}`, `"result":{"agents":null}`, `"result":{"agents":[{"name":"bob"}]}`} {
		b.peers[remote].control = responses(t, result)
		if err := b.cycle(t.Context()); err == nil {
			t.Fatalf("accepted %s", result)
		}
		for _, r := range b.Rows {
			if r.Retired {
				t.Fatalf("retired %s on incomplete list", r.Real)
			}
		}
	}
}

func TestJournalFailureLeavesSourceUnacked(t *testing.T) {
	p := newPair(t)
	a, b := p.agent(local, "alice"), p.agent(remote, "bob")
	s := p.session()
	check(t, s.journal.Close())
	id := send(t, a, sendParams{To: "right-bob", Body: "not durable"})
	if err := s.cycle(t.Context()); err == nil {
		t.Fatal("continued with failed journal")
	}
	if _, ok := s.index[key{side: local, id: id}]; ok {
		t.Fatal("unsynced send marked as delivered")
	}
	if m := receive(t, b); m.Body != "not durable" {
		t.Fatal(m)
	}
	r := s.peers[remote].active["bob"]
	r.close()
	reader := p.connect(p.ep.LocalSocket)
	_, err := reader.bind(r.Session)
	check(t, err)
	if m := receive(t, reader); m.ID != id {
		t.Fatalf("wrong redelivery: %+v", m)
	}
}

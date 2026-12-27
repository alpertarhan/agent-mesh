package main

import (
	"context"
	"errors"
	"regexp"
	"time"
)

const (
	batchLimit  = 16
	senderGrace = 3 * time.Second
	headGrace   = 5 * time.Second
)

var errMissingSender = errors.New("sender not in snapshot")
var replyID = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (r *row) clearHead() {
	r.head = ""
	r.headSince = time.Time{}
	r.missingSince = time.Time{}
}

func (b *session) drain(ctx context.Context, r *row) error {
	if r.Retired {
		// A persistent bind would keep this stale agent alive forever.
		defer r.close()
		if err := b.bindProxy(r); err != nil {
			if isRPC(err, unknownAgent) {
				r.gone = true
				return nil
			}
			return err
		}
	}
	mail, err := r.conn.inbox()
	if err != nil {
		return err
	}
	for i, m := range mail {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The daemon may still be releasing the previous connection's leases.
		if r.head != "" && r.head != m.ID {
			if time.Since(r.headSince) < headGrace {
				return b.bindProxy(r)
			}
			r.clearHead()
		}
		if i == batchLimit {
			r.head, r.headSince = m.ID, time.Now()
			return b.bindProxy(r)
		}
		err := b.relay(r, m)
		if isRPC(err, mailboxFull) || errors.Is(err, errMissingSender) {
			if isRPC(err, mailboxFull) {
				r.retry = time.Now().Add(time.Second)
			}
			r.head, r.headSince = m.ID, time.Now()
			return b.bindProxy(r)
		}
		if err != nil {
			return err
		}
		if err := r.conn.ack(m.ID); err != nil {
			return err
		}
		r.clearHead()
	}
	return nil
}

func (b *session) relay(r *row, m message) error {
	from := r.Origin.other()
	src := b.peers[from]
	if _, seen := b.index[key{side: from, id: m.ID}]; seen {
		return nil
	}
	done := record{Kind: "done", Side: from, SourceID: m.ID}
	if src.proxies[m.From] {
		done.Outcome = "loop"
		return b.append(done)
	}
	p := sendParams{To: r.Real, Body: m.Body, Ask: m.Ask}
	var senderSession string
	if m.ReplyTo != "" {
		link := b.index[key{side: from, id: m.ReplyTo}]
		if link.BounceID == m.ReplyTo {
			done.Outcome = "bounce-reply"
			return b.append(done)
		}
		p.ReplyTo = link.translate(from)
		if p.ReplyTo == "" {
			return b.bounce(r, done, "reply address not mapped")
		}
		if !replyID.MatchString(p.ReplyTo) {
			return b.bounce(r, done, "unusable reply address")
		}
		if link.Origin == from {
			// Protocol v3 honors To only for the author of the translated ID.
			senderSession = link.SenderSession
		}
	}
	if r.Retired && (m.ReplyTo == "" || senderSession != "") {
		return b.bounce(r, done, "recipient no longer mirrored")
	}
	sender := src.active[m.From]
	if senderSession == "" && sender == nil {
		if r.missingSince.IsZero() {
			r.missingSince = time.Now()
		}
		if time.Since(r.missingSince) < senderGrace {
			return errMissingSender
		}
		return b.bounce(r, done, "sender not mirrored")
	}
	if senderSession == "" {
		senderSession = sender.Session
	}
	out := b.peers[r.Origin]
	name, err := out.sender.bind(senderSession)
	if isRPC(err, unknownAgent) {
		return b.bounce(r, done, "sender proxy no longer available")
	}
	if err != nil {
		return err
	}
	out.bound = senderSession
	if sender != nil && sender.Session == senderSession {
		if err := b.assigned(sender, name); err != nil {
			return err
		}
	}
	id, err := out.sender.send(p)
	if p.ReplyTo != "" && isRPC(err, -32602) {
		return b.bounce(r, done, "unusable reply address")
	}
	if isRPC(err, unknownAgent) {
		return b.bounce(r, done, "recipient no longer available")
	}
	if err != nil {
		return err
	}
	link := record{Kind: "map", Origin: from, SenderSession: senderSession, LocalID: m.ID, RemoteID: id}
	if from == remote {
		link.LocalID, link.RemoteID = id, m.ID
	}
	return b.append(link)
}

func (b *session) bounce(r *row, done record, reason string) error {
	id, err := r.conn.send(sendParams{ReplyTo: done.SourceID, Body: "agm-bridge: not delivered: " + reason})
	// A gone sender or a legacy ID has no usable return address.
	if err != nil && !isRPC(err, unknownAgent) && !isRPC(err, -32602) {
		return err
	}
	done.Outcome, done.BounceID = reason, id
	return b.append(done)
}

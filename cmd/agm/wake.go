package main

import (
	"errors"
	"log"
	"sync"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
	"github.com/alpertarhan/agent-mesh/internal/codex"
	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

// waker pushes mail to sessions without a subscriber when the harness has a way in:
// Codex through its app-server. Others wait for their next hook. It is also the daemon's wake bookkeeping for an idle exit.
type waker struct {
	b        *broker.Broker
	mu       sync.Mutex
	pending  int             // wakes scheduled, their goroutine not started yet
	inflight map[string]bool // sessions with a delivery in flight
	// settled: session → newest message at the time a wake last dealt with its queue,
	// handed over or refused. A newer message is still owed a wake.
	settled map[string]string
	last    time.Time // when a delivery last handed mail over
}

// wakesHere: only some harnesses have a way in.
func wakesHere(info broker.SessionInfo) bool {
	return wakesLocally(info.Harness)
}

// wakesLocally: the harnesses this host can start a turn in.
func wakesLocally(h string) bool {
	switch h {
	case "codex":
		return true
	}
	return false
}

// schedule launches a wake and counts it before its goroutine exists, so an idle
// exit cannot slip in between.
func (w *waker) schedule(info broker.SessionInfo) {
	if !wakesHere(info) {
		return
	}
	w.mu.Lock()
	w.pending++
	w.mu.Unlock()
	go w.wake(info)
}

func (w *waker) wake(info broker.SessionInfo) {
	w.mu.Lock()
	if w.pending > 0 { // scheduled; a direct call in a test has no count to undo
		w.pending--
	}
	if w.inflight[info.ID] || !wakesHere(info) {
		w.mu.Unlock()
		return
	}
	if w.inflight == nil { // tests build a waker by hand
		w.inflight = map[string]bool{}
	}
	if w.settled == nil {
		w.settled = map[string]string{}
	}
	w.inflight[info.ID] = true
	w.mu.Unlock()
	did := false // the delivery handed mail over: the idle grace starts again from it
	defer func() {
		w.mu.Lock()
		delete(w.inflight, info.ID)
		if did {
			w.last = time.Now()
		}
		w.mu.Unlock()
	}()
	tail := w.b.Tail(info.ID) // the marker Idle compares with, read before the attempt
	if tail == "" {
		return // taken meanwhile
	}
	did = w.codex(info)
	w.mu.Lock()
	w.settled[info.ID] = tail // dealt with as far as this host can; retries go on
	w.mu.Unlock()
}

// Busy reports whether a wake is scheduled or in flight. Called with the broker
// lock held: it takes only this waker's lock, never the broker's.
func (w *waker) Busy() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.pending > 0 || len(w.inflight) > 0
}

// Done reports when the last delivery handed mail over.
func (w *waker) Done() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last
}

// Owed reports whether the session's newest queued message still needs a wake: no
// wake has dealt with the queue since that message arrived. Called with the broker
// lock held; it never calls back into the broker.
func (w *waker) Owed(info broker.SessionInfo, newest string) bool {
	if !wakesHere(info) {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.settled[info.ID] != newest
}

// prune drops the markers of sessions that are gone, so the maps stay as small as
// the mesh. Not under this waker's lock: it calls the broker.
func (w *waker) prune() {
	w.mu.Lock()
	empty := len(w.settled) == 0
	w.mu.Unlock()
	if empty {
		return
	}
	live := map[string]bool{}
	for _, info := range w.b.List() {
		live[info.ID] = true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for id := range w.settled {
		if !live[id] {
			delete(w.settled, id)
		}
	}
}

func (w *waker) codex(info broker.SessionInfo) bool {
	msgs, err := w.b.Inbox(info.ID)
	if err != nil || len(msgs) == 0 {
		return false
	}
	_, count := formatMail(msgs, integrations.BatchMax, false)
	more := count < len(msgs)
	if count == 0 {
		return false
	}
	held, err := w.b.Hold(info.ID, messageIDs(msgs[:count])...)
	if err != nil {
		return false
	}
	msgs = held.Messages()
	if len(msgs) == 0 { // a hook took them in between
		held.Release()
		return false
	}
	text, n := formatMail(msgs, integrations.BatchMax, more)
	if n != len(msgs) {
		held.Release()
		return false
	}
	if err := codexDeliver(info.ID, text); err != nil {
		held.Release() // still queued and on disk: the next sweep tries again
		if !errors.Is(err, codex.ErrNotLoaded) {
			log.Printf("wake %s: %v", info.ID, err)
		}
		return false
	}
	// The host has the mail, so it leaves the queue only now. If that save fails, or
	// the daemon dies before it, the mail is delivered once more.
	if err := held.Commit(); err != nil {
		log.Printf("wake %s: delivered, but still queued (%v); it will be delivered again", info.ID, err)
	}
	// Excess mail waits for the next sweep, rather than an immediate context-filling loop.
	return true
}

// codexDeliver starts the turn on the Codex host; a variable so tests can fake it.
var codexDeliver = codex.Deliver

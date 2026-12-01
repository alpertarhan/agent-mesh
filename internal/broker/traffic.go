package broker

import (
	"bytes"
	"encoding/json"
	"time"
)

// StudioTrafficSupport is reported by op "protocol": studio_traffic 1 means the
// daemon answers op studio_traffic.
const StudioTrafficSupport = 1

// StudioWatchSupport is reported by op "protocol": studio_watch 1 means the daemon
// answers studio_watch and studio_show.
const StudioWatchSupport = 1

// TrafficMax bounds the studio_traffic result: the newest so many retained messages.
const TrafficMax = 200

// TrafficPreviewRunes bounds the text preview each traffic entry carries.
const TrafficPreviewRunes = 200

// previewBytes bounds the body a preview reads: traffic runs under the lock for every
// change, and a body may be megabytes.
// shortcut: a body that opens with 4 KiB of whitespace previews short; cache the
// preview on the message if that ever shows.
const previewBytes = 4096

// TrafficEntry is one routed message as listed by studio_traffic: who sent what to
// whom, when, and the start of the text. Never a name, an attachment or a path.
type TrafficEntry struct {
	ID           string     `json:"id"`
	From         string     `json:"from"`
	To           string     `json:"to"`
	At           time.Time  `json:"at"`
	ExpectsReply bool       `json:"expects_reply"`
	ReplyTo      string     `json:"reply_to"`
	Preview      string     `json:"preview"`
	SeenAt       *time.Time `json:"seen_at,omitempty"` // once the recipient marked the message seen
}

// Traffic lists the newest TrafficMax retained messages, oldest first. It is a view
// of the history and adds nothing to it: what history evicted is gone here too, and
// nothing is stored or scheduled for it. Read-only, needs no session.
func (b *Broker) Traffic() []TrafficEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.traffic()
}

// trafficEntryOf builds a message's traffic entry once: messages are
// immutable, so the preview never needs rebuilding. SeenAt is filled in at
// read time from the delivery evidence, which does change.
func trafficEntryOf(m *Message) TrafficEntry {
	return TrafficEntry{ID: m.ID, From: m.From, To: m.To, At: m.At,
		ExpectsReply: m.ExpectsReply, ReplyTo: m.ReplyTo, Preview: Preview(CutUTF8(m.Text, previewBytes), TrafficPreviewRunes)}
}

// rebuildTrafficLocked recomputes the cached entries after history was
// loaded or replayed wholesale. Caller holds b.mu.
func (b *Broker) rebuildTrafficLocked() {
	b.trafficCache = b.trafficCache[:0]
	for _, m := range b.history {
		b.trafficCache = append(b.trafficCache, trafficEntryOf(m))
	}
}

func (b *Broker) traffic() []TrafficEntry {
	n := min(TrafficMax, len(b.trafficCache))
	out := make([]TrafficEntry, 0, n)
	for _, e := range b.trafficCache[len(b.trafficCache)-n:] {
		e.SeenAt = b.evidence[e.ID].SeenAt
		out = append(out, e)
	}
	return out
}

// StudioShow returns one retained message in full. Read-only, needs no session.
func (b *Broker) StudioShow(id string) (*Message, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for i := len(b.history) - 1; i >= 0; i-- {
		if m := b.history[i]; m != nil && m.ID == id {
			return m, nil
		}
	}
	return nil, errf(CodeUnknownMsg, "message %q is not retained (the daemon keeps the last %d messages / %d MiB)", id, HistoryMax, HistoryBytes>>20)
}

// WatchStudio registers an unbound connection for StudioPing until UnwatchStudio.
func (b *Broker) WatchStudio(w studioWatcher) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.studioWatchers[w] = true
}

func (b *Broker) UnwatchStudio(w studioWatcher) {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.studioWatchers, w)
}

// StudioPing tells Studio watchers that what they can observe changed: sessions
// (ignoring LastSeen and the timestamps every hello refreshes) and traffic.
// With no watcher it costs nothing. The caller holds no lock.
func (b *Broker) StudioPing() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.studioWatchers) == 0 {
		return
	}
	sessions := b.list()
	for i := range sessions {
		sessions[i].LastSeen = time.Time{}
		if p := sessions[i].Presence; p != nil {
			sessions[i].Presence = &Presence{State: sessions[i].Activity, Provider: p.Provider, Model: p.Model, WaitingFor: p.WaitingFor, ActiveTools: p.ActiveTools}
		}
	}
	fp, err := json.Marshal(struct {
		Sessions []SessionInfo
		Traffic  []TrafficEntry
	}{sessions, b.traffic()})
	if err != nil || bytes.Equal(fp, b.studioFP) {
		return
	}
	b.studioFP = fp
	for w := range b.studioWatchers {
		if !w.write(Event{Event: "studio_changed"}) {
			delete(b.studioWatchers, w) // gone: its reader unsubscribes on close
		}
	}
}

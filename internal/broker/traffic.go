package broker

import "time"

// StudioTrafficSupport is reported by op "protocol": studio_traffic 1 means the
// daemon answers op studio_traffic.
const StudioTrafficSupport = 1

// TrafficMax bounds the studio_traffic result: the newest so many retained messages.
const TrafficMax = 200

// TrafficEntry is one routed message as listed by studio_traffic: who sent what to
// whom, and when. Never a body, a name, an attachment or a path.
type TrafficEntry struct {
	ID           string     `json:"id"`
	From         string     `json:"from"`
	To           string     `json:"to"`
	At           time.Time  `json:"at"`
	ExpectsReply bool       `json:"expects_reply"`
	ReplyTo      string     `json:"reply_to"`
	SeenAt       *time.Time `json:"seen_at,omitempty"` // once the recipient marked the message seen
}

// Traffic lists the newest TrafficMax retained messages, oldest first. It is a view
// of the history and adds nothing to it: what history evicted is gone here too, and
// nothing is stored or scheduled for it. Read-only, needs no session.
func (b *Broker) Traffic() []TrafficEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]TrafficEntry, 0, min(TrafficMax, len(b.history)))
	for i := max(len(b.history)-TrafficMax, 0); i < len(b.history); i++ {
		m := b.history[i]
		out = append(out, TrafficEntry{ID: m.ID, From: m.From, To: m.To, At: m.At,
			ExpectsReply: m.ExpectsReply, ReplyTo: m.ReplyTo, SeenAt: b.evidence[m.ID].SeenAt})
	}
	return out
}

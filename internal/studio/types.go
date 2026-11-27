package studio

import (
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// TrafficSupport is the negotiated broker capability for the Studio traffic op.
const TrafficSupport = broker.StudioTrafficSupport

// TrafficRow is broker.TrafficEntry, the exact content-free row sent by
// the broker studio_traffic op. It carries only identity, direction, time and
// reply metadata, never a body, name, attachment or path.
type TrafficRow = broker.TrafficEntry

// MessageView is the trimmed GET /api/message shape: no attachment paths or
// contents, no from_name.
type MessageView struct {
	ID           string    `json:"id"`
	From         string    `json:"from"`
	To           string    `json:"to"`
	Text         string    `json:"text"`
	ReplyTo      string    `json:"reply_to,omitempty"`
	ExpectsReply bool      `json:"expects_reply,omitempty"`
	At           time.Time `json:"at"`
	Attachments  int       `json:"attachments"`
}

// Snapshot is the HTTP API response shape for GET /api/snapshot.
type Snapshot struct {
	Sessions         []broker.SessionInfo `json:"sessions"`
	Traffic          []TrafficRow         `json:"traffic"`
	TrafficSupported bool                 `json:"traffic_supported"`
}

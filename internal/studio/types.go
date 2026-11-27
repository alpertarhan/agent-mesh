package studio

import (
	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// TrafficSupport is the negotiated broker capability for the Studio traffic op.
const TrafficSupport = broker.StudioTrafficSupport

// TrafficRow is broker.TrafficEntry, the exact content-free row sent by
// the broker studio_traffic op. It carries only identity, direction, time and
// reply metadata, never a body, name, attachment or path.
type TrafficRow = broker.TrafficEntry

// Snapshot is the HTTP API response shape for GET /api/snapshot.
type Snapshot struct {
	Sessions         []broker.SessionInfo `json:"sessions"`
	Traffic          []TrafficRow         `json:"traffic"`
	TrafficSupported bool                 `json:"traffic_supported"`
}

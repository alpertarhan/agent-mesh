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

// SessionView is the part of broker.SessionInfo the browser sees. It has no
// cwd, pid or pane. The last five fields are copied from a present presence.
type SessionView struct {
	ID          string           `json:"id"`
	Name        string           `json:"name,omitempty"`
	Harness     string           `json:"harness,omitempty"`
	Parent      string           `json:"parent,omitempty"`
	ReportsTo   string           `json:"reports_to,omitempty"`
	Depth       int              `json:"depth,omitempty"`
	Live        bool             `json:"live"`
	Connected   bool             `json:"connected,omitempty"`
	Queued      int              `json:"queued"`
	Activity    string           `json:"activity,omitempty"`
	Presence    *broker.Presence `json:"presence,omitempty"`
	Task        *broker.TaskInfo `json:"task,omitempty"`
	Role        *broker.RoleInfo `json:"role,omitempty"`
	Stale       bool             `json:"stale,omitempty"`
	StateSince  *time.Time       `json:"state_since,omitempty"`
	UpdatedAt   *time.Time       `json:"updated_at,omitempty"`
	ActiveTools []string         `json:"active_tools,omitempty"`
	WaitingFor  string           `json:"waiting_for,omitempty"`
	// How its harness takes in mail, when known: push, prompt or inbox (broker.MailMode).
	// Documented harness behaviour, not a receipt.
	Mail string `json:"mail,omitempty"`
}

const maxActiveTools = 8

// ViewSessions maps broker sessions to the browser view.
func ViewSessions(in []broker.SessionInfo) []SessionView {
	out := make([]SessionView, 0, len(in))
	for _, s := range in {
		v := SessionView{ID: s.ID, Name: s.Name, Harness: s.Harness, Parent: s.Parent, ReportsTo: s.ReportsTo, Depth: s.Depth,
			Live: s.Live, Connected: s.Connected, Queued: s.Queued, Activity: s.Activity,
			Presence: s.Presence, Task: s.Task, Role: s.Role, Mail: broker.MailMode(s.Harness, s.Pane != "")}
		if s.Task != nil {
			// The scope holds paths, and no path leaves for the browser.
			task := *s.Task
			task.Scope = nil
			v.Task = &task
		}
		if p := s.Presence; p != nil {
			v.Stale = p.Stale
			if !p.StateSince.IsZero() {
				v.StateSince = &p.StateSince
			}
			if !p.UpdatedAt.IsZero() {
				v.UpdatedAt = &p.UpdatedAt
			}
			v.ActiveTools = p.ActiveTools[:min(len(p.ActiveTools), maxActiveTools)]
			v.WaitingFor = p.WaitingFor
		}
		out = append(out, v)
	}
	return out
}

// Snapshot is the HTTP API response shape for GET /api/snapshot.
type Snapshot struct {
	Sessions         []SessionView `json:"sessions"`
	Traffic          []TrafficRow  `json:"traffic"`
	TrafficSupported bool          `json:"traffic_supported"`
}

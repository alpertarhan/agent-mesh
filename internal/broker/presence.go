package broker

import (
	"math"
	"slices"
	"strings"
	"time"
)

// CoordinationSupport is negotiated separately so protocol-2 clients keep working.
const CoordinationSupport = 1
const TaskLifecycleSupport = 1
const RoleSupport = 1
const ReportToSupport = 1
const PresenceTTL = 30 * time.Second

// HookPresenceTTL bounds a hook-reported state: hooks fire only on events, so a long
// tool call or an idle prompt sends nothing for minutes. A dead harness ends it sooner.
const HookPresenceTTL = 2 * time.Hour

// WaitingForMax is the longest waiting_for, in characters.
const WaitingForMax = 80

// Presence is a bounded, ephemeral observation, not a transcript. The broker sets
// timestamps/staleness; heartbeats do not imply work progress.
type Presence struct {
	State       string          `json:"state"`
	Provider    string          `json:"provider,omitempty"`
	Model       string          `json:"model,omitempty"`
	ActiveTools []string        `json:"active_tools,omitempty"`
	WaitingFor  string          `json:"waiting_for,omitempty"` // state waiting only: prompt, permission, input
	Context     *ContextUsage   `json:"context"`
	Metrics     *RequestMetrics `json:"metrics"`
	UpdatedAt   time.Time       `json:"updated_at"`
	StateSince  time.Time       `json:"state_since"`
	ProgressAt  time.Time       `json:"progress_at"`
	Stale       bool            `json:"stale"`
}

type ContextUsage struct {
	Tokens int64 `json:"tokens"`
	Window int64 `json:"window"`
}

// RequestMetrics describes the last completed model request, not an entire turn.
// Nil timing values mean unknown. Tool/user waits are not generation time.
type RequestMetrics struct {
	Provider     string    `json:"provider,omitempty"`
	Model        string    `json:"model,omitempty"`
	ModelSource  string    `json:"model_source"` // response | request | unknown
	OutputTokens int64     `json:"output_tokens"`
	DurationMS   float64   `json:"duration_ms"`
	TTFTMS       *float64  `json:"ttft_ms"`
	TPS          *float64  `json:"tps"`         // output only: output tokens / post-first-token seconds
	TTFTSource   string    `json:"ttft_source"` // native | observed | unknown
	ObservedAt   time.Time `json:"observed_at"`
}

// TaskInfo is explicitly published by its owner; scopes are declarations, not locks.
type TaskInfo struct {
	Summary    string    `json:"summary"`
	Scope      []string  `json:"scope,omitempty"`
	WaitingFor string    `json:"waiting_for,omitempty"`
	State      string    `json:"state,omitempty"`
	RequestID  string    `json:"request_id,omitempty"`
	UpdatedAt  time.Time `json:"updated_at"`
}

func ValidTaskState(s string) bool {
	switch s {
	case "accepted", "working", "blocked", "done":
		return true
	}
	return false
}

func ValidActivity(s string) bool {
	switch s {
	case "idle", "busy", "waiting", "error", "unknown":
		return true
	}
	return false
}

func copyPresence(p *Presence) *Presence {
	if p == nil {
		return nil
	}
	out := *p
	out.ActiveTools = slices.Clone(p.ActiveTools)
	if p.Context != nil {
		c := *p.Context
		out.Context = &c
	}
	if p.Metrics != nil {
		m := *p.Metrics
		if m.TTFTMS != nil {
			x := *m.TTFTMS
			m.TTFTMS = &x
		}
		if m.TPS != nil {
			x := *m.TPS
			m.TPS = &x
		}
		out.Metrics = &m
	}
	return &out
}

func copyRole(r *RoleInfo) *RoleInfo {
	if r == nil {
		return nil
	}
	out := *r
	return &out
}

func copyTask(t *TaskInfo) *TaskInfo {
	if t == nil {
		return nil
	}
	out := *t
	out.Scope = slices.Clone(t.Scope)
	return &out
}

// Observe replaces the bound session's ephemeral observation. No spool write.
func (b *Broker) Observe(id string, value *Presence, progress bool, owner Sink) error {
	return b.observe(id, value, progress, owner, false)
}

// ObserveDetached is Observe for hook reporters: their connection lives for one event,
// so the observation outlives it (see HookPresenceTTL) and an omitted model keeps the
// previous one, because most hook events do not carry it.
func (b *Broker) ObserveDetached(id string, value *Presence, progress bool, owner Sink) error {
	return b.observe(id, value, progress, owner, true)
}

func (b *Broker) observe(id string, value *Presence, progress bool, owner Sink, detached bool) error {
	if value == nil || owner == nil || !ValidActivity(value.State) {
		return errf(CodeBadRequest, "presence needs a state: idle, busy, waiting, error, or unknown")
	}
	p := copyPresence(value)
	p.Provider, p.Model = CleanLine(p.Provider, 128), CleanLine(p.Model, 256)
	p.WaitingFor = CleanLine(p.WaitingFor, WaitingForMax)
	if p.State != "waiting" {
		p.WaitingFor = ""
	}
	if len(p.ActiveTools) > 8 {
		return errf(CodeBadRequest, "at most 8 active tool names")
	}
	for i, tool := range p.ActiveTools {
		p.ActiveTools[i] = CleanLine(tool, 64)
	}
	if c := p.Context; c != nil && (c.Tokens < 0 || c.Window <= 0) {
		return errf(CodeBadRequest, "context needs non-negative tokens and a positive window")
	}
	if m := p.Metrics; m != nil {
		finite := func(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) }
		if m.OutputTokens < 0 || !finite(m.DurationMS) || m.DurationMS <= 0 || m.ObservedAt.IsZero() {
			return errf(CodeBadRequest, "metrics need non-negative output tokens, a positive duration, and observed_at")
		}
		m.Provider, m.Model = CleanLine(m.Provider, 128), CleanLine(m.Model, 256)
		switch m.ModelSource {
		case "":
			m.ModelSource = "unknown"
		case "response", "request", "unknown":
		default:
			return errf(CodeBadRequest, "model_source must be response, request, or unknown")
		}
		m.TPS = nil // never trust a sender's derived throughput
		if m.TTFTMS == nil {
			m.TTFTSource = "unknown"
		} else {
			if !finite(*m.TTFTMS) || *m.TTFTMS < 0 || *m.TTFTMS > m.DurationMS {
				return errf(CodeBadRequest, "ttft_ms must be between zero and duration_ms")
			}
			if m.TTFTSource != "native" && m.TTFTSource != "observed" {
				return errf(CodeBadRequest, "ttft_source must be native or observed when ttft_ms is known")
			}
			if seconds := (m.DurationMS - *m.TTFTMS) / 1000; seconds > 0 && m.OutputTokens > 0 {
				tps := float64(m.OutputTokens) / seconds
				if finite(tps) {
					m.TPS = &tps
				}
			}
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return errf(CodeNotRegistered, "session %q has not said hello", id)
	}
	now := b.now()
	p.UpdatedAt, p.StateSince, p.ProgressAt, p.Stale = now, now, now, false
	if prev := s.presence; prev != nil {
		if prev.State == p.State {
			p.StateSince = prev.StateSince
		}
		if !progress && prev.State == p.State {
			p.ProgressAt = prev.ProgressAt
		}
		if detached && p.Model == "" {
			p.Provider, p.Model = prev.Provider, prev.Model
		}
	}
	s.presence, s.presenceOwner, s.presenceHook = p, owner, detached
	s.info.LastSeen = now
	return nil
}

// SetRole changes only the responsibility advertised by this session.
func (b *Broker) SetRole(id string, value *RoleInfo) error {
	if value == nil {
		return errf(CodeBadRequest, "role object required; use an empty object to clear it")
	}
	var role *RoleInfo
	if *value != (RoleInfo{}) {
		if value.Name == "" || len(value.Name) > 64 || CleanLine(value.Name, 0) != value.Name ||
			value.Description == "" || len(value.Description) > 256 || CleanLine(value.Description, 0) != value.Description {
			return errf(CodeBadRequest, "role needs a clean name (up to 64 bytes) and description (up to 256 bytes)")
		}
		role = copyRole(value)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return errf(CodeNotRegistered, "session %q has not said hello", id)
	}
	prev := s.info.Role
	if prev == nil && role == nil || prev != nil && role != nil && *prev == *role {
		return nil
	}
	s.info.Role = role
	if err := b.store(); err != nil {
		s.info.Role = prev
		return err
	}
	return nil
}

// SetReportsTo records which session id reports to. Like a role it is a display
// label: it routes no mail and grants nothing. An empty to clears it.
func (b *Broker) SetReportsTo(id, to string) error {
	if len(to) > 256 || CleanLine(to, 0) != to {
		return errf(CodeBadRequest, "report_to needs one clean line of at most 256 bytes")
	}
	if to == id {
		return errf(CodeBadRequest, "a session cannot report to itself")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return errf(CodeNotRegistered, "session %q has not said hello", id)
	}
	if to != "" {
		if _, ok := b.sessions[to]; !ok {
			return errf(CodeNotRegistered, "session %q is not registered", to)
		}
		// Walk up from the target; a repeat means a cycle that predates this call.
		seen := map[string]bool{}
		chain := []string{id, to}
		for cur := to; cur != "" && !seen[cur]; {
			seen[cur] = true
			t, ok := b.sessions[cur]
			if !ok {
				break
			}
			// The lead is reports_to, else the spawner, as agm list -tree reads it: one that spawned
			// the other and then reports to it is a cycle all the same.
			if cur = t.info.ReportsTo; cur == "" {
				cur = t.info.Parent
			}
			if cur == id {
				return errf(CodeReportCycle, "%s would report in a cycle: %s", id, strings.Join(append(chain, id), " -> "))
			} else if cur != "" {
				chain = append(chain, cur)
			}
		}
	}
	if to == "" && s.info.ReportsTo != "" {
		// Clearing falls back to the spawner as the lead: that chain must not loop either.
		seen := map[string]bool{}
		chain := []string{id}
		for cur := s.info.Parent; cur != "" && !seen[cur]; {
			seen[cur] = true
			chain = append(chain, cur)
			if cur == id {
				return errf(CodeReportCycle, "%s would report in a cycle: %s", id, strings.Join(append(chain, id), " -> "))
			}
			t, ok := b.sessions[cur]
			if !ok {
				break
			}
			if cur = t.info.ReportsTo; cur == "" {
				cur = t.info.Parent
			}
		}
	}
	prev := s.info.ReportsTo
	if prev == to {
		return nil
	}
	s.info.ReportsTo = to
	if err := b.store(); err != nil {
		s.info.ReportsTo = prev
		return err
	}
	return nil
}

// clearLeadLocked drops ReportsTo labels that point at removed sessions and
// reports whether any changed. The caller holds b.mu and persists.
func (b *Broker) clearLeadLocked(gone ...string) bool {
	changed := false
	for _, s := range b.sessions {
		if s.info.ReportsTo != "" && slices.Contains(gone, s.info.ReportsTo) {
			s.info.ReportsTo, changed = "", true
		}
	}
	return changed
}

// SetTask persists self-declared metadata without messages or file reads. Linked
// updates retain omitted request/state/scope fields; an empty task clears it.
func (b *Broker) SetTask(id string, value *TaskInfo) error {
	if value == nil {
		return errf(CodeBadRequest, "task object required; use an empty object to clear it")
	}
	task := copyTask(value)
	task.Summary, task.WaitingFor = CleanLine(task.Summary, 500), CleanLine(task.WaitingFor, 256)
	if len(task.Scope) > 8 {
		return errf(CodeBadRequest, "at most 8 task scope paths")
	}
	scopeBytes := 0
	for _, p := range task.Scope {
		if !strings.HasPrefix(p, "/") || len(p) > 4096 || CleanLine(p, 0) != p {
			return errf(CodeBadRequest, "task scope needs absolute, single-line paths of at most 4096 bytes")
		}
		scopeBytes += len(p)
	}
	if scopeBytes > 4096 {
		return errf(CodeBadRequest, "task scope paths must sum to at most 4096 bytes")
	}
	if task.Summary == "" {
		if len(task.Scope) > 0 || task.WaitingFor != "" || task.State != "" || task.RequestID != "" {
			return errf(CodeBadRequest, "task summary required with scope, waiting_for, state or request_id")
		}
		task = nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.sessions[id]
	if !ok {
		return errf(CodeNotRegistered, "session %q has not said hello", id)
	}
	if task != nil {
		// A summary/blocker update must not silently sever a linked task's request.
		prev := s.info.Task
		if prev != nil && prev.RequestID != "" {
			if task.RequestID == "" {
				task.RequestID = prev.RequestID
			}
			if task.RequestID == prev.RequestID {
				if task.State == "" {
					task.State = prev.State
				}
				if task.Scope == nil {
					task.Scope = slices.Clone(prev.Scope)
				}
			}
		}
		if task.State != "" || task.RequestID != "" {
			if !ValidTaskState(task.State) || task.RequestID == "" || len(task.RequestID) > 256 || CleanLine(task.RequestID, 0) != task.RequestID {
				return errf(CodeBadRequest, "linked tasks need a request_id and state: accepted, working, blocked, or done")
			}
			// The current link was already validated, so long jobs survive history eviction.
			if prev == nil || prev.RequestID != task.RequestID {
				addressed := func(m *Message) bool { return m.ID == task.RequestID && m.To == id }
				if !slices.ContainsFunc(b.history, addressed) && !slices.ContainsFunc(s.mailbox, addressed) {
					return errf(CodeUnknownMsg, "task request must be a retained message addressed to this session")
				}
			}
		}
		task.UpdatedAt = b.now()
	}
	prev := s.info.Task
	s.info.Task = task
	if err := b.store(); err != nil {
		s.info.Task = prev
		return err
	}
	return nil
}

// sessionInfo is a detached read snapshot. Caller holds b.mu.
func (b *Broker) sessionInfo(s *session) SessionInfo {
	info := s.info
	info.Live, info.Queued = b.live(s), len(s.mailbox)
	info.Connected = len(s.subs) > 0 || (s.presenceOwner != nil && !s.presenceHook)
	info.Task = copyTask(s.info.Task)
	info.Role = copyRole(s.info.Role)
	info.Presence = copyPresence(s.presence)
	info.Activity = "unknown"
	if p := info.Presence; p != nil {
		age := b.now().Sub(p.UpdatedAt)
		if s.presenceHook {
			p.Stale = !b.live(s) || age >= HookPresenceTTL
		} else {
			p.Stale = s.presenceOwner == nil || age >= PresenceTTL
		}
		if !p.Stale {
			info.Activity = p.State
		}
	}
	return info
}

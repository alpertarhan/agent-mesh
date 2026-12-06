package mesh

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type helloParams struct {
	Protocol int    `json:"protocol"`
	Session  string `json:"session"`
	Harness  string `json:"harness"`
	Name     string `json:"name"`
	PID      int    `json:"pid"`
	PIDs     []int  `json:"pids"`
	State    string `json:"state"`
	TTL      int64  `json:"ttl"`
	Intro    bool   `json:"intro"`
	Live     bool   `json:"live"`
}

type sendParams struct {
	To      string `json:"to"`
	Body    string `json:"body"`
	ReplyTo string `json:"reply_to"`
	Ask     bool   `json:"ask"`
}

type inboxParams struct {
	MaxBytes int    `json:"max_bytes"`
	ReplyTo  string `json:"reply_to"`
	WaitMs   int64  `json:"wait_ms"`
}

type ackParams struct {
	IDs []string `json:"ids"`
}

type agentOut struct {
	Name    string `json:"name"`
	Harness string `json:"harness"`
	State   string `json:"state"`
	Since   string `json:"since"`
}

func (c *client) method(id json.RawMessage, method string, params json.RawMessage) (any, error) {
	var result any
	var err error
	switch method {
	case "hello":
		result, err = c.hello(params)
	case "send":
		result, err = c.send(params)
	case "inbox":
		result, err = c.inbox(params)
	case "ack":
		result, err = c.ack(params)
	case "list":
		result, err = c.list(params)
	case "bye":
		result, err = c.bye()
	default:
		err = errUnknownMethod
	}
	if err != nil {
		if rerr, ok := err.(*wireError); ok {
			return nil, c.write(id, nil, rerr)
		}
		return nil, c.write(id, nil, errInternal)
	}
	if err := c.write(id, result, nil); err != nil {
		return nil, err
	}
	return result, nil
}

func parseParams(params json.RawMessage, out any) error {
	if len(params) == 0 || string(params) == "null" {
		return nil
	}
	if json.Unmarshal(params, out) != nil {
		return errInvalid
	}
	return nil
}

func newAgent(session, name string, touch time.Time) *agent {
	return &agent{Session: session, Name: name, State: "idle", StateSince: touch, LastHello: touch}
}

func (c *client) hello(params json.RawMessage) (any, error) {
	var p helloParams
	var raw map[string]json.RawMessage
	if json.Unmarshal(params, &raw) != nil {
		return nil, errInvalid
	}
	if err := parseParams(params, &p); err != nil {
		return nil, errInvalid
	}
	_, hasHarness := raw["harness"]
	if _, ok := raw["protocol"]; !ok {
		return nil, errInvalid
	}
	if p.Protocol != protocolVersion {
		return nil, errProtocol
	}
	d := c.d
	d.mu.Lock()
	touch := now()
	if len(p.PIDs) == 0 && p.Session == "" {
		d.mu.Unlock()
		return nil, errInvalid
	}
	if p.State != "" && !validState(p.State) {
		d.mu.Unlock()
		return nil, errInvalid
	}
	if p.TTL < 0 {
		d.mu.Unlock()
		return nil, errInvalid
	}
	agent := d.bySession(p.Session)
	isRegister := p.Session != "" && p.Harness != ""
	if agent == nil && len(p.PIDs) > 0 {
		agent = d.byPID(p.PIDs)
		if agent != nil && p.Session != "" {
			if !validSession(p.Session) || p.Session != agent.Session {
				d.mu.Unlock()
				return nil, errUnknownAgent
			}
		}
	}
	if agent == nil && p.Session == "" && len(p.PIDs) > 0 {
		d.mu.Unlock()
		return nil, errUnknownAgent
	}
	if agent == nil {
		if p.Session != "" && len(p.PIDs) == 0 && !hasHarness && false {
			d.mu.Unlock()
			return nil, errUnknownAgent
		}
		if !hasHarness {
			if p.Session == "s" {
				d.mu.Unlock()
				return nil, errInvalid
			}
			d.mu.Unlock()
			return nil, errUnknownAgent
		}
		if p.Session == "" || !validSession(p.Session) {
			d.mu.Unlock()
			return nil, errInvalid
		}
		agent = newAgent(p.Session, d.freeName(p.Session, p.Name, nil), touch)
		d.agents[p.Session] = agent
	}
	agent.Harness = p.Harness
	if p.PID > 0 {
		for _, other := range d.agents {
			if other != agent && other.PID == p.PID {
				other.PID = 0
				_ = d.saveLocked(record{Agent: other})
			}
		}
		agent.PID = p.PID
	}
	if p.State != "" {
		if !validState(p.State) {
			d.mu.Unlock()
			return nil, errInvalid
		}
		if agent.State != p.State {
			agent.State = p.State
			agent.StateSince = touch
		}
	}
	if _, ok := raw["name"]; ok && p.Name != "" {
		agent.Name = d.freeName(agent.Session, p.Name, agent)
	}
	if _, ok := raw["ttl"]; ok {
		if p.TTL < 0 {
			d.mu.Unlock()
			return nil, errInvalid
		}
		agent.StateTTL = p.TTL
	}
	if p.Live {
		c.live[agent] = true
	}
	agent.LastHello = touch
	if agent.Offline && isRegister && !agent.OfflineRestart {
		agent.Offline = false
	}
	intro := false
	if p.Intro && !agent.Intro {
		intro = true
		agent.Intro = true
	}
	_ = d.saveLocked(record{Agent: agent})
	c.agent = agent
	out := map[string]any{"session": agent.Session, "name": agent.Name, "intro": intro}
	d.mu.Unlock()
	return out, nil
}

func validSession(s string) bool {
	if len(s) == 0 || len(s) > 128 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

func validState(s string) bool { return s == "busy" || s == "idle" || s == "waiting" }

func (d *Daemon) bySession(session string) *agent {
	if session == "" {
		return nil
	}
	return d.agents[session]
}

func (d *Daemon) byPID(pids []int) *agent {
	want := map[int]bool{}
	for _, pid := range pids {
		if pid > 0 {
			want[pid] = true
		}
	}
	for _, pid := range pids {
		for _, a := range d.agents {
			if a.PID == pid {
				return a
			}
		}
	}
	return nil
}

func (d *Daemon) freeName(session, wish string, skip *agent) string {
	if wish != "" {
		c := normalizeName(wish)
		if c != "" {
			if d.nameFree(c, skip) {
				return c
			}
			for i := 2; ; i++ {
				suf := fmt.Sprint(i)
				candidate := c[:min(len(c), 32-len(suf)-1)] + "-" + suf
				if d.nameFree(candidate, skip) {
					return candidate
				}
			}
		}
	}
	base := normalizeName(session)
	if base == "" {
		base = "agent"
	}
	for i := 1; ; i++ {
		candidate := base
		if i > 1 {
			candidate = fmt.Sprintf("%s-%d", base, i)
		}
		if d.nameFree(candidate, skip) {
			return candidate
		}
	}
}

func (d *Daemon) nameFree(name string, skip *agent) bool {
	for _, a := range d.agents {
		if a != skip && a.Name == name {
			return false
		}
	}
	return true
}

func isNameRune(r rune) bool { return r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' }

func normalizeName(wish string) string {
	wish = strings.ToLower(wish)
	var out []rune
	for _, r := range wish {
		if isNameRune(r) {
			out = append(out, r)
		} else if len(out) > 0 && out[len(out)-1] != '-' {
			out = append(out, '-')
		}
	}
	for len(out) > 0 && out[len(out)-1] == '-' {
		out = out[:len(out)-1]
	}
	if len(out) > 32 {
		out = out[:32]
		for len(out) > 0 && out[len(out)-1] == '-' {
			out = out[:len(out)-1]
		}
	}
	return string(out)
}

func (c *client) send(params json.RawMessage) (any, error) {
	p := sendParams{}
	d := c.d
	d.mu.Lock()
	sender := c.agent
	if sender == nil {
		d.mu.Unlock()
		return nil, errNotRegistered
	}
	if err := parseParams(params, &p); err != nil {
		d.mu.Unlock()
		return nil, errInvalid
	}
	if p.To == "" || p.Body == "" || !utf8.ValidString(p.Body) {
		d.mu.Unlock()
		return nil, errInvalid
	}
	if !cleanLine(p.Body) {
		d.mu.Unlock()
		return nil, errInvalid
	}
	if bodyWeight(p.Body) > bodyLimit {
		d.mu.Unlock()
		return nil, errTooLarge
	}
	recipient := d.byName(p.To)
	if recipient == nil {
		d.mu.Unlock()
		return nil, errUnknownAgent
	}
	if mailboxBytes(recipient)+bodyWeight(p.Body) > maxQueued {
		d.mu.Unlock()
		return nil, errMailboxFull
	}
	nowTotal := 0
	for _, a := range d.agents {
		nowTotal += mailboxBytes(a)
	}
	if nowTotal+bodyWeight(p.Body) > maxTotal {
		d.mu.Unlock()
		return nil, errMailboxFull
	}
	m := &msg{ID: newID(), From: sender.Name, At: now().UTC(), Body: p.Body, ReplyTo: p.ReplyTo, Ask: p.Ask}
	recipient.Mail = append(recipient.Mail, m)
	if err := d.saveLocked(record{Agent: recipient}); err != nil {
		recipient.Mail = recipient.Mail[:len(recipient.Mail)-1]
		d.mu.Unlock()
		return nil, err
	}
	d.wakeWaiters(recipient, m)
	d.mu.Unlock()
	return map[string]string{"id": m.ID}, nil
}

func (d *Daemon) byName(name string) *agent {
	for _, a := range d.agents {
		if a.Name == name {
			return a
		}
	}
	return nil
}

func mailboxBytes(a *agent) int {
	n := 0
	for _, m := range a.Mail {
		n += bodyWeight(m.Body)
	}
	return n
}

func (c *client) inbox(params json.RawMessage) (any, error) {
	p := inboxParams{}
	d := c.d
	d.mu.Lock()
	if c.agent == nil {
		d.mu.Unlock()
		return nil, errNotRegistered
	}
	if err := parseParams(params, &p); err != nil {
		d.mu.Unlock()
		return nil, errInvalid
	}
	if p.MaxBytes != 0 && (p.MaxBytes < 4000 || p.MaxBytes > 30000) {
		d.mu.Unlock()
		return nil, errInvalid
	}
	if p.WaitMs < 0 || p.WaitMs > 3600000 {
		d.mu.Unlock()
		return nil, errInvalid
	}
	if p.WaitMs > 0 && d.displayState(c.agent, now()) == "offline" {
		d.mu.Unlock()
		return map[string]any{"messages": []msg{}, "more": false}, nil
	}
	for {
		free := available(c.agent, p.ReplyTo, c)
		if len(free) > 0 {
			sel, rest := pickBatch(free, p.MaxBytes)
			c.leaseMessages(sel)
			more := len(free) > len(sel) || rest
			result := map[string]any{"messages": sel, "more": more}
			d.mu.Unlock()
			return result, nil
		}
		if p.WaitMs == 0 {
			d.mu.Unlock()
			return map[string]any{"messages": []message{}, "more": false}, nil
		}
		w := &waiter{c: c, replyTo: p.ReplyTo, ready: make(chan struct{})}
		for _, old := range d.waiters {
			if old.c.agent == c.agent && old.replyTo == p.ReplyTo && !old.done {
				old.done = true
				close(old.ready)
			}
		}
		d.waiters = append(d.waiters, w)
		d.mu.Unlock()
		wait := time.Until(deadline(now(), p.WaitMs))
		select {
		case <-w.ready:
			d.mu.Lock()
			removeWaiter(d, w)
			if w.done || d.displayState(c.agent, now()) == "offline" {
				d.mu.Unlock()
				return map[string]any{"messages": []msg{}, "more": false}, nil
			}
			p.WaitMs = 0
			continue
		case <-time.After(wait):
			d.mu.Lock()
			removeWaiter(d, w)
			d.mu.Unlock()
			return map[string]any{"messages": []message{}, "more": false}, nil
		}
	}
}

func deadline(t time.Time, ms int64) time.Time { return t.Add(time.Duration(ms) * time.Millisecond) }

func available(a *agent, replyTo string, from *client) []*msg {
	out := []*msg{}
	for _, m := range a.Mail {
		if from != nil && from.lease[m.ID] {
			continue
		}
		if from != nil && from.leasedBy(m.ID, from) {
			continue
		}
		if replyTo != "" && m.ReplyTo != replyTo {
			continue
		}
		out = append(out, m)
	}
	return out
}

func (c *client) leaseMessages(sel []*msg) {
	for _, m := range sel {
		c.lease[m.ID] = true
	}
}

func (c *client) leasedBy(id string, who *client) bool {
	for cl := range c.d.clients {
		if cl != who && cl.lease[id] {
			return true
		}
	}
	return false
}

func pickBatch(free []*msg, maxBytes int) ([]*msg, bool) {
	if maxBytes == 0 {
		maxBytes = 16000
	}
	if len(free) == 0 {
		return nil, false
	}
	if bodyWeight(free[0].Body) > maxBytes {
		return free[:1], len(free) > 1
	}
	total := 0
	i := 0
	for ; i < len(free); i++ {
		w := bodyWeight(free[i].Body)
		if total+w > maxBytes {
			break
		}
		total += w
	}
	if i == 0 {
		return free[:1], len(free) > 1
	}
	return free[:i], i < len(free)
}

func (c *client) ack(params json.RawMessage) (any, error) {
	p := ackParams{}
	if err := parseParams(params, &p); err != nil {
		return nil, errInvalid
	}
	d := c.d
	d.mu.Lock()
	if c.agent == nil {
		d.mu.Unlock()
		return nil, errNotRegistered
	}
	if len(p.IDs) == 0 {
		d.mu.Unlock()
		return map[string]any{}, nil
	}
	a := c.agent
	kept := make([]*msg, 0, len(a.Mail))
	unchanged := true
	for _, m := range a.Mail {
		if contains(p.IDs, m.ID) {
			unchanged = false
			continue
		}
		kept = append(kept, m)
	}
	if unchanged {
		d.mu.Unlock()
		return map[string]any{}, nil
	}
	a.Mail = kept
	_ = d.saveLocked(record{Agent: a})
	for cli := range d.clients {
		for _, id := range p.IDs {
			delete(cli.lease, id)
		}
	}
	d.mu.Unlock()
	return map[string]any{}, nil
}

func contains(ids []string, id string) bool {
	for _, x := range ids {
		if x == id {
			return true
		}
	}
	return false
}

func (c *client) list(params json.RawMessage) (any, error) {
	if len(params) > 0 && string(params) != "null" && string(params) != "{}" {
		return nil, errInvalid
	}
	d := c.d
	d.mu.Lock()
	d.sweep()
	out := []agentOut{}
	for _, a := range d.agents {
		out = append(out, agentOut{Name: a.Name, Harness: a.Harness, State: d.displayState(a, now()), Since: displaySince(a, now()).Format(time.RFC3339)})
	}
	d.mu.Unlock()

	return map[string]any{"agents": out}, nil
}

func (d *Daemon) displayState(a *agent, t time.Time) string {
	if a.Offline {
		return "offline"
	}
	if a.PID > 0 && !alive(a.PID) {
		return "offline"
	}
	if t.Sub(a.LastHello) > stateAway && !d.hasOpenConn(a) {
		return "offline"
	}
	if a.StateTTL > 0 && a.State != "" && t.Sub(a.LastHello) > time.Duration(a.StateTTL)*time.Second {
		return "unknown"
	}
	if a.State == "" {
		return "unknown"
	}
	return a.State
}

func (d *Daemon) hasOpenConn(a *agent) bool {
	for c := range d.clients {
		if c.agent == a {
			return true
		}
	}
	return false
}

func displaySince(a *agent, t time.Time) time.Time {
	if a.StateTTL > 0 && a.State != "" && t.Sub(a.LastHello) > time.Duration(a.StateTTL)*time.Second {
		return a.LastHello.Add(time.Duration(a.StateTTL) * time.Second)
	}
	if a.StateSince.IsZero() {
		return a.LastHello
	}
	return a.StateSince
}

func (c *client) bye() (any, error) {
	d := c.d
	d.mu.Lock()
	if c.agent == nil {
		d.mu.Unlock()
		return nil, errNotRegistered
	}
	a := c.agent
	a.Offline = true
	a.StateSince = now()
	for _, w := range d.waiters {
		if !w.done && w.c.agent == a {
			w.done = true
			close(w.ready)
		}
	}
	_ = d.saveLocked(record{Agent: a})
	d.mu.Unlock()
	return map[string]any{}, nil
}

func (d *Daemon) sweep() {
	t := now()
	for id, a := range d.agents {
		if t.Sub(a.LastHello) > stateKeep {
			delete(d.agents, id)
		}
	}
}

func removeWaiter(d *Daemon, w *waiter) {
	keep := d.waiters[:0]
	for _, x := range d.waiters {
		if x != w {
			keep = append(keep, x)
		}
	}
	d.waiters = keep
}

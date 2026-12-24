package mesh

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

var ops = map[string]func(*client, json.RawMessage) (any, error){
	"hello": (*client).hello, "rename": (*client).rename, "send": (*client).send, "inbox": (*client).inbox,
	"ack": (*client).ack, "list": (*client).list, "bye": (*client).bye,
}

// call runs one method under the daemon lock; inbox lets go of it while it waits.
func (c *client) call(method string, params json.RawMessage) (any, error) {
	op := ops[method]
	if op == nil {
		return nil, errMethod
	}
	d := c.d
	d.mu.Lock()
	defer d.mu.Unlock()
	if c.agent == nil && method != "hello" && method != "list" {
		return nil, errNotRegistered
	}
	seq := d.seq
	defer d.compactLocked(seq)
	d.expireLocked()
	return op(c, params)
}

func (d *Daemon) expireLocked() {
	t := now()
	for s, a := range d.agents {
		if t.Sub(a.LastHello) > keepFor && !d.connected(a) && d.saveLocked(record{Gone: s}) == nil {
			delete(d.agents, s)
			d.total -= a.queued
			for _, m := range a.Mail {
				if h := d.lease[m]; h != nil {
					delete(h.held, m)
					delete(d.lease, m)
				}
			}
		}
	}
}

// parse decodes params strictly by type; absent or null params leave v zero.
func parse(params json.RawMessage, v any) error {
	if len(params) == 0 {
		return nil
	}
	if json.Unmarshal(params, v) != nil {
		return errInvalid
	}
	return nil
}

type helloParams struct {
	Protocol    *int
	Session     string
	Harness     *string
	Name        string
	PID         *int
	PIDs        []int
	State       string
	TTL         int64
	Intro, Live bool
}

func (c *client) hello(params json.RawMessage) (any, error) {
	var p helloParams
	if parse(params, &p) != nil || p.Protocol == nil {
		return nil, errInvalid
	}
	if *p.Protocol != protocolVersion {
		return nil, errProtocol
	}
	if slices.ContainsFunc(p.PIDs, func(n int) bool { return !validPID(n) }) {
		return nil, errInvalid
	}
	d, t := c.d, now()
	a := d.agents[p.Session]
	intro := false
	if p.Harness == nil { // bind: an existing agent, unchanged
		if p.Session == "" && len(p.PIDs) == 0 {
			return nil, errInvalid
		}
		if a == nil && p.Session == "" {
			var fallback *agent
			for _, pid := range p.PIDs {
				cand, live := d.byPID(pid)
				if cand == nil {
					continue
				}
				if live {
					a = cand
					break
				}
				if fallback == nil {
					fallback = cand
				}
			}
			if a == nil {
				a = fallback
			}
		}
		if a == nil {
			return nil, errUnknownAgent
		}
	} else {
		pid := 0
		if p.PID != nil {
			pid = *p.PID
		}
		cwd, hasCwd, err := cwdFromHello(params)
		if err != nil {
			return nil, err
		}
		if !validSession(p.Session) || !harnessName().MatchString(*p.Harness) ||
			p.PID != nil && !validPID(pid) || p.TTL < 0 || p.TTL > 604800 ||
			p.State != "" && p.State != "busy" && p.State != "idle" && p.State != "waiting" {
			return nil, errInvalid
		}
		// Change a copy and keep it only once it is on disk; other connections hold a.
		n := agent{Session: p.Session, State: "idle", Since: t}
		if a != nil {
			n = *a
		}
		n.Harness = *p.Harness
		if hasCwd {
			n.Cwd = cwd
		}
		if p.Name != "" || n.Name == "" {
			base := normalizeName(p.Name)
			if base == "" {
				base = normalizeName(n.Harness)
			}
			if base == "" { // a harness of hyphens only
				base = "agent"
			}
			if n.AutoName == "" {
				d.assignName(&n, base)
			} else {
				n.AutoName = base
			}
		}
		if n.Offline || p.State != "" && p.State != n.State {
			n.Since = t
		}
		if p.State != "" {
			n.State = p.State
		}
		if pid > 0 {
			if a == nil || a.PID != pid || !d.isLatestPID(a, pid) {
				n.PIDSeq = d.pidSeq + 1
			}
			n.PID = pid
		}
		intro = p.Intro && !n.Intro
		n.Intro = n.Intro || p.Intro
		n.Offline, n.LastHello = false, t
		if p.State != "" || p.TTL > 0 {
			n.TTL = p.TTL
		}
		coalesce := !helloChanged(a, &n) && !a.savedAt.IsZero() &&
			t.Sub(a.savedAt) >= 0 && t.Sub(a.savedAt) < helloCoalesceWindow(n.TTL)
		if !coalesce {
			if err := d.saveLocked(record{Agent: &n}); err != nil {
				return nil, err
			}
			n.savedAt = t
		}
		replacingPID := a != nil && a.PID > 0 && a.PID != n.PID
		if replacingPID && !alive(a.PID) {
			n.waitEpoch++
			d.endWaiters(func(w *waiter) bool { return w.client.agent == a }, true)
		}
		a = d.putAgent(&n)
		switch p.State {
		case "busy", "waiting":
			a.busyEpoch++
			d.endWaiters(func(w *waiter) bool { return w.client.agent == a && w.idleOnly }, false)
		case "idle":
			d.wakeIdle(a)
		}
	}
	c.agent = a
	if p.Live {
		c.live[a] = true
	}
	return map[string]any{"session": a.Session, "name": a.Name, "intro": intro}, nil
}

// validPID keeps a pid in what kill takes; a larger one would wrap to 1 or -1.
func validPID(n int) bool { return n >= 1 && n <= 1<<31-1 }

// Hook and CLI processes import mesh without serving.
var (
	harnessName = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile("^[a-z0-9-]{1,32}$") })
	messageID   = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile("^([0-9a-f]{16}){1,2}$") })
	nonName     = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile("[^a-z0-9]+") })
)

func validSession(s string) bool {
	return len(s) > 0 && len(s) <= 128 && !strings.ContainsFunc(s, unicode.IsControl)
}

func ValidCwd(s string) bool {
	return utf8.ValidString(s) && len(s) > 0 && len(s) <= 4096 && !strings.ContainsFunc(s, unicode.IsControl)
}

// cwdFromHello reads the exact "cwd" key. A bind does not call it, so a bad value is ignored there.
func cwdFromHello(params json.RawMessage) (string, bool, error) {
	if len(params) == 0 {
		return "", false, nil
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(params, &obj) != nil {
		return "", false, errInvalid
	}
	raw, ok := obj["cwd"]
	if !ok {
		return "", false, nil
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return "", false, errInvalid
	}
	s, ok := v.(string)
	if !ok || !ValidCwd(s) {
		return "", false, errInvalid
	}
	return s, true, nil
}

const maxHelloCoalesce = 5 * time.Minute

func helloCoalesceWindow(ttl int64) time.Duration {
	if ttl <= 0 {
		return maxHelloCoalesce
	}
	return min(maxHelloCoalesce, time.Duration(ttl)*time.Second/2)
}

func helloChanged(a, n *agent) bool {
	return a == nil ||
		a.Harness != n.Harness ||
		a.Name != n.Name ||
		a.AutoName != n.AutoName ||
		a.State != n.State ||
		!a.Since.Equal(n.Since) ||
		a.Offline != n.Offline ||
		a.PID != n.PID ||
		a.PIDSeq != n.PIDSeq ||
		a.TTL != n.TTL ||
		a.Intro != n.Intro ||
		a.Route != n.Route ||
		a.Cwd != n.Cwd
}

func (d *Daemon) isLatestPID(a *agent, pid int) bool {
	for _, o := range d.agents {
		if o != a && o.PID == pid && o.PIDSeq >= a.PIDSeq {
			return false
		}
	}
	return true
}

func (d *Daemon) putAgent(n *agent) *agent {
	if n.PIDSeq > d.pidSeq {
		d.pidSeq = n.PIDSeq
	}
	if a := d.agents[n.Session]; a != nil {
		n.Mail, n.queued = a.Mail, a.queued
		*a = *n
		return a
	}
	d.agents[n.Session] = n
	return n
}

func (d *Daemon) byPID(pid int) (*agent, bool) {
	if pid <= 0 {
		return nil, false
	}
	t, pidAlive := now(), alive(pid)
	var best *agent
	bestLive := false
	for _, a := range d.agents {
		if a.PID != pid {
			continue
		}
		live := pidAlive && !a.Offline && (t.Sub(a.LastHello) <= awayAfter || d.connected(a))
		if betterPIDHolder(a, best, live, bestLive) {
			best, bestLive = a, live
		}
	}
	return best, bestLive
}

func betterPIDHolder(a, best *agent, live, bestLive bool) bool {
	if best == nil {
		return true
	}
	if live != bestLive {
		return live
	}
	if a.PIDSeq != best.PIDSeq {
		return a.PIDSeq > best.PIDSeq
	}
	if !a.LastHello.Equal(best.LastHello) {
		return a.LastHello.After(best.LastHello)
	}
	return a.Session > best.Session
}

func (d *Daemon) byName(name string) *agent {
	for _, a := range d.agents {
		if a.Name == name {
			return a
		}
	}
	return nil
}

func normalizeName(s string) string {
	s = strings.Trim(nonName().ReplaceAllString(strings.ToLower(s), "-"), "-")
	return strings.TrimRight(s[:min(len(s), 32)], "-")
}

func (c *client) rename(params json.RawMessage) (any, error) {
	var p struct {
		Name string
		Auto bool
	}
	if parse(params, &p) != nil || p.Auto && p.Name != "" {
		return nil, errInvalid
	}
	n := *c.agent
	if p.Auto {
		if n.AutoName != "" {
			c.d.assignName(&n, n.AutoName)
			n.AutoName = ""
		}
	} else {
		base := normalizeName(p.Name)
		if base == "" {
			return nil, errInvalid
		}
		if n.AutoName == "" {
			n.AutoName = n.Name
		}
		c.d.assignName(&n, base)
	}
	if n.AutoName != c.agent.AutoName || n.Name != c.agent.Name {
		if err := c.d.saveLocked(record{Agent: &n}); err != nil {
			return nil, err
		}
		n.savedAt = n.LastHello
		*c.agent = n
	}
	return map[string]string{"name": n.Name}, nil
}

func (d *Daemon) assignName(a *agent, base string) {
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			suf := "-" + strconv.Itoa(i)
			name = strings.TrimRight(base[:min(len(base), 32-len(suf))], "-") + suf
		}
		if name == a.Name {
			return
		}
		if d.byName(name) == nil {
			a.Name, a.Intro = name, false
			return
		}
	}
}

// weight is a body's size as delivered: two spaces of indent per line.
func weight(body string) int { return len(body) + 2*strings.Count(body, "\n") + 2 }

func queueCharge(w int) int { return max(w, minQueuedWeight) }

func cleanBody(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return r != '\n' && r != '\t' && unicode.IsControl(r) || unicode.Is(unicode.Cf, r) && r != 0x200c && r != 0x200d ||
			unicode.In(r, unicode.Zl, unicode.Zp)
	})
}

// ValidReplyID excludes old 16-digit IDs: they have no return address.
func ValidReplyID(id string) bool {
	return len(id) == 32 && messageID().MatchString(id)
}

func (d *Daemon) byRoute(route string) *agent {
	for _, a := range d.agents {
		if a.Route == route {
			return a
		}
	}
	return nil
}

func (c *client) send(params json.RawMessage) (any, error) {
	var p struct {
		To, Body string
		ReplyTo  string `json:"reply_to"`
		Ask      bool
	}
	if parse(params, &p) != nil || p.Body == "" || !cleanBody(p.Body) || p.To == "" && p.ReplyTo == "" {
		return nil, errInvalid
	}
	if p.ReplyTo != "" && !ValidReplyID(p.ReplyTo) {
		return nil, errInvalid
	}
	w := weight(p.Body)
	if w > bodyLimit {
		return nil, errTooLarge
	}
	d := c.d
	var to *agent
	if p.ReplyTo == "" {
		to = d.byName(p.To)
	} else {
		to = d.byRoute(p.ReplyTo[16:])
		// A sender may attach its own ID to a follow-up addressed to the same peer.
		if to == c.agent && p.To != "" {
			to = d.byName(p.To)
		}
	}
	if to == nil {
		return nil, errUnknownAgent
	}
	charge := queueCharge(w)
	if to.queued+charge > maxQueued || d.total+charge > maxTotal {
		return nil, errMailboxFull
	}
	r := record{Session: to.Session}
	if c.agent.Route == "" {
		route := randomHex()
		for d.byRoute(route) != nil {
			route = randomHex()
		}
		c.agent.Route = route
		r.Agent = c.agent
	}
	m := &msg{ID: randomHex() + c.agent.Route, From: c.agent.Name, At: now().UTC(), Body: p.Body, ReplyTo: p.ReplyTo, Ask: p.Ask}
	r.Msg = m
	if err := d.saveLocked(r); err != nil {
		if r.Agent != nil {
			c.agent.Route = ""
		}
		return nil, err
	}
	if r.Agent != nil {
		c.agent.savedAt = c.agent.LastHello
	}
	to.Mail = append(to.Mail, m)
	to.queued += charge
	d.total += charge
	d.wake(to, m.ReplyTo, m)
	return map[string]string{"id": m.ID}, nil
}

// Lease a new reply before its waiter drops out of the queue and a plain inbox can take it.
func (d *Daemon) wake(a *agent, replyTo string, sent *msg) {
	pick := -1
	for i, w := range d.waiters {
		if w.waitIdle {
			continue
		}
		if w.client.agent == a && w.replyTo == replyTo {
			pick = i
			break
		}
		if w.client.agent == a && w.replyTo == "" && pick < 0 {
			pick = i
		}
	}
	if pick >= 0 {
		w := d.waiters[pick]
		var handoff *msg
		if sent != nil && w.replyTo != "" {
			d.lease[sent], w.client.held[sent] = w.client, a
			handoff = sent
		}
		w.ready <- handoff
		d.waiters = slices.Delete(d.waiters, pick, pick+1)
	}
}

// wakeIdle wakes idle_only grace waiters once hello transitions the agent to idle.
func (d *Daemon) wakeIdle(a *agent) {
	d.waiters = slices.DeleteFunc(d.waiters, func(w *waiter) bool {
		if w.client.agent != a || !w.waitIdle {
			return false
		}
		w.ready <- nil
		return true
	})
}

// endWaiters answers the matching waiters with no mail.
func (d *Daemon) endWaiters(match func(*waiter) bool, offline bool) {
	d.waiters = slices.DeleteFunc(d.waiters, func(w *waiter) bool {
		if !match(w) {
			return false
		}
		w.offline = offline
		close(w.ready)
		return true
	})
}

func (c *client) inbox(params json.RawMessage) (any, error) {
	var p struct {
		MaxBytes int    `json:"max_bytes"`
		ReplyTo  string `json:"reply_to"`
		WaitMs   int64  `json:"wait_ms"`
		IdleOnly bool   `json:"idle_only"`
	}
	if parse(params, &p) != nil || p.MaxBytes != 0 && (p.MaxBytes < 4000 || p.MaxBytes > 30000) || p.WaitMs < 0 || p.WaitMs > 3600000 ||
		p.ReplyTo != "" && !messageID().MatchString(p.ReplyTo) {
		return nil, errInvalid
	}
	if p.MaxBytes == 0 {
		p.MaxBytes = 16000
	}
	d, a := c.d, c.agent
	type batch struct {
		Messages []*msg `json:"messages"`
		More     bool   `json:"more"`
		Offline  bool   `json:"offline,omitempty"`
	}
	empty := batch{Messages: []*msg{}}
	releaseFirst := func(first *msg) {
		if first != nil && d.lease[first] == c {
			delete(d.lease, first)
			delete(c.held, first)
			d.wake(a, first.ReplyTo, nil)
		}
	}
	deadline := time.Now().Add(time.Duration(p.WaitMs) * time.Millisecond)
	var timeout *time.Timer
	var first *msg
	epoch, busyEpoch := a.waitEpoch, a.busyEpoch
	if p.WaitMs > 0 && p.IdleOnly {
		if st := d.state(a); st == "busy" || st == "waiting" {
			wait := min(idleGrace, time.Until(deadline))
			if wait <= 0 {
				return empty, nil
			}
			d.endWaiters(func(o *waiter) bool { return o.client.agent == a && o.replyTo == p.ReplyTo && o.waitIdle }, false)
			w := &waiter{client: c, replyTo: p.ReplyTo, idleOnly: true, waitIdle: true, ready: make(chan *msg, 1)}
			d.waiters = append(d.waiters, w)
			grace := time.NewTimer(wait)
			woke := false
			d.mu.Unlock()
			select {
			case _, woke = <-w.ready:
			case <-grace.C:
			case <-c.gone:
			}
			grace.Stop()
			d.mu.Lock()
			d.waiters = slices.DeleteFunc(d.waiters, func(o *waiter) bool { return o == w })
			if !woke {
				select {
				case _, woke = <-w.ready:
				default:
				}
			}
			select {
			case <-c.gone:
				return empty, nil
			default:
			}
			if w.offline || epoch != a.waitEpoch || d.state(a) == "offline" {
				return batch{Messages: []*msg{}, Offline: true}, nil
			}
			if !woke || busyEpoch != a.busyEpoch || d.state(a) != "idle" {
				return empty, nil
			}
		}
	}
	for {
		if p.WaitMs > 0 && (epoch != a.waitEpoch || d.state(a) == "offline") {
			releaseFirst(first)
			return batch{Messages: []*msg{}, Offline: true}, nil
		}
		if p.WaitMs > 0 && p.IdleOnly {
			if st := d.state(a); busyEpoch != a.busyEpoch || st == "busy" || st == "waiting" {
				releaseFirst(first)
				return empty, nil
			}
		}
		got := empty
		total := 0
		if first != nil {
			got.Messages = append(got.Messages, first)
			total = weight(first.Body)
		}
		for _, m := range a.Mail {
			if d.lease[m] != nil || p.ReplyTo != "" && m.ReplyTo != p.ReplyTo {
				continue
			}
			w := weight(m.Body)
			if len(got.Messages) > 0 && total+w > p.MaxBytes {
				got.More = true
				break
			}
			total += w
			got.Messages = append(got.Messages, m)
			d.lease[m], c.held[m] = c, a
		}
		if len(got.Messages) > 0 || p.WaitMs == 0 {
			return got, nil
		}
		if timeout == nil {
			rem := time.Until(deadline)
			if rem <= 0 {
				return empty, nil
			}
			timeout = time.NewTimer(rem)
			defer timeout.Stop()
		}
		d.endWaiters(func(o *waiter) bool { return o.client.agent == a && o.replyTo == p.ReplyTo }, false)
		w := &waiter{client: c, replyTo: p.ReplyTo, idleOnly: p.IdleOnly, ready: make(chan *msg, 1)}
		d.waiters = append(d.waiters, w)
		woke := false
		d.mu.Unlock()
		select {
		case first, woke = <-w.ready:
		case <-timeout.C:
		case <-c.gone:
		}
		d.mu.Lock()
		d.waiters = slices.DeleteFunc(d.waiters, func(o *waiter) bool { return o == w })
		if !woke {
			select {
			case first = <-w.ready:
			default:
			}
			if first == nil {
				if w.offline {
					return batch{Messages: []*msg{}, Offline: true}, nil
				}
				return empty, nil
			}
		}
	}
}

func (c *client) ack(params json.RawMessage) (any, error) {
	var p struct{ IDs []*string }
	if parse(params, &p) != nil {
		return nil, errInvalid
	}
	want := make(map[string]bool, len(p.IDs))
	for _, id := range p.IDs {
		if id == nil {
			return nil, errInvalid
		}
		want[*id] = true
	}
	d, a := c.d, c.agent
	var ids []string
	for _, m := range a.Mail {
		if want[m.ID] {
			ids = append(ids, m.ID)
		}
	}
	if ids == nil {
		return struct{}{}, nil
	}
	if err := d.saveLocked(record{Session: a.Session, Acked: ids}); err != nil {
		return nil, err
	}
	a.Mail = slices.DeleteFunc(a.Mail, func(m *msg) bool {
		if !want[m.ID] {
			return false
		}
		if h := d.lease[m]; h != nil {
			delete(h.held, m)
			delete(d.lease, m)
		}
		charge := queueCharge(weight(m.Body))
		a.queued -= charge
		d.total -= charge
		return true
	})
	return struct{}{}, nil
}

func (c *client) list(params json.RawMessage) (any, error) {
	if parse(params, &struct{}{}) != nil {
		return nil, errInvalid
	}
	type status struct {
		Name    string    `json:"name"`
		Harness string    `json:"harness"`
		State   string    `json:"state"`
		Since   time.Time `json:"since"`
		Pending int       `json:"pending"`
		Cwd     string    `json:"cwd,omitempty"`
	}
	out := make([]status, 0, len(c.d.agents))
	for _, a := range c.d.agents {
		out = append(out, status{
			Name: a.Name, Harness: a.Harness, State: c.d.state(a),
			Since: a.Since.UTC(), Pending: len(a.Mail), Cwd: a.Cwd,
		})
	}
	slices.SortFunc(out, func(a, b status) int { return strings.Compare(a.Name, b.Name) })
	return map[string]any{"agents": out}, nil
}

func (d *Daemon) state(a *agent) string {
	t := now()
	switch {
	case a.Offline, a.PID > 0 && !alive(a.PID), t.Sub(a.LastHello) > awayAfter && !d.connected(a):
		return "offline"
	case a.TTL > 0 && t.Sub(a.LastHello) > time.Duration(a.TTL)*time.Second:
		return "unknown"
	}
	return a.State
}

func (d *Daemon) connected(a *agent) bool {
	for c := range d.clients {
		if c.agent == a {
			return true
		}
	}
	return false
}

func (c *client) bye(json.RawMessage) (any, error) {
	return struct{}{}, c.d.offlineLocked(c.agent)
}

// offlineLocked marks a offline and ends its blocking inboxes; its mail stays queued.
// A failed write leaves the agent as it was.
func (d *Daemon) offlineLocked(a *agent) error {
	was, since := a.Offline, a.Since
	a.Offline, a.Since = true, now()
	if err := d.saveLocked(record{Agent: a}); err != nil {
		a.Offline, a.Since = was, since
		return err
	}
	a.savedAt = a.LastHello
	a.waitEpoch++
	d.endWaiters(func(w *waiter) bool { return w.client.agent == a }, true)
	return nil
}

func idSet(ids []string) map[string]bool {
	set := make(map[string]bool, len(ids))
	for _, id := range ids {
		set[id] = true
	}
	return set
}

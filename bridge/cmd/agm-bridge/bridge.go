package main

import (
	"context"
	"fmt"
	"slices"
	"time"
)

const maxMirrors = 64

type peer struct {
	socket          string
	control, sender *client
	bound           string
	agents          map[string]agent
	proxies         map[string]bool
	active          map[string]*row
}

type session struct {
	*store
	peers map[side]*peer
	next  int
}

func (r *row) close() {
	if r.conn != nil {
		closeResource(r.conn)
		r.conn = nil
	}
}

// Only the supervisor calls these clients. In particular nothing can change
// the sender binding between hello and send, or compete for an inbox lease.
func runSession(ctx context.Context, s *store, forwarded string, poll time.Duration) (bool, error) {
	b := session{store: s, peers: map[side]*peer{
		local:  {socket: s.Endpoints.LocalSocket},
		remote: {socket: forwarded},
	}}
	for _, side := range sides {
		p := b.peers[side]
		var err error
		p.control, err = dial(p.socket)
		if err != nil {
			return false, err
		}
		defer closeResource(p.control)
		if err := p.control.probe(); err != nil {
			return false, fmt.Errorf("%s probe: %w", side, err)
		}
		p.sender, err = dial(p.socket)
		if err != nil {
			return false, err
		}
		defer func() { closeResource(p.sender) }()
	}
	defer func() {
		for _, r := range s.Rows {
			r.close()
		}
	}()
	healthy := false
	for {
		if err := b.cycle(ctx); err != nil {
			return healthy, err
		}
		healthy = true
		select {
		case <-ctx.Done():
			return healthy, ctx.Err()
		case <-time.After(poll):
		}
	}
}

func (p *peer) trackProxy(name string) {
	// A real agent may have taken the name after a proxy expired.
	if a, listed := p.agents[name]; name != "" && (!listed || a.Harness == "bridge") {
		p.proxies[name] = true
	}
}

func (b *session) cycle(ctx context.Context) error {
	// Never retire anything on the strength of a partial snapshot.
	snapshot := map[side][]agent{}
	for _, side := range sides {
		if err := ctx.Err(); err != nil {
			return err
		}
		p := b.peers[side]
		list, err := p.control.list()
		if err != nil {
			return fmt.Errorf("%s list: %w", side, err)
		}
		snapshot[side] = list
		p.agents = map[string]agent{}
		p.proxies = map[string]bool{}
		p.active = map[string]*row{}
		for _, a := range list {
			p.agents[a.Name] = a
			if a.Harness == "bridge" {
				p.proxies[a.Name] = true
			}
		}
	}
	for _, r := range b.Rows {
		b.peers[r.Origin.other()].trackProxy(r.Name)
	}
	for _, side := range sides {
		if err := b.reconcile(ctx, side, snapshot[side]); err != nil {
			return fmt.Errorf("mirror %s: %w", side, err)
		}
	}
	for i := range b.Rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		r := b.Rows[(b.next+i)%len(b.Rows)]
		if time.Now().Before(r.retry) {
			continue
		}
		dst := b.peers[r.Origin.other()]
		if a, ok := dst.agents[r.Name]; !ok || *a.Pending == 0 {
			continue
		}
		if err := b.drain(ctx, r); err != nil {
			return fmt.Errorf("drain %s: %w", r.Session, err)
		}
	}
	if len(b.Rows) > 0 {
		b.next = (b.next + 1) % len(b.Rows)
	}
	return nil
}

func (b *session) reconcile(ctx context.Context, origin side, list []agent) error {
	src := b.peers[origin]
	dst := b.peers[origin.other()]
	rows := map[string]*row{}
	for _, r := range b.Rows {
		if r.Origin == origin {
			rows[r.Real] = r
		}
	}
	// list is already sorted by name, so ties are deterministic.
	slices.SortStableFunc(list, func(a, b agent) int { return rank[a.State] - rank[b.State] })
	for _, a := range list {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(src.active) == maxMirrors {
			break
		}
		if src.proxies[a.Name] {
			continue
		}
		r := rows[a.Name]
		if r == nil {
			r = b.newRow(origin, a.Name)
			b.Rows = append(b.Rows, r)
		}
		src.active[a.Name] = r
		changed := r.Retired || r.State != a.State || r.Cwd != a.Cwd
		if changed {
			r.Retired, r.State, r.Cwd = false, a.State, a.Cwd
			r.gone = false
			// The deterministic session lets a restart finish an interrupted hello.
			if err := b.save(); err != nil {
				return err
			}
		}
		proxy, listed := dst.agents[r.Name]
		offlineChanged := listed && (proxy.State == "offline") != (r.State == "offline")
		if changed || r.conn == nil || !listed || proxy.Harness != "bridge" || offlineChanged {
			if err := b.register(r, changed || offlineChanged); err != nil {
				return err
			}
		}
		dst.trackProxy(r.Name)
	}
	expired := map[*row]bool{}
	for _, r := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if src.active[r.Real] != nil {
			continue
		}
		// An own-ID follow-up can rebind the sender even after retirement.
		if dst.bound == r.Session {
			fresh, err := dial(dst.socket)
			if err != nil {
				return err
			}
			closeResource(dst.sender)
			dst.sender, dst.bound = fresh, ""
		}
		if !r.Retired {
			r.Retired = true
			r.verifyAt = time.Time{}
			r.close()
			if err := b.save(); err != nil {
				return err
			}
		}
		// Even a bridge-harness name can have changed hands. Only a failed
		// bind to the exact session proves the retired mailbox is gone.
		if r.gone {
			expired[r] = true
			continue
		}
		if !time.Now().Before(r.verifyAt) || dst.agents[r.Name].Harness != "bridge" {
			err := b.bindProxy(r)
			r.close()
			if isRPC(err, unknownAgent) {
				expired[r] = true
			} else if err != nil {
				return err
			} else {
				r.verifyAt = time.Now().Add(30 * time.Second)
			}
		}
	}
	if len(expired) > 0 {
		b.Rows = slices.DeleteFunc(b.Rows, func(r *row) bool { return expired[r] })
		return b.save()
	}
	return nil
}

func (b *session) assigned(r *row, name string) error {
	if r.Name == name {
		return nil
	}
	r.Name = name
	b.peers[r.Origin.other()].trackProxy(name)
	return b.save()
}

func (b *session) bindProxy(r *row) error {
	c, err := dial(b.peers[r.Origin.other()].socket)
	if err != nil {
		return err
	}
	// Transfer live ownership before releasing a deferred batch. A bind
	// does not refresh the TTL of an unknown proxy or change its state.
	replace := r.conn != nil
	if replace {
		defer closeResource(r.conn)
	}
	r.conn = c
	name, err := c.hello(helloParams{Session: r.Session, Live: replace && !r.Retired && r.State != "offline"})
	if err != nil {
		return err
	}
	return b.assigned(r, name)
}

func (b *session) register(r *row, changed bool) error {
	if r.conn == nil && !changed && r.State == "offline" && r.Name != "" {
		err := b.bindProxy(r)
		if !isRPC(err, unknownAgent) {
			return err
		}
		r.close()
	}
	if r.conn == nil {
		c, err := dial(b.peers[r.Origin.other()].socket)
		if err != nil {
			return err
		}
		r.conn = c
	}
	p := helloParams{Session: r.Session, Harness: "bridge", Name: r.Wish, Live: true, State: r.State, Cwd: r.Cwd}
	switch r.State {
	case "unknown":
		p.State, p.TTL = "idle", 1
	case "offline":
		p.State = ""
	}
	name, err := r.conn.hello(p)
	if err != nil {
		return err
	}
	if err := b.assigned(r, name); err != nil {
		return err
	}
	if r.State == "offline" {
		if err := r.conn.bye(); err != nil {
			return err
		}
		return b.bindProxy(r)
	}
	return nil
}

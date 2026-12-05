package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

func name(s broker.SessionInfo) string {
	if s.Name != "" {
		return s.Name
	}
	return s.ID
}

// reached is the state a session shows: what its harness reported while the daemon reaches it, else offline.
func reached(s broker.SessionInfo) string {
	if !s.Live && !s.Connected {
		return "offline"
	}
	return cmp(s.Activity, "unknown")
}

// untilMet reports whether a session is in the state waited for. "offline" is one the daemon cannot reach; "done"
// is its own claim that the work linked to its task is finished. Neither is proof about the work itself.
func untilMet(state string, s broker.SessionInfo) bool {
	if state == "done" {
		return s.Task != nil && s.Task.State == "done"
	}
	return reached(s) == state
}

// waitUntil blocks until the target shows the state asked for, looking once a second as `watch` does. It reads
// only: nothing is registered or refreshed. Ctrl+C stops it quietly; a timeout fails with code timeout.
func waitUntil(state, target string, timeout time.Duration, asJSON bool) error {
	if state != "done" && state != "offline" && !broker.ValidActivity(state) {
		return usageErr("invalid -until %q: idle, busy, waiting, unknown, offline or done", state)
	}
	if timeout <= 0 {
		return usageErr("-timeout must be positive, got %s", timeout)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	deadline := time.Now().Add(timeout) // one budget: dial, lookup and the wait
	rpcDeadline = deadline
	var last broker.SessionInfo
	finish := func(err error) error {
		if ctx.Err() != nil {
			return nil
		}
		var ne net.Error
		if !errors.As(err, &ne) || !ne.Timeout() {
			return err
		}
		var message string
		if last.ID == "" {
			message = fmt.Sprintf("%s has not come up", peer(target))
		} else {
			message = fmt.Sprintf("%s is still %s", peer(target), reached(last))
		}
		return &cliError{Code: codeTimeout, Err: fmt.Errorf("%s after %s; run it again to keep waiting", message, timeout)}
	}
	c, err := dial()
	if err != nil {
		return finish(err)
	}
	defer c.nc.Close()
	stopClose := context.AfterFunc(ctx, func() { c.nc.Close() })
	defer stopClose()
	if err := c.needCoordination(); err != nil {
		return finish(err)
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	for {
		var info broker.SessionInfo
		query := target
		pinned := state == "offline" && last.ID != ""
		if pinned {
			query = last.ID // a replacement with the same name is not the session we were waiting on
		}
		err := c.call(broker.Request{Op: "resolve", SendReq: broker.SendReq{To: query}}, &info)
		var be *broker.Error
		unknown := errors.As(err, &be) && be.Code == broker.CodeUnknownTarget
		switch {
		case err == nil && (!pinned || info.ID == query):
			last = info
		case pinned && (err == nil || unknown || be != nil && be.Code == broker.CodeAmbiguous):
			info = broker.SessionInfo{ID: last.ID, Name: last.Name, Harness: last.Harness, LastSeen: last.LastSeen}
		case last.ID == "" && unknown:
			// A session that has not registered yet is not known to be offline.
		default:
			return finish(err)
		}
		if info.ID != "" && untilMet(state, info) {
			if asJSON {
				return encodeOut(info)
			}
			return writeOut(func(w io.Writer) error {
				if state == "done" {
					_, err := fmt.Fprintf(w, "%s done · %s\n", peer(name(info)), peer(cmp(info.Task.Summary, "no summary")))
					return err
				}
				_, err := fmt.Fprintf(w, "%s %s\n", peer(name(info)), reached(info))
				return err
			})
		}
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
			return finish(os.ErrDeadlineExceeded)
		case <-tick.C:
		}
	}
}

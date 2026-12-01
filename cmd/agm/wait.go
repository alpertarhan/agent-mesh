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
	c, err := dial()
	if err != nil {
		return err
	}
	defer c.nc.Close()
	stopClose := context.AfterFunc(ctx, func() { c.nc.Close() })
	defer stopClose()
	if err := c.needCoordination(); err != nil {
		return err
	}
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	last := ""
	seen := false // resolved once: from then on, losing the target is an error and not "not up yet"
	for {
		var info broker.SessionInfo
		if err := c.call(broker.Request{Op: "resolve", SendReq: broker.SendReq{To: target}}, &info); err != nil {
			if ctx.Err() != nil {
				return nil // Ctrl+C closed the socket: a quiet stop, not a transport error
			}
			var ne net.Error
			var be *broker.Error
			switch {
			case !seen && errors.As(err, &be) && be.Code == broker.CodeUnknownTarget:
				// Not up yet: agm spawn returns before the new session says hello. Keep looking.
			case last != "" && errors.As(err, &ne) && ne.Timeout():
				return coded(codeTimeout, fmt.Errorf("%s is still %s after %s; run it again to keep waiting", peer(target), last, timeout))
			case !seen && errors.As(err, &ne) && ne.Timeout():
				return coded(codeTimeout, fmt.Errorf("%s has not come up after %s; run it again to keep waiting", peer(target), timeout))
			default:
				return err
			}
		} else {
			seen = true
			last = reached(info)
			if untilMet(state, info) {
				if asJSON {
					return encodeOut(info)
				}
				return writeOut(func(w io.Writer) error {
					if state == "done" {
						_, err := fmt.Fprintf(w, "%s done · %s\n", peer(name(info)), peer(cmp(info.Task.Summary, "no summary")))
						return err
					}
					_, err := fmt.Fprintf(w, "%s %s\n", peer(name(info)), last)
					return err
				})
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

package main

import (
	"os"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

func runHook(args []string) int {
	if len(args) == 0 {
		return 1
	}
	name, args := args[0], args[1:]
	wait := len(args) > 0 && args[0] == "--wait"
	bin, _ := os.Executable()
	// A daemon that cannot start must not stall every tool call for the whole deadline.
	dialBy, deadline := time.Now().Add(500*time.Millisecond), time.Now().Add(2*time.Second)
	var c *meshClient
	defer func() {
		if c != nil {
			_ = c.Close()
		}
	}()
	h := hookClient{out: os.Stdout, bin: bin, call: func(method string, params, result any) error {
		if c == nil {
			var err error
			if c, err = dialMesh(dialBy); err != nil {
				return err
			}
			c.deadline = deadline
		}
		if wait {
			// The waiter outlives any fixed deadline: each call gets its own, so the ack after a
			// late wake and a slow turn/start still has time.
			deadline = time.Now().Add(2 * time.Second)
			if method == "inbox" {
				deadline = time.Now().Add(hookWait + 30*time.Second)
			}
		}
		if err := c.SetDeadline(deadline); err != nil {
			return err
		}
		if p, ok := params.(helloParams); ok && p.Harness != "" {
			p.PID = harnessPID()
			if wd, err := os.Getwd(); err == nil && mesh.ValidCwd(wd) {
				p.Cwd = wd
			}
			params = p
		}
		return c.call(method, params, result)
	}}
	switch name {
	case "claude":
		return claudeHook(h, os.Stdin, os.Stderr, wait)
	case "codex":
		if wait && len(args) == 2 {
			codexWait(h, args[1], codexDeliverTurn)
		} else {
			codexHook(h, os.Stdin, func(id string) error { return detach("hook", "codex", "--wait", id) })
		}
	case "crush":
		crushHook(h, os.Stdin)
	case "droid":
		droidHook(h, os.Stdin)
	case "grok":
		grokHook(h, os.Stdin)
	case "muse":
		museHook(h, os.Stdin)
	case "zcode":
		zcodeHook(h, os.Stdin)
	case "agy":
		event := ""
		if len(args) == 1 {
			event = args[0]
		}
		agyHook(h, event, os.Stdin)
	default:
		return 1
	}
	return 0
}

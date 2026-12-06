package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

func codexHook(h hookClient, in io.Reader, start func(string) error) {
	ev := readHook(in)
	if ev.Session == "" {
		return
	}
	p := helloParams{Protocol: 3, Session: ev.Session}
	var me identity
	if ev.Event == "SessionEnd" {
		h.bye(p)
		return
	}
	switch ev.Event {
	case "SessionStart":
		p.Intro = true
		if ev.Source != "compact" {
			p.State = "idle"
		}
	case "UserPromptSubmit", "PostToolUse":
		p.Intro, p.State = true, "busy"
	case "PreToolUse":
		p.State = "busy"
	case "PermissionRequest":
		p.State = "waiting"
	case "Stop", "Interrupt":
		p.State = "idle"
	default:
		return
	}
	p.Harness, p.Name, p.PID = "codex", os.Getenv("AGM_NAME"), h.pid
	if h.call("hello", p, &me) != nil {
		return
	}
	if ev.Event == "Stop" {
		_ = start(ev.Session)
		return
	}
	if !p.Intro {
		return
	}
	text, ids := h.mail(h.intro(me, ev.Event), 8000, 0)
	h.hookContext(ev.Event, text, ids)
}

func codexWait(h hookClient, id string, deliver func(string, string) error) {
	if h.call("hello", helloParams{Protocol: 3, Session: id}, new(identity)) != nil {
		return
	}
	text, ids := h.mail("", 16_000, int(hookWait.Milliseconds()))
	if len(ids) > 0 && deliver(id, text) == nil {
		_ = h.call("ack", ackParams{IDs: ids}, nil)
	}
}

func codexInstall(home, bin string, add bool) error {
	dir := filepath.Join(home, ".codex")
	path := filepath.Join(dir, "rules", "agent-mesh.rules")

	events := []string{
		"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop", "Interrupt", "SessionEnd",
	}
	write, err := planSettings(filepath.Join(dir, "hooks.json"), add, true, func(doc jsonConfig) (bool, error) {
		return editCommandHooks(doc, "codex", bin, add, false, events)
	})
	if err != nil {
		return err
	}
	var data []byte
	if add {
		data = []byte(fmt.Sprintf(`# installed by agent-mesh
# MESH_INTEGRATION_ID=codex
prefix_rule(
    pattern = [[%q, "agm"], ["send", "ask", "reply", "inbox", "list", "whoami"]],
    decision = "allow",
    justification = "agent-mesh uses a local socket outside the sandbox",
)
`, bin))
	}
	if err := ownedFile(path, "codex\n", data); err != nil || write == nil {
		return err
	}
	return write()
}

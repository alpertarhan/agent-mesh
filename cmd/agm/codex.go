package main

import (
	"fmt"
	"io"
	"path/filepath"
)

var codexEvents = eventSpecs{
	"SessionStart": {state: "idle", mail: true}, "UserPromptSubmit": {state: "busy", mail: true},
	"PreToolUse": {state: "busy"}, "PostToolUse": {state: "busy", mail: true},
	"PermissionRequest": {state: "waiting"}, "Stop": {state: "idle"}, "Interrupt": {state: "idle"}, "SessionEnd": {},
}

func codexHook(h hookClient, in io.Reader, start func(string) error) {
	ev := readHook(in)
	me, mail, ok := h.register(ev, "codex", codexEvents)
	if !ok {
		return
	}
	if ev.Event == "Stop" {
		_ = start(ev.Session)
		return
	}
	if !mail {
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

	write, err := planSettings(filepath.Join(dir, "hooks.json"), add, true, func(doc jsonConfig) (bool, error) {
		return editEvents(doc, "hooks", "codex", bin, add, false, codexEvents)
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
	if err := ownedFile(path, "codex\n", data); err != nil {
		return err
	}
	return write()
}

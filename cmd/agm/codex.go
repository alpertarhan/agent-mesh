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
	if ev.Event == "Stop" && ev.AgentID == "" {
		_ = start(ev.Session)
		return
	}
	if !mail {
		return
	}
	intro := h.intro(me, ev.Event, false)
	text, ids := h.mail(intro, 8000-len(peerMailNote), 0)
	if intro == "" && len(ids) > 0 {
		text = peerMailNote + text
	}
	h.hookContext(ev.Event, text, ids)
}

func codexWait(h hookClient, id string, deliver func(string, string) error) {
	if h.call("hello", helloParams{Protocol: 3, Session: id}, new(identity)) != nil {
		return
	}
	text, ids := h.mail(peerMailNote, 16_000, int(hookWait.Milliseconds()))
	if len(ids) > 0 && deliver(id, text) == nil {
		_ = h.call("ack", ackParams{IDs: ids}, nil)
	}
}

func (i *installer) codexInstall(home, bin string, add bool) error {
	dir := filepath.Join(home, ".codex")
	path := filepath.Join(dir, "rules", "agent-mesh.rules")

	write, err := i.planSettings(filepath.Join(dir, "hooks.json"), add, func(doc jsonConfig) (bool, error) {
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
    pattern = [%q, ["send", "ask", "reply", "inbox", "list", "whoami"]],
    decision = "allow",
    justification = "agent-mesh uses a local socket outside the sandbox",
    match = [%q],
    not_match = [%q, %q],
)
`, bin, bin+" send peer hi", bin+" install", bin+" daemon"))
	}
	if !add { // the hooks go even when the rules file is not ours
		if err := write(); err != nil {
			return err
		}
	}
	if err := i.ownedFile(path, "codex\n", data); err != nil || !add {
		return err
	}
	return write()
}

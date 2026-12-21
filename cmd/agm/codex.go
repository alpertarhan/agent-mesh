package main

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var codexRetryDelay = 250 * time.Millisecond

var codexEvents = eventSpecs{
	"SessionStart":      {state: "idle", mail: true},
	"UserPromptSubmit":  {state: "busy", mail: true},
	"PostToolUse":       {state: "busy", mail: true},
	"PermissionRequest": {state: "waiting"},
	"Stop":              {state: "idle"},
	"Interrupt":         {state: "idle"},
	"SessionEnd":        {},
}

func codexDir(home string) string {
	return cmp.Or(os.Getenv("CODEX_HOME"), filepath.Join(home, ".codex"))
}

func codexVerbList() string {
	verbs := strings.Split(strings.Trim(meshVerbs, "()"), "|")
	quoted := make([]string, len(verbs))
	for i, v := range verbs {
		quoted[i] = strconv.Quote(v)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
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
	text, ids := h.mailWith(h.intro(me, ev.Event, false), 8000, inboxParams{})
	h.hookContext(ev.Event, text, ids)
}

func codexWait(h hookClient, id string, deliver func(string, string) error) {
	if h.call("hello", helloParams{Protocol: 3, Session: id}, new(identity)) != nil {
		return
	}
	text, ids := h.mailWith("", 16_000, inboxParams{WaitMS: int(hookWait.Milliseconds()), IdleOnly: true})
	if len(ids) == 0 {
		return
	}
	if err := deliver(id, text); err != nil {
		if !errors.Is(err, errCodexTurnStart) {
			return
		}
		time.Sleep(codexRetryDelay)
		if deliver(id, text) != nil {
			return
		}
	}
	_ = h.call("ack", ackParams{IDs: ids}, nil)
}

func (i *installer) codexInstall(home, bin string, add bool) error {
	dir := codexDir(home)
	path := filepath.Join(dir, "rules", "agent-mesh.rules")
	events := maps.Clone(codexEvents)
	// Strip legacy PreToolUse hooks installed by v1.5.1 on both upgrade and uninstall.
	events["PreToolUse"] = eventSpec{removeOnly: true}

	write, err := i.planSettings(filepath.Join(dir, "hooks.json"), add, func(doc jsonConfig) (bool, error) {
		return editEvents(doc, "hooks", "codex", bin, add, false, events)
	})
	if err != nil {
		return err
	}
	var data []byte
	if add {
		data = []byte(fmt.Sprintf(`# installed by agent-mesh
# MESH_INTEGRATION_ID=codex
prefix_rule(
    pattern = [%q, %s],
    decision = "allow",
    justification = "agent-mesh uses a local socket outside the sandbox",
    match = [[%q, "send", "peer", "hi"]],
    not_match = [[%q, "install"], [%q, "daemon"]],
)
`, bin, codexVerbList(), bin, bin, bin))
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

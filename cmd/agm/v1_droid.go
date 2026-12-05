package main

import (
	stdcmp "cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var droidEvents = []string{"SessionStart", "UserPromptSubmit", "Stop", "Notification", "SessionEnd"}

func droidHook(h v1Hook, in io.Reader) {
	var ev struct {
		Session string `json:"session_id"`
		Event   string `json:"hook_event_name"`
		Source  string `json:"source"`
		Notice  string `json:"notification_type"`
	}
	if json.NewDecoder(in).Decode(&ev) != nil {
		return
	}
	// Droid also exports the id to the hook's environment, never to ordinary tool shells.
	p := v1Hello{Protocol: 3, Session: stdcmp.Or(ev.Session, os.Getenv("session_id"))}
	if p.Session == "" {
		return
	}
	switch ev.Event {
	case "SessionEnd":
		if h.call("hello", p, new(v1Identity)) == nil {
			_ = h.call("bye", nil, nil)
		}
		return
	case "SessionStart":
		if ev.Source != "compact" { // compaction can finish mid-turn
			p.State = "idle"
		}
	case "UserPromptSubmit":
		p.State = "busy"
	case "Stop":
		p.State = "idle"
	case "Notification":
		switch ev.Notice {
		case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input":
			p.State = "waiting"
		case "idle_prompt":
			p.State = "idle"
		}
	default:
		return
	}
	p.Harness, p.Name, p.PID = "droid", os.Getenv("AGM_NAME"), h.pid
	// Only these two events accept additionalContext; the others must not take mail.
	p.Intro = ev.Event == "SessionStart" || ev.Event == "UserPromptSubmit"
	var me v1Identity
	if h.call("hello", p, &me) != nil || !p.Intro {
		return
	}
	var intro string
	if me.Intro || ev.Event == "SessionStart" {
		intro = v1Intro(me.Name, h.bin)
	}
	text, ids := h.mail(intro, 16_000, 0)
	h.hookContext(ev.Event, text, ids)
}

// droidInstall edits ~/.factory/hooks.json, whose events sit at the root. A root event replaces
// the same event in settings.json, and an empty array clears it.
func droidInstall(home, bin string, add bool) error {
	dir := filepath.Join(home, ".factory")
	return v1EditSettings(filepath.Join(dir, "hooks.json"), add, true, func(doc v1JSON) (bool, error) {
		for _, event := range droidEvents {
			if string(doc[event]) == "null" {
				return false, fmt.Errorf("%s must be an array of matcher groups", event)
			}
		}
		if add {
			if err := droidRefuseShadow(filepath.Join(dir, "settings.json"), doc); err != nil {
				return false, err
			}
		}
		return v1EditEvents(doc, "droid", bin, add, false, droidEvents)
	})
}

func droidRefuseShadow(path string, doc v1JSON) error {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	var settings struct{ Hooks map[string][]json.RawMessage }
	if err == nil {
		err = json.Unmarshal(data, &settings)
	}
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var names []string
	for _, event := range droidEvents {
		if _, ok := doc[event]; !ok && len(settings.Hooks[event]) > 0 {
			names = append(names, event)
		}
	}
	if len(names) > 0 {
		return fmt.Errorf("%s already defines hooks for %s; root hooks would disable them: move them into hooks.json or remove them", path, strings.Join(names, ", "))
	}
	return nil
}

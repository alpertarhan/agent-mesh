package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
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
	if ev.Session == "" {
		return
	}
	p := v1Hello{Protocol: 3, Session: ev.Session}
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
		path := filepath.Join(dir, "settings.json")
		data, err := os.ReadFile(path)
		var settings struct{ Hooks map[string][]json.RawMessage }
		if err == nil {
			err = json.Unmarshal(data, &settings)
		}
		if err != nil && !os.IsNotExist(err) {
			return false, fmt.Errorf("%s: %w", path, err)
		}
		var cleared []string
		for _, event := range droidEvents {
			if string(doc[event]) == "null" {
				return false, fmt.Errorf("%s must be an array of matcher groups", event)
			}
			if len(settings.Hooks[event]) == 0 {
				continue
			}
			if _, present := doc[event]; present {
				cleared = append(cleared, event)
			} else if add {
				return false, fmt.Errorf("%s already defines %s; move those handlers into hooks.json before installing", path, event)
			}
		}
		changed, err := v1EditEvents(doc, "droid", bin, add, false, droidEvents)
		if changed && !add {
			for _, event := range cleared {
				if _, present := doc[event]; !present {
					doc[event] = json.RawMessage("[]")
				}
			}
		}
		return changed, err
	})
}

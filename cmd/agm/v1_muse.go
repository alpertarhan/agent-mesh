package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

func museHook(h v1Hook, in io.Reader) {
	var ev struct {
		Session string `json:"session_id"`
		Event   string `json:"hook_event_name"`
		Source  string `json:"source"`
	}
	if json.NewDecoder(in).Decode(&ev) != nil || ev.Session == "" {
		return
	}
	p := v1Hello{Protocol: 3, Session: ev.Session}
	var me v1Identity
	switch ev.Event {
	case "SessionEnd":
		if h.call("hello", p, &me) == nil {
			_ = h.call("bye", nil, nil)
		}
		return
	case "SessionStart":
		p.Intro = true
		if ev.Source != "compact" {
			p.State = "idle"
		}
	case "UserPromptSubmit":
		p.Intro, p.State, p.TTL = true, "busy", 30 // cancelling a turn sends no Stop
	case "Stop":
		p.State = "idle"
	default:
		return
	}
	p.Harness, p.Name, p.PID = "muse", os.Getenv("AGM_NAME"), h.pid
	if h.call("hello", p, &me) != nil || !p.Intro {
		return // Muse only accepts plain output at start or prompt, not at Stop.
	}
	var intro string
	if me.Intro || ev.Event == "SessionStart" { // compact, clear or resume may have dropped the intro
		intro = v1Intro(me.Name, h.bin)
	}
	text, ids := h.mail(intro, 16_000, 0)
	if n, err := io.WriteString(h.out, text); err == nil && n == len(text) && len(ids) > 0 {
		_ = h.call("ack", v1Ack{IDs: ids}, nil)
	}
}

func museInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".config", "muse", "settings.json")
	return v1EditSettings(path, add, false, func(doc v1JSON) (bool, error) {
		if add && len(doc["schema_version"]) == 0 {
			return false, errors.New("start Muse before installing: settings.json is missing schema_version")
		}
		return v1EditCommandHooks(doc, "muse", bin, add, false, []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"})
	})
}

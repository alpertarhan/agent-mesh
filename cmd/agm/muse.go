package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

func museHook(h hookClient, in io.Reader) {
	ev := readHook(in)
	if ev.Session == "" {
		return
	}
	p := helloParams{Protocol: 3, Session: ev.Session}
	var me identity
	switch ev.Event {
	case "SessionEnd":
		h.bye(p)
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
	text, ids := h.mail(h.intro(me, ev.Event), 16_000, 0)
	if n, err := io.WriteString(h.out, text); err == nil && n == len(text) && len(ids) > 0 {
		_ = h.call("ack", ackParams{IDs: ids}, nil)
	}
}

func museInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".config", "muse", "settings.json")
	return editSettings(path, add, false, func(doc jsonConfig) (bool, error) {
		if add && len(doc["schema_version"]) == 0 {
			return false, errors.New("start Muse before installing: settings.json is missing schema_version")
		}
		return editCommandHooks(doc, "muse", bin, add, false, []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"})
	})
}

package main

import (
	"errors"
	"io"
	"path/filepath"
)

var museEvents = eventSpecs{
	"SessionStart":      {state: "idle", mail: true},
	"UserPromptSubmit":  {state: "busy", mail: true, ttl: 180}, // cancelling a turn sends no sync Stop
	"PostToolBatch":     {state: "busy", mail: true, ttl: 180},
	"PermissionRequest": {state: "waiting"},
	"StopFailure":       {state: "idle"},
	"Stop":              {state: "idle"},
	"SessionEnd":        {},
}

func museHook(h hookClient, in io.Reader) {
	ev := readHook(in)
	me, mail, ok := h.register(ev, "muse", museEvents)
	if !ok || !mail {
		return
	}
	// Muse 1.5+ wakes quiet background commands every 5 min with no opt-out, so wake is false.
	// PostToolBatch silently ignores plain text stdout; JSON additionalContext works on all three.
	text, ids := h.mailWith(h.intro(me, ev.Event, false), 16_000, inboxParams{})
	h.hookContext(ev.Event, text, ids)
}

func (i *installer) museInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".config", "muse", "settings.json")
	return i.editSettings(path, add, func(doc jsonConfig) (bool, error) {
		if add && len(doc["schema_version"]) == 0 {
			return false, errors.New("start Muse before installing: settings.json is missing schema_version")
		}
		return editEvents(doc, "hooks", "muse", bin, add, false, museEvents)
	})
}

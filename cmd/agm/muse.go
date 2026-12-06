package main

import (
	"errors"
	"io"
	"path/filepath"
)

var museEvents = eventSpecs{
	"SessionStart":     {state: "idle", mail: true},
	"UserPromptSubmit": {state: "busy", mail: true, ttl: 30}, // cancelling a turn sends no Stop
	"Stop":             {state: "idle"}, "SessionEnd": {},
}

func museHook(h hookClient, in io.Reader) {
	ev := readHook(in)
	me, mail, ok := h.register(ev, "muse", museEvents)
	if !ok || !mail {
		return
	}
	text, ids := h.mail(h.intro(me, ev.Event), 16_000, 0)
	if n, err := io.WriteString(h.out, text); err == nil && n == len(text) && len(ids) > 0 {
		_ = h.call("ack", ackParams{IDs: ids}, nil)
	}
}

func (i *installer) museInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".config", "muse", "settings.json")
	return i.editSettings(path, add, false, func(doc jsonConfig) (bool, error) {
		if add && len(doc["schema_version"]) == 0 {
			return false, errors.New("start Muse before installing: settings.json is missing schema_version")
		}
		return editEvents(doc, "hooks", "muse", bin, add, false, museEvents)
	})
}

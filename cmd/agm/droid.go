package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

var droidEvents = eventSpecs{
	"SessionStart": {state: "idle", mail: true}, "UserPromptSubmit": {state: "busy", mail: true, title: true},
	"Stop": {state: "idle"}, "Notification": {}, "SessionEnd": {},
}

func droidHook(h hookClient, in io.Reader) {
	ev := readHook(in)
	if ev.Caller != "" {
		return // a Task subagent: not an agent of its own
	}
	if (ev.Event == "Stop" || ev.Event == "Notification") && h.call("hello", helloParams{Protocol: 3, Session: ev.Session}, new(identity)) != nil {
		return // only a subagent's SessionStart marks it, so its later hooks find no agent
	}
	me, mail, ok := h.register(ev, "droid", droidEvents)
	if !ok || !mail {
		return
	}
	text, ids := h.mailWith(h.intro(me, ev.Event, false), 16_000, inboxParams{})
	h.hookContext(ev.Event, text, ids)
}

// droidInstall edits ~/.factory/hooks.json, whose events sit at the root. A root event replaces
// the same event in settings.json, and an empty array clears it.
func (i *installer) droidInstall(home, bin string, add bool) error {
	dir := filepath.Join(home, ".factory")
	return i.editSettings(filepath.Join(dir, "hooks.json"), add, func(doc jsonConfig) (bool, error) {
		path := filepath.Join(dir, "settings.json")
		data, err := os.ReadFile(path)
		var settings struct{ Hooks map[string][]json.RawMessage }
		if err == nil {
			err = json.Unmarshal(data, &settings)
		}
		if err != nil && add && !os.IsNotExist(err) { // uninstall needs only hooks.json
			return false, fmt.Errorf("%s: %w", path, err)
		}
		var cleared []string
		for _, event := range droidEvents.names() {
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
		changed, err := editEvents(doc, "", "droid", bin, add, false, droidEvents)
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

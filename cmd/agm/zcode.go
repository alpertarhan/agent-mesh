package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
)

var zcodeEvents = eventSpecs{
	"SessionStart":       {state: "idle", intro: true},
	"UserPromptSubmit":   {state: "busy", mail: true, ttl: 300},
	"PreToolUse":         {matcher: "Bash"},
	"PermissionRequest":  {state: "waiting"},
	"PostToolUse":        {state: "busy", mail: true, ttl: 300},
	"PostToolUseFailure": {state: "busy", mail: true, ttl: 300},
	"Stop":               {state: "idle"},
}

func zcodeHook(h hookClient, in io.Reader) {
	ev := readHook(in)
	if ev.Session == "" || strings.HasPrefix(ev.Session, "subagent_") || ev.AgentID != "" {
		return
	}
	if ev.Event == "PreToolUse" {
		if ev.Tool == "Bash" && ev.isMeshCommand(h.bin) {
			_ = writeText(h.out, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}`+"\n")
		}
		return
	}
	me, mail, ok := h.register(ev, "zcode", zcodeEvents)
	if !ok {
		return
	}
	if ev.Event == "SessionStart" {
		// SessionStart stages additionalContext until Turn 1; keep mail queued to avoid losing it.
		h.hookContext(ev.Event, h.intro(me, ev.Event, true), nil)
		return
	}
	if !mail {
		return
	}
	text, ids := h.mailWith(h.intro(me, ev.Event, true), 8000, inboxParams{})
	h.hookContext(ev.Event, text, ids)
}

func (i *installer) zcodeInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".zcode", "cli", "config.json")
	return i.editSettings(path, add, func(doc jsonConfig) (bool, error) {
		hooks, err := objectField(doc, "hooks")
		if err != nil {
			return false, fmt.Errorf("hooks: %w", err)
		}
		var enabled *bool
		if err := readField(hooks, "enabled", &enabled); err != nil {
			return false, fmt.Errorf("hooks.enabled: %w", err)
		}
		if add && enabled != nil && !*enabled {
			return false, errors.New("hooks.enabled is false in ZCode config; enable hooks before installing")
		}
		events, err := objectField(hooks, "events")
		if err != nil {
			return false, fmt.Errorf("hooks.events: %w", err)
		}
		changed := false
		for _, event := range zcodeEvents.names() {
			var groups []jsonConfig
			if err := readField(events, event, &groups); err != nil {
				return false, fmt.Errorf("hooks.events.%s: %w", event, err)
			}
			kept := groups[:0]
			had := false
			for _, g := range groups {
				var list []json.RawMessage
				if err := json.Unmarshal(g["hooks"], &list); err != nil {
					return false, fmt.Errorf("hooks.events.%s: %w", event, err)
				}
				n := len(list)
				list = slices.DeleteFunc(list, func(raw json.RawMessage) bool {
					return zcodeOurHandler(raw, bin)
				})
				if n != len(list) {
					had = true
					if len(list) == 0 {
						continue
					}
					setField(g, "hooks", list, false)
				}
				kept = append(kept, g)
			}
			if add {
				// ZCode runs type:"process" directly via argv (shell:false), so command is the raw binary path.
				handler := map[string]any{
					"type":      "process",
					"command":   bin,
					"args":      []string{"hook", "zcode"},
					"timeoutMs": 30_000,
				}
				list, _ := json.Marshal([]map[string]any{handler})
				group := jsonConfig{"hooks": list}
				setField(group, "matcher", zcodeEvents[event].matcher, zcodeEvents[event].matcher == "")
				kept = append(kept, group)
			}
			if add || had {
				changed = true
				setField(events, event, kept, len(kept) == 0)
			}
		}
		if add && enabled == nil {
			setField(hooks, "enabled", true, false)
			changed = true
		}
		if changed {
			setField(hooks, "events", events, len(events) == 0)
			// Uninstall intentionally keeps hooks.enabled: true so plugin-only hook users are unaffected.
			setField(doc, "hooks", hooks, len(hooks) == 0)
		}
		return changed, nil
	})
}

func zcodeOurHandler(raw json.RawMessage, bin string) bool {
	var h struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	}
	if json.Unmarshal(raw, &h) != nil {
		return false
	}
	return h.Type == "process" && h.Command != "" && ourBinary(h.Command, bin) && slices.Equal(h.Args, []string{"hook", "zcode"})
}

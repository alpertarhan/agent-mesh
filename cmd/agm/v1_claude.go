package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const claudeWait = 55 * time.Minute

func claudeHook(h v1Hook, in io.Reader, errOut io.Writer, wait bool) int {
	if os.Getenv("GROK_HOOK_NAME") != "" || os.Getenv("GROK_HOOK_EVENT") != "" {
		return 0 // Grok also dispatches Claude settings hooks, but discards their output.
	}
	var ev struct {
		Session string `json:"session_id"`
		Event   string `json:"hook_event_name"`
		Source  string `json:"source"`
		Notice  string `json:"notification_type"`
	}
	if json.NewDecoder(in).Decode(&ev) != nil || ev.Session == "" {
		return 0
	}
	p := v1Hello{Protocol: 3, Session: ev.Session}
	var me v1Identity
	if ev.Event == "SessionEnd" {
		if h.call("hello", p, &me) == nil {
			_ = h.call("bye", nil, nil)
		}
		return 0
	}
	switch ev.Event {
	case "SessionStart":
		if ev.Source != "compact" {
			p.State = "idle"
		}
	case "UserPromptSubmit", "PreToolUse", "PostToolUse":
		p.State = "busy"
	case "PermissionRequest":
		p.State = "waiting"
	case "Notification":
		switch ev.Notice {
		case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input":
			p.State = "waiting"
		case "idle_prompt":
			p.State = "idle"
		}
	case "Stop":
		p.State = "idle"
	}
	p.Harness, p.Name, p.PID = "claude", os.Getenv("AGM_NAME"), h.pid
	p.Intro = ev.Event == "SessionStart" || ev.Event == "UserPromptSubmit" || ev.Event == "PostToolUse"
	if h.call("hello", p, &me) != nil {
		return 0
	}
	if wait && ev.Event == "Stop" {
		text, ids := h.mail("", 8000, int(claudeWait.Milliseconds()))
		if len(ids) == 0 {
			return 0
		}
		if n, err := io.WriteString(errOut, text); err == nil && n == len(text) {
			_ = h.call("ack", v1Ack{IDs: ids}, nil)
			return 2 // asyncRewake gives Claude stderr only for exit 2.
		}
		return 0
	}
	if !p.Intro {
		return 0
	}
	var intro string
	if me.Intro || ev.Event == "SessionStart" {
		intro = v1Intro(me.Name, h.bin)
	}
	text, ids := h.mail(intro, 8000, 0)
	if text != "" {
		payload := map[string]any{"hookSpecificOutput": map[string]string{
			"hookEventName": ev.Event, "additionalContext": text,
		}}
		enc := json.NewEncoder(h.out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(payload); err == nil && len(ids) > 0 {
			_ = h.call("ack", v1Ack{IDs: ids}, nil)
		}
	}
	return 0
}

func claudeInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".claude", "settings.json")
	events := []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Notification", "Stop", "SessionEnd"}
	return v1EditSettings(path, add, true, func(doc v1JSON) (bool, error) {
		changed, err := v1EditCommandHooks(doc, "claude", bin, add, true, events)
		if err != nil {
			return false, err
		}
		perms := v1JSON{}
		if raw := doc["permissions"]; raw != nil {
			if err := json.Unmarshal(raw, &perms); err != nil {
				return false, err
			}
			if perms == nil {
				perms = v1JSON{}
			}
		}
		var allow []json.RawMessage
		if raw := perms["allow"]; raw != nil {
			if err := json.Unmarshal(raw, &allow); err != nil {
				return false, err
			}
		}
		n := len(allow)
		allow = slices.DeleteFunc(allow, func(raw json.RawMessage) bool {
			var rule string
			return json.Unmarshal(raw, &rule) == nil && claudeOurRule(rule, bin)
		})
		if add {
			for _, exe := range slices.Compact([]string{bin, "agm"}) {
				for _, word := range []string{"send *", "ask *", "reply *", "inbox", "list", "whoami"} {
					raw, _ := json.Marshal("Bash(" + exe + " " + word + ")")
					allow = append(allow, raw)
				}
			}
		}
		if add || n != len(allow) {
			changed = true
			if len(allow) == 0 {
				delete(perms, "allow")
			} else {
				perms["allow"], _ = json.Marshal(allow)
			}
			if len(perms) == 0 {
				delete(doc, "permissions")
			} else {
				doc["permissions"], _ = json.Marshal(perms)
			}
		}
		return changed, nil
	})
}

func claudeOurRule(rule, bin string) bool {
	if !strings.HasPrefix(rule, "Bash(") || !strings.HasSuffix(rule, ")") {
		return false
	}
	exe, cmd, _ := strings.Cut(rule[5:len(rule)-1], " ")
	if path, broad := strings.CutSuffix(exe, ":*"); broad && cmd == "" {
		return v1OurBinary(path, bin)
	}
	if !v1OurBinary(exe, bin) {
		return false
	}
	verb, suffix, _ := strings.Cut(cmd, " ")
	if suffix != "" && suffix != "*" {
		return false
	}
	switch verb {
	case "*", "send", "ask", "reply", "inbox", "list", "whoami", "ack", "history", "show", "inspect", "task", "wait", "watch", "resolve":
		return true
	}
	return false
}

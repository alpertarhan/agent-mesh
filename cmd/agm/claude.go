package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

func claudeHook(h hookClient, in io.Reader, errOut io.Writer, wait bool) int {
	if os.Getenv("GROK_HOOK_NAME") != "" || os.Getenv("GROK_HOOK_EVENT") != "" {
		return 0 // Grok also dispatches Claude settings hooks, but discards their output.
	}
	ev := readHook(in)
	if ev.Session == "" {
		return 0
	}
	p := helloParams{Protocol: 3, Session: ev.Session}
	var me identity
	if ev.Event == "SessionEnd" {
		h.bye(p)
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
		text, ids := h.mail("", 8000, int(hookWait.Milliseconds()))
		if len(ids) == 0 {
			return 0
		}
		if n, err := io.WriteString(errOut, text); err == nil && n == len(text) {
			_ = h.call("ack", ackParams{IDs: ids}, nil)
			return 2 // asyncRewake gives Claude stderr only for exit 2.
		}
		return 0
	}
	if !p.Intro {
		return 0
	}
	text, ids := h.mail(h.intro(me, ev.Event), 8000, 0)
	h.hookContext(ev.Event, text, ids)
	return 0
}

func claudeInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".claude", "settings.json")
	events := []string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Notification", "Stop", "SessionEnd"}
	return editSettings(path, add, true, func(doc jsonConfig) (bool, error) {
		changed, err := editCommandHooks(doc, "claude", bin, add, true, events)
		if err != nil {
			return false, err
		}
		var perms jsonConfig
		if err := readField(doc, "permissions", &perms); err != nil {
			return false, err
		}
		if perms == nil {
			perms = jsonConfig{}
		}
		var allow []json.RawMessage
		if err := readField(perms, "allow", &allow); err != nil {
			return false, err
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
			setField(perms, "allow", allow, len(allow) == 0)
			setField(doc, "permissions", perms, len(perms) == 0)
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
		return ourBinary(path, bin)
	}
	if !ourBinary(exe, bin) {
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

package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

var claudeEvents = eventSpecs{
	"SessionStart": {state: "idle", mail: true}, "UserPromptSubmit": {state: "busy", mail: true},
	"PreToolUse": {state: "busy"}, "PostToolUse": {state: "busy", mail: true},
	"PermissionRequest": {state: "waiting"}, "Notification": {}, "Stop": {state: "idle"}, "SessionEnd": {}, "": {},
}

func claudeHook(h hookClient, in io.Reader, errOut io.Writer, wait bool) int {
	if os.Getenv("GROK_HOOK_NAME") != "" || os.Getenv("GROK_HOOK_EVENT") != "" {
		return 0 // Grok also dispatches Claude settings hooks, but discards their output.
	}
	ev := readHook(in)
	me, mail, ok := h.register(ev, "claude", claudeEvents)
	if !ok {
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
	if !mail {
		return 0
	}
	text, ids := h.mail(h.intro(me, ev.Event), 8000, 0)
	h.hookContext(ev.Event, text, ids)
	return 0
}

func claudeInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".claude", "settings.json")
	return editSettings(path, add, true, func(doc jsonConfig) (bool, error) {
		changed, err := editEvents(doc, "hooks", "claude", bin, add, true, claudeEvents)
		if err != nil {
			return false, err
		}
		var rules []string
		for _, exe := range slices.Compact([]string{bin, "agm"}) {
			for _, word := range []string{"send *", "ask *", "reply *", "inbox", "list", "whoami"} {
				rules = append(rules, "Bash("+exe+" "+word+")")
			}
		}
		edited, err := editList(doc, "permissions", "allow", add, func(rule string) bool {
			return claudeOurRule(rule, bin)
		}, rules...)
		return changed || edited, err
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

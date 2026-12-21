package main

import (
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

var claudeEvents = eventSpecs{
	"SessionStart": {state: "idle", mail: true, title: true}, "UserPromptSubmit": {state: "busy", mail: true, title: true},
	"PreToolUse":  {matcher: "Bash"},
	"PostToolUse": {state: "busy", mail: true}, "PostToolBatch": {state: "busy", mail: true},
	"PermissionRequest": {state: "waiting"}, "Notification": {},
	"Stop": {state: "idle"}, "StopFailure": {state: "idle"}, "Interrupt": {state: "idle"}, "SessionEnd": {},
}

func claudeAtLeast(v []int, major, minor, patch int) bool {
	return len(v) > 0 && slices.Compare(v, []int{major, minor, patch}) >= 0
}

func claudeHook(h hookClient, in io.Reader, errOut io.Writer, wait bool) int {
	if os.Getenv("GROK_HOOK_NAME") != "" || os.Getenv("GROK_HOOK_EVENT") != "" {
		return 0 // Grok also dispatches Claude settings hooks, but discards their output.
	}
	ev := readHook(in)
	if ev.Event == "PreToolUse" {
		if ev.Session != "" && ev.Tool == "Bash" && ev.isMeshCommand(h.bin) {
			_ = writeText(h.out, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}`+"\n")
		}
		return 0
	}
	if wait && ev.Event == "Stop" {
		// The sync Stop reports idle. A late waiter must not undo SessionEnd.
		p := helloParams{Protocol: 3, Session: ev.Session}
		if ev.Session == "" || ev.AgentID != "" || h.call("hello", p, new(identity)) != nil {
			return 0
		}
		text, ids := h.mailWith("", 8000, inboxParams{WaitMS: int(hookWait.Milliseconds()), IdleOnly: true})
		if len(ids) == 0 {
			return 0
		}
		if writeText(errOut, text) == nil {
			_ = h.call("ack", ackParams{IDs: ids}, nil)
			return 2 // asyncRewake gives Claude stderr only for exit 2.
		}
		return 0
	}
	me, mail, ok := h.register(ev, "claude", claudeEvents)
	if !ok || !mail {
		return 0
	}
	text, ids := h.mailWith(h.intro(me, ev.Event, false), 8000, inboxParams{})
	h.hookContext(ev.Event, text, ids)
	return 0
}

// An unknown version keeps the old hooks: older Claude versions can reject
// all of settings.json for a single unknown event.
func claudeVersion() []int {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "--version")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	version, _, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	parts := strings.Split(version, ".")
	var v [3]int
	if len(parts) != len(v) {
		return nil
	}
	for i, part := range parts {
		v[i], err = strconv.Atoi(part)
		if err != nil || v[i] < 0 {
			return nil
		}
	}
	return v[:]
}

func claudeEventsFor(goos, bin string, v []int, add bool) (eventSpecs, bool) {
	events := maps.Clone(claudeEvents)
	if goos == "windows" { // PreToolUse only pre-approves agm commands, which Windows does not do; strip any Unix-synced one
		events["PreToolUse"] = eventSpec{removeOnly: true}
	}
	stopWait := !add // uninstall always strips any existing --wait handler
	if add {
		stopWait = claudeAtLeast(v, 2, 1, 69)
		if !claudeAtLeast(v, 2, 1, 78) {
			events["StopFailure"] = eventSpec{removeOnly: true}
		}
		if goos != "windows" && claudeAtLeast(v, 2, 1, 85) {
			pre := events["PreToolUse"]
			pre.ifCond = fmt.Sprintf("Bash(%s *)", agmCommand(bin))
			events["PreToolUse"] = pre
		}
		if !claudeAtLeast(v, 2, 1, 118) {
			events["PostToolBatch"] = eventSpec{removeOnly: true}
		} else {
			events["PostToolUse"] = eventSpec{removeOnly: true}
		}
		if !claudeAtLeast(v, 2, 1, 335) {
			events["Interrupt"] = eventSpec{removeOnly: true}
		}
	}
	return events, stopWait
}

func (i *installer) claudeInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".claude", "settings.json")
	var v []int
	if add {
		v = claudeVersion()
	}
	events, stopWait := claudeEventsFor(runtime.GOOS, bin, v, add)
	var removed []string
	err := i.editSettings(path, add, func(doc jsonConfig) (bool, error) {
		stripped := false
		if add && !stopWait {
			var err error
			stripped, err = editEvents(doc, "hooks", "claude", bin, false, true, eventSpecs{"Stop": {}})
			if err != nil {
				return false, err
			}
		}
		changed, err := editEvents(doc, "hooks", "claude", bin, add, stopWait, events)
		if err != nil {
			return false, err
		}
		edited, err := editList(doc, "permissions", "allow", false, func(rule string) bool {
			if !claudeOurRule(rule, bin) {
				return false
			}
			removed = append(removed, rule)
			return true
		}, "")
		return stripped || changed || edited, err
	})
	if err == nil {
		for _, rule := range removed {
			fmt.Fprintf(os.Stderr, "agm: removed Claude allow rule %q\n", rule)
		}
	}
	return err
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
	return slices.Contains([]string{"*", "send", "ask", "reply", "inbox", "list", "whoami", "ack", "history", "show", "inspect", "task", "wait", "watch", "resolve"}, verb)
}

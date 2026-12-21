package main

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	agyAtom    = "[-A-Za-z0-9_./:=,+@%^!~]+" + meshQuoted
	agyBusyTTL = 300
)

// agyOldQuoted is meshQuoted as rules up to 1.0.2 wrote it; fish could escape its single quotes.
const agyOldQuoted = `|'[^']*'|"[^"$` + "`" + `\\]*"`

type agySystemMessage struct {
	SystemMessage string `json:"systemMessage"`
}

type agyStep struct {
	SystemMessage agySystemMessage `json:"systemMessage"`
}

func agySystemStep(text string) agyStep {
	return agyStep{SystemMessage: agySystemMessage{SystemMessage: text}}
}

func agyHook(h hookClient, event string, in io.Reader) {
	var ev struct {
		Session    string `json:"conversationId"`
		Root       string `json:"rootConversationId"`
		Reason     string `json:"terminationReason"`
		Continuing bool   `json:"continuationActive"`
		FullyIdle  *bool  `json:"fullyIdle"`
	}
	start, pre, stop := event == "SessionStart", event == "PreInvocation", event == "Stop"
	var noop any = map[string]any{}
	if stop {
		noop = map[string]string{"decision": "allow"}
	}
	if (!start && !pre && !stop) || json.NewDecoder(in).Decode(&ev) != nil ||
		ev.Session == "" || (ev.Root != "" && ev.Root != ev.Session) {
		_ = encodeJSON(h.out, noop, "")
		return
	}
	p := helloParams{
		Protocol: 3,
		Session:  ev.Session,
		Harness:  "agy",
		Name:     os.Getenv("AGM_NAME"),
		State:    "idle", // Stop: a running waiter keeps fullyIdle false, but the agent waits
		Intro:    !stop,
	}
	if pre {
		p.State, p.TTL = "busy", agyBusyTTL
	}
	var me identity
	if h.call("hello", p, &me) != nil {
		_ = encodeJSON(h.out, noop, "")
		return
	}
	if start {
		resp := noop
		if me.Intro {
			resp = map[string]any{"injectSteps": []agyStep{agySystemStep(introText(me.Name, h.bin, true))}}
		}
		_ = encodeJSON(h.out, resp, "")
		return
	}
	idle := ev.FullyIdle == nil || *ev.FullyIdle // false while background tasks run
	// Mail is taken only at a genuine completion: not a cancel, an error, a limit or our own continuation.
	genuine := !ev.Continuing && (ev.Reason == "" || ev.Reason == "NO_TOOL_CALL") && idle
	if stop && !genuine {
		_ = encodeJSON(h.out, noop, "")
		return
	}
	var steps []agyStep
	note := peerMailNote
	if !stop && me.Intro {
		steps = append(steps, agySystemStep(introText(me.Name, h.bin, true)))
		note = ""
	}
	text, ids := h.mail(note, 16_000, 0)
	resp := noop
	switch {
	case len(ids) > 0 && stop:
		resp = map[string]string{"decision": "continue", "reason": text}
	case len(ids) > 0:
		steps = append(steps, agySystemStep(text))
	}
	if len(steps) > 0 {
		resp = map[string]any{"injectSteps": steps}
	}
	if encodeJSON(h.out, resp, "") != nil || len(ids) == 0 {
		return
	}
	_ = h.call("ack", ackParams{IDs: ids}, nil)
	if stop { // continuing keeps the turn active
		p.State, p.Intro, p.TTL = "busy", false, agyBusyTTL
		_ = h.call("hello", p, new(identity))
	}
}

type agyHandler struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
	Type    string `json:"type"`
}

type agyHookSet struct {
	Enabled       *bool         `json:"enabled,omitempty"`
	SessionStart  [1]agyHandler `json:"SessionStart"`
	PreInvocation [1]agyHandler `json:"PreInvocation"`
	Stop          [1]agyHandler `json:"Stop"`
}

func agyHooks(bin string) agyHookSet {
	handler := func(event string) [1]agyHandler {
		return [1]agyHandler{{Command: bin + " hook agy " + event, Timeout: 10, Type: "command"}}
	}
	return agyHookSet{
		SessionStart:  handler("SessionStart"),
		PreInvocation: handler("PreInvocation"),
		Stop:          handler("Stop"),
	}
}

func agyOwnedHooks(raw json.RawMessage) (string, *bool, bool) {
	var cur agyHookSet
	if jsonv2.Unmarshal(raw, &cur, jsonv2.RejectUnknownMembers(true)) == nil {
		old, _, _ := strings.Cut(cur.Stop[0].Command, " ")
		enabled := cur.Enabled
		cur.Enabled = nil
		if checkBin(old) == nil && cur == agyHooks(old) {
			return old, enabled, true
		}
	}
	var legacy struct {
		Enabled       *bool         `json:"enabled,omitempty"`
		PreInvocation [1]agyHandler `json:"PreInvocation"`
		Stop          [1]agyHandler `json:"Stop"`
	}
	if jsonv2.Unmarshal(raw, &legacy, jsonv2.RejectUnknownMembers(true)) == nil {
		old, _, _ := strings.Cut(legacy.Stop[0].Command, " ")
		want := agyHooks(old)
		if checkBin(old) == nil && legacy.PreInvocation == want.PreInvocation && legacy.Stop == want.Stop {
			return old, legacy.Enabled, true
		}
	}
	return "", nil, false
}

func (i *installer) agyInstall(home, bin string, add bool) error {
	// Settings are shared across conversations; only a hook can check a literal -as.
	rule := func(path string) string { return "command(regex:" + meshCommandPattern(path, "") + ")" }
	var missingRule string
	hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
	writeHooks, err := i.planSettings(hooks, add, func(doc jsonConfig) (bool, error) {
		raw, had := doc["agent-mesh"]
		var enabled *bool
		if had {
			old, prevEnabled, ok := agyOwnedHooks(raw)
			if !ok {
				return false, fmt.Errorf("%s: agent-mesh contains unrecognized hooks; left unchanged", hooks)
			}
			enabled = prevEnabled
			if !ourBinary(old, bin) {
				missingRule = rule(old)
			}
		}
		next := agyHooks(bin)
		next.Enabled = enabled
		setField(doc, "agent-mesh", next, !add)
		return add || had, nil
	})
	if err != nil {
		return err
	}
	settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	writeSettings, err := i.planSettings(settings, add, func(doc jsonConfig) (bool, error) {
		return editList(doc, "permissions", "allow", add, func(existing string) bool {
			if existing == missingRule {
				missingRule = ""
			}
			return agyOurRule(existing)
		}, rule(bin))
	})
	if err != nil {
		return err
	}
	if missingRule != "" {
		return fmt.Errorf("%s: agent-mesh hooks have no matching rule in %s; left unchanged", hooks, settings)
	}
	if err := writeHooks(); err != nil {
		return err
	}
	return writeSettings()
}

// Generated rules share both the executable prefix and the argument grammar.
func agyOurRule(rule string) bool {
	rule = strings.ReplaceAll(rule, agyOldQuoted, meshQuoted)
	if strings.HasPrefix(rule, "command(regex:^(/") && strings.HasSuffix(rule, meshVerbs+meshArgs+")") {
		return true
	}
	return strings.HasPrefix(rule, "command(regex:^(agm|") &&
		(strings.HasSuffix(rule, meshArgs+")") || strings.HasSuffix(rule, ")( ("+agyAtom+"))*$)") ||
			strings.HasSuffix(rule, meshQuoted+")*)?)?$)") || strings.HasSuffix(rule, `)( [^;&|<>$`+"`"+`\\\n\r]*)?$)`))
}

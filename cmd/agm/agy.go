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

const agyAtom = "[-A-Za-z0-9_./:=,+@%^!~]+" + meshQuoted

// agyOldQuoted is meshQuoted as rules up to 1.0.2 wrote it; fish could escape its single quotes.
const agyOldQuoted = `|'[^']*'|"[^"$` + "`" + `\\]*"`

func agyHook(h hookClient, event string, in io.Reader) {
	var ev struct {
		Session    string `json:"conversationId"`
		Root       string `json:"rootConversationId"`
		Reason     string `json:"terminationReason"`
		Continuing bool   `json:"continuationActive"`
		FullyIdle  *bool  `json:"fullyIdle"`
	}
	stop := event == "Stop"
	var noop any = map[string]any{}
	if stop {
		noop = map[string]string{"decision": "allow"}
	}
	if (!stop && event != "PreInvocation") || json.NewDecoder(in).Decode(&ev) != nil ||
		ev.Session == "" || (ev.Root != "" && ev.Root != ev.Session) {
		_ = encodeJSON(h.out, noop, "")
		return
	}
	idle := ev.FullyIdle == nil || *ev.FullyIdle // false while background tasks run
	p := helloParams{Protocol: 3, Session: ev.Session, Harness: "agy", Name: os.Getenv("AGM_NAME"), State: "busy", Intro: !stop}
	if stop {
		p.State = "idle" // a running waiter keeps fullyIdle false, but the agent waits
	}
	var me identity
	// Mail is taken only at a genuine completion: not a cancel, an error, a limit or our own continuation.
	genuine := !ev.Continuing && (ev.Reason == "" || ev.Reason == "NO_TOOL_CALL") && idle
	if h.call("hello", p, &me) != nil || stop && !genuine {
		_ = encodeJSON(h.out, noop, "")
		return
	}
	var steps []map[string]string
	note := peerMailNote
	if me.Intro {
		steps = append(steps, map[string]string{"userMessage": introText(me.Name, h.bin, true)})
		note = ""
	}
	text, ids := h.mail(note, 16_000, 0)
	resp := noop
	switch {
	case len(ids) > 0 && stop:
		resp = map[string]string{"decision": "continue", "reason": text}
	case len(ids) > 0:
		steps = append(steps, map[string]string{"userMessage": text})
	}
	if len(steps) > 0 {
		resp = map[string]any{"injectSteps": steps}
	}
	if encodeJSON(h.out, resp, "") != nil || len(ids) == 0 {
		return
	}
	_ = h.call("ack", ackParams{IDs: ids}, nil)
	if stop { // continuing keeps the turn active
		p.State, p.Intro = "busy", false
		_ = h.call("hello", p, new(identity))
	}
}

type agyHandler struct {
	Command string `json:"command"`
	Timeout int    `json:"timeout"`
	Type    string `json:"type"`
}

type agyHookSet struct {
	PreInvocation [1]agyHandler
	Stop          [1]agyHandler
}

func agyHooks(bin string) agyHookSet {
	handler := func(event string) [1]agyHandler {
		return [1]agyHandler{{Command: bin + " hook agy " + event, Timeout: 10, Type: "command"}}
	}
	return agyHookSet{PreInvocation: handler("PreInvocation"), Stop: handler("Stop")}
}

func (i *installer) agyInstall(home, bin string, add bool) error {
	// Settings are shared across conversations; only a hook can check a literal -as.
	rule := func(path string) string { return "command(regex:" + meshCommandPattern(path, "") + ")" }
	var missingRule string
	hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
	writeHooks, err := i.planSettings(hooks, add, func(doc jsonConfig) (bool, error) {
		raw, had := doc["agent-mesh"]
		if had {
			var existing agyHookSet
			err := jsonv2.Unmarshal(raw, &existing, jsonv2.RejectUnknownMembers(true))
			old, _, _ := strings.Cut(existing.Stop[0].Command, " ")
			if err != nil || checkBin(old) != nil || existing != agyHooks(old) {
				return false, fmt.Errorf("%s: agent-mesh contains unrecognized hooks; left unchanged", hooks)
			}
			if !ourBinary(old, bin) {
				missingRule = rule(old)
			}
		}
		setField(doc, "agent-mesh", agyHooks(bin), !add)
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

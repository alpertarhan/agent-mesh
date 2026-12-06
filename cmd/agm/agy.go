package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const agyAtom = "[-A-Za-z0-9_./:=,+@%^!~]+" + meshQuoted

func agyHook(h hookClient, event string, in io.Reader) {
	var ev struct {
		Session    string `json:"conversationId"`
		Reason     string `json:"terminationReason"`
		Continuing bool   `json:"continuationActive"`
		FullyIdle  *bool  `json:"fullyIdle"`
	}
	stop := event == "Stop"
	var noop any = map[string]any{}
	if stop {
		noop = map[string]string{"decision": "allow"}
	}
	if (!stop && event != "PreInvocation") || json.NewDecoder(in).Decode(&ev) != nil || ev.Session == "" {
		h.agyWrite(noop)
		return
	}
	idle := ev.FullyIdle == nil || *ev.FullyIdle // false while background tasks run
	p := helloParams{Protocol: 3, Session: ev.Session, Harness: "agy", Name: os.Getenv("AGM_NAME"), PID: h.pid, State: "busy", Intro: !stop}
	if stop {
		p.State = "idle"
		if !idle {
			p.State = ""
		}
	}
	var me identity
	// Mail is taken only at a genuine completion: not a cancel, an error, a limit or our own continuation.
	genuine := !ev.Continuing && (ev.Reason == "" || ev.Reason == "NO_TOOL_CALL") && idle
	if h.call("hello", p, &me) != nil || stop && !genuine {
		h.agyWrite(noop)
		return
	}
	var steps []map[string]string
	if !stop && me.Intro {
		steps = append(steps, map[string]string{"userMessage": introText(me.Name, h.bin)})
	}
	text, ids := h.mail("", 16_000, 0)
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
	if !h.agyWrite(resp) || len(ids) == 0 {
		return
	}
	_ = h.call("ack", ackParams{IDs: ids}, nil)
	if stop { // continuing keeps the turn active
		p.State, p.Intro = "busy", false
		_ = h.call("hello", p, new(identity))
	}
}

func (h hookClient) agyWrite(resp any) bool {
	enc := json.NewEncoder(h.out)
	enc.SetEscapeHTML(false)
	return enc.Encode(resp) == nil
}

func agyInstall(home, bin string, add bool) error {
	if add {
		if err := checkBin(bin); err != nil {
			return err
		}
	}
	hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
	writeHooks, err := planSettings(hooks, add, true, func(doc jsonConfig) (bool, error) {
		_, had := doc["agent-mesh"]
		if !add {
			delete(doc, "agent-mesh")
			return had, nil
		}
		handler := func(event string) []map[string]any {
			return []map[string]any{{"type": "command", "command": bin + " hook agy " + event, "timeout": 10}}
		}
		doc["agent-mesh"], _ = json.Marshal(map[string]any{"PreInvocation": handler("PreInvocation"), "Stop": handler("Stop")})
		return true, nil
	})
	if err != nil {
		return err
	}
	settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	writeSettings, err := planSettings(settings, add, true, func(doc jsonConfig) (bool, error) {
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
		// Settings are shared across conversations; only a hook can check a literal -as.
		ours, _ := json.Marshal("command(regex:" + meshCommandPattern(bin, "") + ")")
		var kept []json.RawMessage
		had, placed := false, false
		for _, raw := range allow {
			var rule string
			if json.Unmarshal(raw, &rule) == nil && agyOurRule(rule) {
				had = true
				if add && !placed { // replaced where it stands, so status never flips on a user rule after it
					kept, placed = append(kept, ours), true
				}
				continue
			}
			kept = append(kept, raw)
		}
		if add && !placed {
			kept = append(kept, ours)
		}
		if !add && !had {
			return false, nil
		}
		setField(perms, "allow", kept, len(kept) == 0)
		setField(doc, "permissions", perms, len(perms) == 0)
		return true, nil
	})
	if err != nil {
		return err
	}
	if writeHooks != nil {
		if err := writeHooks(); err != nil {
			return err
		}
	}
	if writeSettings != nil {
		return writeSettings()
	}
	return nil
}

// Generated rules share both the executable prefix and the argument grammar.
func agyOurRule(rule string) bool {
	return strings.HasPrefix(rule, "command(regex:^(agm|") &&
		(strings.HasSuffix(rule, meshArgs+")") || strings.HasSuffix(rule, ")( ("+agyAtom+"))*$)") ||
			strings.HasSuffix(rule, meshQuoted+")*)?)?$)"))
}

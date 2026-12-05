package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The allow rule is anchored: agy matches unanchored regexes against any part of a chained command.
const (
	agyVerbs  = "send|ask|reply|inbox|list|whoami"
	agyBare   = "[-A-Za-z0-9_./:=,+@%^!~]+"
	agyQuoted = `|'[^']*'|"[^"$` + "`" + `\\]*"`
	agyAtom   = agyBare + agyQuoted

	// Rules v0 wrote, carried forward verbatim so a refresh or uninstall removes them: they are broader than ours.
	agyVerbsBefore  = "list|send|ask|reply|inbox|history|show|whoami|resolve|wait|ack|inspect|watch|task"
	agyVerbsStreams = agyVerbsBefore + "|track|seen|role"
	agyVerbsV0      = "list|send|ask|reply|inbox|history|show|whoami|wait|ack|inspect|task|track|seen|role"
	agyAtomBefore   = "[-A-Za-z0-9_./:=,+@%^!]+" + agyQuoted
)

func agyHook(h v1Hook, event string, in io.Reader) {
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
	p := v1Hello{Protocol: 3, Session: ev.Session, Harness: "agy", Name: os.Getenv("AGM_NAME"), PID: h.pid, State: "busy", Intro: !stop}
	if stop {
		p.State = "idle"
		if !idle {
			p.State = ""
		}
	}
	var me v1Identity
	// Mail is taken only at a genuine completion: not a cancel, an error, a limit or our own continuation.
	genuine := !ev.Continuing && (ev.Reason == "" || ev.Reason == "NO_TOOL_CALL") && idle
	if h.call("hello", p, &me) != nil || stop && !genuine {
		h.agyWrite(noop)
		return
	}
	var steps []map[string]string
	if !stop && me.Intro {
		steps = append(steps, map[string]string{"userMessage": v1Intro(me.Name, h.bin)})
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
	_ = h.call("ack", v1Ack{IDs: ids}, nil)
	if stop { // continuing keeps the turn active
		p.State, p.Intro = "busy", false
		_ = h.call("hello", p, new(v1Identity))
	}
}

func (h v1Hook) agyWrite(resp any) bool {
	enc := json.NewEncoder(h.out)
	enc.SetEscapeHTML(false)
	return enc.Encode(resp) == nil
}

func agyInstall(home, bin string, add bool) error {
	if add {
		if err := v1CheckBin(bin); err != nil {
			return err
		}
	}
	hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
	writeHooks, err := v1PlanSettings(hooks, add, true, func(doc v1JSON) (bool, error) {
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
	writeSettings, err := v1PlanSettings(settings, add, true, func(doc v1JSON) (bool, error) {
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
		ours, _ := json.Marshal("command(regex:^(agm|" + regexp.QuoteMeta(bin) + ") (" + agyVerbs + ")( (" + agyAtom + "))*$)")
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
		if len(kept) == 0 {
			delete(perms, "allow")
		} else {
			perms["allow"], _ = json.Marshal(kept)
		}
		if len(perms) == 0 {
			delete(doc, "permissions")
		} else {
			doc["permissions"], _ = json.Marshal(perms)
		}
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

// agyOurRule matches the whole shape of our rule with any binary, never a substring a user's rule may share.
func agyOurRule(rule string) bool {
	rest, ok := strings.CutPrefix(rule, "command(regex:^(agm|")
	_, rest, _ = strings.Cut(rest, ") (") // an installed path has no space
	verbs, args, found := strings.Cut(rest, ")")
	switch verbs {
	case agyVerbs, agyVerbsV0, agyVerbsStreams:
		return ok && found && args == "( ("+agyAtom+"))*$)"
	case agyVerbsBefore:
		return ok && found && args == "( ("+agyAtomBefore+")( ("+agyAtomBefore+")*)?)?$)"
	}
	return false
}

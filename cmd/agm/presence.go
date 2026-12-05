package main

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// hookPresence maps one hook event to the presence it proves, or nil when the event says
// nothing about state (the previous observation then stands). No prompt text, tool
// arguments or paths: the tool name only. Event vocabularies, per harness:
//   - Claude Code: https://code.claude.com/docs/en/hooks (Notification types, PreToolUse)
//   - Codex hooks: https://developers.openai.com/codex/hooks (PermissionRequest, Interrupt, model)
//   - Droid: https://docs.factory.ai/cli/configuration/hooks-guide (Notification types)
//   - Muse Code: https://meta-models.github.io/muse-code-sdk/next/guides/extend/hooks/
//   - Grok Build: https://docs.x.ai/build/features/hooks (toolName, camelCase fields)
//   - Crush: https://github.com/charmbracelet/crush/blob/main/docs/hooks/README.md
//     (TurnStart/TurnEnd/Interrupt/PermissionRequest)
//   - Antigravity: https://antigravity.google/docs/hooks (PreInvocation, Stop, modelName)
//
// Grok's Notification carries no documented type, so it maps to nothing there.
func hookPresence(harness string, ev hookEvent) *broker.Presence {
	// Grok spells events several ways (session_start, beforeSubmitPrompt).
	name := strings.ToLower(strings.ReplaceAll(ev.Event, "_", ""))
	p := &broker.Presence{Model: model(ev)}
	tool := cmp(ev.ToolName, ev.GrokToolName)
	switch name {
	case "sessionstart":
		if ev.Source == "compact" { // compaction can finish mid-turn
			return nil
		}
		p.State = "idle"
	case "userpromptsubmit", "beforesubmitprompt", "turnstart", "preinvocation", "postinvocation", "permissionresult":
		p.State = "busy"
	case "pretooluse":
		p.State = "busy"
		if tool != "" {
			p.ActiveTools = []string{tool}
		}
	case "posttooluse", "posttoolusefailure":
		p.State = "busy" // the tool is done, the turn is not
	case "permissionrequest":
		p.State, p.WaitingFor = "waiting", "permission"
	case "notification":
		switch ev.NotificationType {
		case "permission_prompt":
			p.State, p.WaitingFor = "waiting", "permission"
		case "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input":
			p.State, p.WaitingFor = "waiting", "input"
		case "idle_prompt": // Claude: finished a minute ago; Droid: the user stopped the turn
			p.State = "idle"
		default:
			return nil
		}
	case "stop", "turnend", "interrupt":
		if ev.FullyIdle != nil && !*ev.FullyIdle {
			return nil
		}
		p.State = "idle"
	default:
		return nil
	}
	return p
}

func model(ev hookEvent) string {
	if m := cmp(ev.Model, ev.ModelName); m != "unknown" { // Muse sends "unknown" when it has none
		return m
	}
	return ""
}

// reportPresence is one fire-and-forget observe on the hook's own connection: it
// never reads the answer, never waits, and a daemon that lacks the op or the field
// just ignores it. Mail delivery goes on as if it was not there.
func reportPresence(c *client, p *broker.Presence) {
	if p == nil {
		return
	}
	c.nextID++
	data, err := json.Marshal(broker.Request{ID: c.nextID, Op: "observe", Presence: p, Progress: p.State == "busy", Detached: true})
	if err != nil {
		return
	}
	// Sent and not waited for: the daemon takes what it can read.
	deadline := time.Now().Add(200 * time.Millisecond)
	if !c.deadline.IsZero() && c.deadline.Before(deadline) {
		deadline = c.deadline
	}
	_ = c.nc.SetWriteDeadline(deadline)
	_, _ = c.nc.Write(append(data, '\n'))
	_ = c.nc.SetWriteDeadline(c.deadline)
}

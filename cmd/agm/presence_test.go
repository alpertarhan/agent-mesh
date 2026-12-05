package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// Payload shapes are the ones in each harness's hook documentation (see hookPresence).
func TestHookPresenceMapping(t *testing.T) {
	type want struct {
		state, waitingFor, tool, model string
	}
	cases := []struct {
		harness, event, payload string
		want                    *want // nil: the event says nothing about state
	}{
		{"claude", "", `{"hook_event_name":"SessionStart","session_id":"s","source":"resume","model":"claude-opus-5"}`, &want{"idle", "", "", "claude-opus-5"}},
		{"claude", "", `{"hook_event_name":"SessionStart","session_id":"s","source":"compact"}`, nil},
		{"claude", "", `{"hook_event_name":"UserPromptSubmit","session_id":"s","prompt":"secret text"}`, &want{"busy", "", "", ""}},
		{"claude", "", `{"hook_event_name":"PreToolUse","session_id":"s","tool_name":"Bash","tool_input":{"command":"ls"}}`, &want{"busy", "", "Bash", ""}},
		{"claude", "", `{"hook_event_name":"PostToolUse","session_id":"s","tool_name":"Bash","tool_response":"ok"}`, &want{"busy", "", "", ""}},
		{"claude", "", `{"hook_event_name":"Notification","session_id":"s","message":"Claude needs your permission","notification_type":"permission_prompt"}`, &want{"waiting", "permission", "", ""}},
		{"claude", "", `{"hook_event_name":"Notification","session_id":"s","notification_type":"elicitation_dialog"}`, &want{"waiting", "input", "", ""}},
		{"claude", "", `{"hook_event_name":"Notification","session_id":"s","notification_type":"idle_prompt"}`, &want{"idle", "", "", ""}},
		{"claude", "", `{"hook_event_name":"Notification","session_id":"s","notification_type":"auth_success"}`, nil},
		{"claude", "", `{"hook_event_name":"Stop","session_id":"s","stop_hook_active":false}`, &want{"idle", "", "", ""}},
		{"claude", "", `{"hook_event_name":"SessionEnd","session_id":"s"}`, nil},
		{"codex", "", `{"hook_event_name":"UserPromptSubmit","session_id":"s","turn_id":"t","model":"gpt-5.5","permission_mode":"default"}`, &want{"busy", "", "", "gpt-5.5"}},
		{"codex", "", `{"hook_event_name":"PreToolUse","session_id":"s","turn_id":"t","model":"gpt-5.5","tool_name":"apply_patch"}`, &want{"busy", "", "apply_patch", "gpt-5.5"}},
		{"codex", "", `{"hook_event_name":"PermissionRequest","session_id":"s","model":"gpt-5.5","tool_name":"Bash"}`, &want{"waiting", "permission", "", "gpt-5.5"}},
		{"codex", "", `{"hook_event_name":"Stop","session_id":"s","model":"gpt-5.5"}`, &want{"idle", "", "", "gpt-5.5"}},
		{"codex", "", `{"hook_event_name":"Interrupt","session_id":"s","model":"gpt-5.5"}`, &want{"idle", "", "", "gpt-5.5"}},
		{"codex", "", `{"hook_event_name":"PreModelRequest","session_id":"s"}`, nil},
		{"droid", "", `{"hook_event_name":"UserPromptSubmit","session_id":"s","permission_mode":"auto-high"}`, &want{"busy", "", "", ""}},
		{"droid", "", `{"hook_event_name":"Notification","session_id":"s","notification_type":"permission_prompt"}`, &want{"waiting", "permission", "", ""}},
		{"droid", "", `{"hook_event_name":"Notification","session_id":"s","notification_type":"idle_prompt"}`, &want{"idle", "", "", ""}},
		{"droid", "", `{"hook_event_name":"Stop","session_id":"s"}`, &want{"idle", "", "", ""}},
		{"droid", "", `{"hook_event_name":"Notification","session_id":"s","notification_type":"elicitation_dialog"}`, &want{"waiting", "input", "", ""}},
		{"muse", "", `{"hook_event_name":"UserPromptSubmit","session_id":"m","model":"unknown","permission_mode":"default"}`, &want{"busy", "", "", ""}},
		{"muse", "", `{"hook_event_name":"SessionStart","session_id":"m","source":"startup","model":"muse-spark"}`, &want{"idle", "", "", "muse-spark"}},
		{"muse", "", `{"hook_event_name":"Stop","session_id":"m"}`, &want{"idle", "", "", ""}},
		{"grok", "", `{"hookEventName":"PreToolUse","sessionId":"g","toolName":"Bash","toolInput":{"command":"ls"}}`, &want{"busy", "", "Bash", ""}},
		{"grok", "", `{"hookEventName":"user_prompt_submit","sessionId":"g"}`, &want{"busy", "", "", ""}},
		{"grok", "", `{"hookEventName":"Stop","sessionId":"g"}`, &want{"idle", "", "", ""}},
		{"grok", "", `{"hookEventName":"Notification","sessionId":"g"}`, nil}, // no documented type: cannot tell
		{"crush", "", `{"hook_event_name":"PreToolUse","session_id":"c","tool_name":"bash","tool_input":{"command":"make"}}`, &want{"busy", "", "bash", ""}},
		{"crush", "", `{"hook_event_name":"TurnStart","session_id":"c"}`, &want{"busy", "", "", ""}},
		{"crush", "", `{"hook_event_name":"PermissionRequest","session_id":"c","tool_name":"bash"}`, &want{"waiting", "permission", "", ""}},
		{"crush", "", `{"hook_event_name":"TurnEnd","session_id":"c"}`, &want{"idle", "", "", ""}},
		{"crush", "", `{"hook_event_name":"Interrupt","session_id":"c"}`, &want{"idle", "", "", ""}},
		{"agy", "PreInvocation", `{"conversationId":"a","workspacePaths":["/w"],"modelName":"gemini-3-pro","lastUserInput":"x"}`, &want{"busy", "", "", "gemini-3-pro"}},
		{"agy", "Stop", `{"conversationId":"a","modelName":"gemini-3-pro"}`, &want{"idle", "", "", "gemini-3-pro"}},
		{"agy", "SessionStart", `{"conversationId":"a"}`, &want{"idle", "", "", ""}},
	}
	for _, tc := range cases {
		var ev hookEvent
		if err := json.Unmarshal([]byte(tc.payload), &ev); err != nil {
			t.Fatal(err)
		}
		switch tc.harness { // the normalization hook() does before it asks
		case "grok":
			ev.Event = ev.GrokEvent
		case "agy":
			ev.Event = tc.event
		}
		p := hookPresence(tc.harness, ev)
		name := tc.harness + "/" + ev.Event
		if tc.want == nil {
			if p != nil {
				t.Errorf("%s: want no presence, got %+v", name, p)
			}
			continue
		}
		if p == nil {
			t.Errorf("%s: no presence", name)
			continue
		}
		var tool string
		if len(p.ActiveTools) > 0 {
			tool = p.ActiveTools[0]
		}
		got := want{p.State, p.WaitingFor, tool, p.Model}
		if got != *tc.want {
			t.Errorf("%s: got %+v, want %+v", name, got, *tc.want)
		}
	}
}

// Droid's Notification output cannot carry mail, so the hook must not take any.
func TestDroidNotificationIsPresenceOnly(t *testing.T) {
	if !presenceOnly("droid", "Notification") || presenceOnly("droid", "UserPromptSubmit") {
		t.Fatal("droid presence-only events wrong")
	}
}

func TestHookReportsPresenceAndKeepsMail(t *testing.T) {
	b, dir := testBroker(t)
	sock := filepath.Join(dir, "s.sock")
	fire := func(payload string) string {
		t.Helper()
		var out strings.Builder
		if err := hook("claude", nil, strings.NewReader(payload), &out, &out); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	// The report is fire-and-forget, so the daemon applies it a moment after the hook returns.
	seen := func(state, tool, waitingFor string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for {
			info := findSession(listOn(t, sock), func(s broker.SessionInfo) bool { return s.ID == "c-1" })
			if p := info.Presence; p != nil && p.State == state && !p.Stale && p.WaitingFor == waitingFor && slices.Equal(p.ActiveTools, nilIfEmpty(tool)) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("presence = %+v, want %s %q %q", info.Presence, state, tool, waitingFor)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	fire(`{"hook_event_name":"SessionStart","session_id":"c-1","cwd":"/r","source":"startup","model":"claude-opus-5"}`)
	seen("idle", "", "")
	peer := dialSession(t, sock, "peer", "peer", "pi", false)
	if err := peer.call("send", broker.Request{SendReq: broker.SendReq{To: "c-1", Text: "queued note"}}, new(broker.Message)); err != nil {
		t.Fatal(err)
	}
	if out := fire(`{"hook_event_name":"PreToolUse","session_id":"c-1","tool_name":"Bash"}`); out != "" {
		t.Fatalf("PreToolUse printed %q: it has no context channel", out)
	}
	seen("busy", "Bash", "")
	if out := fire(`{"hook_event_name":"Notification","session_id":"c-1","notification_type":"permission_prompt"}`); out != "" {
		t.Fatalf("Notification printed %q", out)
	}
	seen("waiting", "", "permission")
	if in, _ := b.Inbox("c-1"); len(in) != 1 {
		t.Fatalf("presence-only events took the mail: %d queued", len(in))
	}
	if out := fire(`{"hook_event_name":"PostToolUse","session_id":"c-1","tool_name":"Bash"}`); !strings.Contains(out, "queued note") {
		t.Fatalf("PostToolUse did not deliver the mail: %q", out)
	}
	seen("busy", "", "")
	if err := peer.call("send", broker.Request{SendReq: broker.SendReq{To: "c-1", Text: "queued at stop"}}, new(broker.Message)); err != nil {
		t.Fatal(err)
	}
	if out := fire(`{"hook_event_name":"Stop","session_id":"c-1"}`); out != "" {
		t.Fatalf("Claude Stop printed %q: sync Stop must not block, and mail waits for an injectable event", out)
	}
	if in, _ := b.Inbox("c-1"); len(in) != 1 {
		t.Fatalf("Claude Stop took the mail: %d queued", len(in))
	}
	seen("idle", "", "")
	if p := findSession(listOn(t, sock), func(s broker.SessionInfo) bool { return s.ID == "c-1" }).Presence; p.Model != "claude-opus-5" {
		t.Fatalf("model from SessionStart lost: %+v", p)
	}
}

func nilIfEmpty(s string) []string {
	if s == "" {
		return nil
	}
	return []string{s}
}

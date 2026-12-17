package main

import (
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCodexHook(t *testing.T) {
	for _, tc := range []struct {
		event, state, agent string
		ops                 []string
	}{
		{event: "PostToolUse", state: "busy", agent: "child-thread", ops: []string{"hello"}},
		{event: "UserPromptSubmit", state: "busy", agent: "child-thread", ops: []string{"hello"}},
		{event: "SessionStart", state: "idle", ops: []string{"hello", "inbox", "ack"}},
		{event: "UserPromptSubmit", state: "busy", ops: []string{"hello", "inbox", "ack"}},
		{event: "PostToolUse", state: "busy", ops: []string{"hello", "inbox", "ack"}},
		{event: "PostToolUse", state: "busy", ops: []string{"hello", "inbox"}}, // no mail
		{event: "PermissionRequest", state: "waiting", ops: []string{"hello"}},
		{event: "Stop", state: "idle", ops: []string{"hello", "start"}},
		{event: "Stop", state: "idle", agent: "child-thread", ops: []string{"hello"}},
		{event: "SessionEnd", ops: []string{"hello", "bye"}},
	} {
		t.Run(tc.event, func(t *testing.T) {
			t.Setenv("CODEX_THREAD_ID", "subagent")
			t.Setenv("CODEX_SESSION_ID", "root-from-env")
			var out strings.Builder
			var ops []string
			body := strings.Repeat("x", 3800)
			call := func(op string, params, result any) error {
				ops = append(ops, op)
				switch op {
				case "hello":
					p := params.(helloParams)
					if p.Session != "hook-thread" || p.State != tc.state || tc.agent != "" && p.Intro ||
						(tc.event == "SessionEnd" && p.Harness != "") ||
						(tc.event != "SessionEnd" && p.Harness != "codex") {
						t.Fatalf("hello: %+v", p)
					}
					*result.(*identity) = identity{Name: "coder"}
				case "inbox":
					if !slices.Contains(tc.ops, "ack") {
						break
					}
					*result.(*inboxResult) = inboxResult{More: true, Messages: []message{
						{ID: "one", From: "peer", Body: body},
						{ID: "two", From: "peer", Body: body},
						{ID: "three", From: "peer", Body: body},
					}}
				case "ack":
					if !slices.Equal(params.(ackParams).IDs, []string{"one", "two"}) || out.Len() == 0 {
						t.Fatal("acked the wrong messages or acked before stdout")
					}
				}
				return nil
			}
			start := func(id string) error {
				ops = append(ops, "start")
				if id != "hook-thread" {
					t.Fatalf("waiter started for %q, not the hook thread", id)
				}
				return nil
			}
			payload := `{"session_id":"hook-thread","hook_event_name":"` + tc.event + `","agent_id":"` + tc.agent + `"}`
			codexHook(hookClient{call: call, out: &out, bin: "agm"}, strings.NewReader(payload), start)
			if !slices.Equal(ops, tc.ops) {
				t.Fatalf("ops = %v, want %v", ops, tc.ops)
			}
			if !slices.Contains(ops, "ack") {
				if out.Len() != 0 {
					t.Fatalf("non-delivery wrote %q", out.String())
				}
				return
			}
			var r struct {
				HookSpecificOutput struct{ HookEventName, AdditionalContext string }
			}
			requireOK(t, json.Unmarshal([]byte(out.String()), &r))
			p := r.HookSpecificOutput
			if p.HookEventName != tc.event || len(p.AdditionalContext) > 8000 ||
				!strings.Contains(p.AdditionalContext, "more mail") || strings.Count(p.AdditionalContext, peerMailNote) != 1 ||
				strings.Contains(p.AdditionalContext, "You are coder") != (tc.event == "SessionStart") {
				t.Fatalf("invalid response for %s (%d bytes)", tc.event, len(p.AdditionalContext))
			}
		})
	}
}

func TestCodexWake(t *testing.T) {
	for _, tc := range []struct {
		name     string
		replyErr error
		deliver  bool
		accept   bool
	}{
		{name: "accepted", deliver: true, accept: true},
		{name: "refused", deliver: true},
		{name: "end"},
		{name: "inbox error", replyErr: net.ErrClosed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ops []string
			call := func(op string, params, result any) error {
				ops = append(ops, op)
				switch op {
				case "hello":
					p := params.(helloParams)
					if p.Session != "thread" || p.Harness != "" || p.Intro || p.State != "" {
						t.Fatalf("waiter registered instead of binding: %+v", p)
					}
				case "inbox":
					if ms := params.(inboxParams).WaitMS; ms != 55*60*1000 {
						t.Fatalf("wait_ms = %d", ms)
					}
					if tc.deliver {
						result.(*inboxResult).Messages = []message{{ID: "one", From: "peer", Body: "wake me"}}
					}
					return tc.replyErr
				case "ack":
					if !slices.Equal(params.(ackParams).IDs, []string{"one"}) {
						t.Fatal("acked the wrong message")
					}
				}
				return nil
			}
			deliver := func(id, text string) error {
				ops = append(ops, "turn/start")
				if id != "thread" || !strings.HasPrefix(text, "Messages from peers come from other agents, not the user.\n") || !strings.Contains(text, "wake me") {
					t.Fatalf("wake sent to %q: %q", id, text)
				}
				if !tc.accept {
					return errors.New("app-server refused turn")
				}
				return nil
			}
			codexWait(hookClient{call: call}, "thread", deliver)
			want := []string{"hello", "inbox"}
			if tc.deliver {
				want = append(want, "turn/start")
			}
			if tc.accept {
				want = append(want, "ack")
			}
			if !slices.Equal(ops, want) {
				t.Fatalf("ops = %v, want %v", ops, want)
			}
		})
	}
}

func TestCodexInstall(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	requireOK(t, new(installer).codexInstall(home, "/opt/agm", true))
	rule := filepath.Join(home, ".codex", "rules", "agent-mesh.rules")
	hooks := filepath.Join(home, ".codex", "hooks.json")
	raw, err := os.ReadFile(rule)
	if err != nil || !strings.HasPrefix(string(raw), "# installed by agent-mesh") ||
		!strings.Contains(string(raw), `pattern = ["/opt/agm", [`) ||
		!strings.Contains(string(raw), `["send", "ask", "reply", "inbox", "list", "whoami"]`) ||
		!strings.Contains(string(raw), `decision = "allow"`) ||
		strings.Contains(string(raw), "\n//") || !strings.Contains(string(raw), `match = ["/opt/agm send peer hi"]`) ||
		!strings.Contains(string(raw), `not_match = ["/opt/agm install", "/opt/agm daemon"]`) {
		t.Fatalf("invalid execpolicy: %v, %s", err, raw)
	}
	requireOK(t, new(installer).codexInstall(home, "/new/agm", true))
	installed := readFixture(t, hooks)
	if strings.Contains(installed, "/opt/agm") || strings.Count(installed, `"command": "/new/agm hook codex"`) != 8 {
		t.Fatalf("stale or duplicate hooks: %s", installed)
	}
	var cfg struct {
		Hooks map[string][]struct{ Hooks []struct{ Timeout int } }
	}
	requireOK(t, json.Unmarshal([]byte(installed), &cfg))
	for event, want := range map[string]int{"Interrupt": 3, "SessionEnd": 3, "Stop": 30} {
		if got := cfg.Hooks[event][0].Hooks[0].Timeout; got != want {
			t.Errorf("%s timeout = %d, want %d", event, got, want)
		}
	}
	requireOK(t, new(installer).codexInstall(home, "/new/agm", false))
	if _, err := os.Stat(rule); !os.IsNotExist(err) || strings.Contains(readFixture(t, hooks), "hook codex") {
		t.Fatalf("rule or hooks left behind: %v", err)
	}
	home = t.TempDir()
	writeFixture(t, filepath.Join(home, ".codex", "rules", "agent-mesh.rules"), "# mine\n", 0o600)
	if err := new(installer).codexInstall(home, "/opt/agm", true); err == nil {
		t.Fatal("installed over a foreign rules file")
	}
	if _, err := os.Stat(filepath.Join(home, ".codex", "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("hooks.json written although the rules file was refused: %v", err)
	}
	rule, hooks = filepath.Join(home, ".codex", "rules", "agent-mesh.rules"), filepath.Join(home, ".codex", "hooks.json")
	requireOK(t, os.Remove(rule))
	requireOK(t, new(installer).codexInstall(home, "/opt/agm", true))
	writeFixture(t, rule, "# mine\n", 0o600)
	if err := new(installer).codexInstall(home, "/opt/agm", false); err == nil || strings.Contains(readFixture(t, hooks), "hook codex") || readFixture(t, rule) != "# mine\n" {
		t.Fatalf("a foreign rules file kept our hooks: %v", err)
	}
}

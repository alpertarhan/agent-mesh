package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestClaudeDelivery(t *testing.T) {
	for _, tc := range []struct {
		event, source, notice, state string
		wait, skip, empty            bool
	}{
		{event: "SessionStart", source: "compact"},
		{event: "UserPromptSubmit", state: "busy"},
		{event: "PermissionRequest", state: "waiting"},
		{event: "Notification", notice: "elicitation_dialog", state: "waiting"},
		{event: "Stop", state: "idle"},
		{event: "Stop", state: "idle", wait: true},
		{event: "Stop", state: "idle", wait: true, empty: true},
		{event: "Stop", wait: true, skip: true},
	} {
		t.Run(tc.event+"/"+tc.source, func(t *testing.T) {
			t.Setenv("GROK_HOOK_EVENT", "")
			t.Setenv("GROK_HOOK_NAME", "")
			if tc.skip {
				t.Setenv("GROK_HOOK_NAME", tc.event)
			}
			var out, errOut strings.Builder
			var ops []string
			var acked []string
			h := hookClient{out: &out, pid: 41, bin: "agm"}
			h.call = func(op string, p, result any) error {
				ops = append(ops, op)
				switch op {
				case "hello":
					req := p.(helloParams)
					if req.State != tc.state || req.Session != "c-1" || req.Harness != "claude" {
						t.Fatalf("hello = %+v", req)
					}
					*result.(*identity) = identity{Name: "claude-agent"}
				case "inbox":
					ms := p.(inboxParams).WaitMS
					if (tc.wait && (ms <= 30000 || ms >= 3600000)) || (!tc.wait && ms != 0) {
						t.Fatalf("wait_ms = %d", ms)
					}
					if !tc.empty {
						body := strings.Repeat("<", 3800)
						*result.(*inboxResult) = inboxResult{More: true, Messages: []message{
							{ID: "one", From: "peer", Body: body},
							{ID: "two", From: "peer", Body: body},
						}}
					}
				case "ack":
					acked = p.(ackParams).IDs
					if out.Len() == 0 && errOut.Len() == 0 {
						t.Fatal("ack before output")
					}
				}
				return nil
			}
			payload, _ := json.Marshal(map[string]string{
				"session_id": "c-1", "hook_event_name": tc.event, "source": tc.source, "notification_type": tc.notice,
			})
			status := claudeHook(h, strings.NewReader(string(payload)), &errOut, tc.wait)
			if tc.skip {
				if len(ops) != 0 || out.Len()+errOut.Len()+status != 0 {
					t.Fatalf("Claude handled Grok hook: %v, %d", ops, status)
				}
				return
			}
			deliver := tc.wait || tc.event == "SessionStart" || tc.event == "UserPromptSubmit"
			wantOps := []string{"hello"}
			if deliver {
				wantOps = append(wantOps, "inbox")
				if !tc.empty {
					wantOps = append(wantOps, "ack")
				}
			}
			if !slices.Equal(ops, wantOps) {
				t.Fatalf("ops = %v, want %v", ops, wantOps)
			}
			if !deliver || tc.empty {
				if out.Len()+errOut.Len()+status != 0 {
					t.Fatal("presence hook or empty waiter tried to deliver")
				}
				return
			}
			ctx := errOut.String()
			if tc.wait {
				if out.Len() != 0 || status != 2 {
					t.Fatalf("wake status = %d, stdout = %q", status, out.String())
				}
			} else {
				var r struct {
					HookSpecificOutput struct{ HookEventName, AdditionalContext string }
				}
				if err := json.Unmarshal([]byte(out.String()), &r); err != nil || r.HookSpecificOutput.HookEventName != tc.event ||
					status != 0 || errOut.Len() != 0 {
					t.Fatalf("invalid hook response: %v (status %d)", err, status)
				}
				ctx = r.HookSpecificOutput.AdditionalContext
			}
			if len(ctx) > 8000 || len(acked) != 2 || !slices.Equal(acked, []string{"one", "two"}) ||
				!strings.Contains(ctx, "more mail") || strings.Contains(ctx, "agm message three") ||
				strings.Contains(ctx, "claude-agent") != (tc.event == "SessionStart") {
				t.Fatalf("rendered %d bytes and acked %v, expected exactly two messages within the cap", len(ctx), acked)
			}
		})
	}
}

func TestClaudeWaitWriteFailure(t *testing.T) {
	h := hookClient{call: func(op string, _, result any) error {
		if op == "ack" {
			t.Fatal("acked despite failed stderr")
		}
		if op == "inbox" {
			result.(*inboxResult).Messages = []message{{ID: "m", From: "peer", Body: "hello"}}
		}
		return nil
	}}
	if status := claudeHook(h, strings.NewReader(`{"session_id":"c","hook_event_name":"Stop"}`), closedHookOutput{}, true); status != 0 {
		t.Fatalf("failed write returned wake status %d", status)
	}
}

func TestClaudeInstaller(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, ".claude", "settings.json")
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const original = `{"hooks":{"SessionStart":[{"matcher":"x","hooks":[{"type":"command","command":"foreign-hook"}]}]},"permissions":{"allow":["Bash(ls:*)","Bash(agm *)","Bash(/old/agm:*)","Bash(agm restart *)","Bash(agm watch)"]},"theme":"auto"}`
	if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for _, bin := range []string{"/old/agm", "/old/agm", "/new/agm"} {
		if err := claudeInstall(home, bin, true); err != nil {
			t.Fatal(err)
		}
	}
	installed := read()
	for _, want := range []string{`"PermissionRequest"`, `"asyncRewake": true`, "/new/agm hook claude --wait",
		"Bash(/new/agm send *)", "Bash(agm list)", "Bash(agm inbox)", "Bash(agm whoami)", "Bash(agm restart *)", "foreign-hook"} {
		if !strings.Contains(installed, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(installed, "/old/agm") || strings.Contains(installed, "Bash(agm *)") ||
		strings.Contains(installed, "Bash(agm watch)") || strings.Count(installed, "asyncRewake") != 1 {
		t.Fatal("stale or duplicate entries")
	}
	if err := claudeInstall(home, "/new/agm", false); err != nil {
		t.Fatal(err)
	}
	got := read()
	for _, want := range []string{"Bash(ls:*)", "Bash(agm restart *)", "foreign-hook", `"theme": "auto"`} {
		if !strings.Contains(got, want) {
			t.Errorf("uninstall removed %q", want)
		}
	}
	for _, removed := range []string{"PermissionRequest", "asyncRewake", "agm send", "agm hook claude"} {
		if strings.Contains(got, removed) {
			t.Errorf("uninstall left %q", removed)
		}
	}
	if err := claudeInstall(t.TempDir(), "/opt/agm", true); err != nil {
		t.Fatalf("install without settings: %v", err)
	}
}

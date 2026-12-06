package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

func TestClaudeDelivery(t *testing.T) {
	for _, tc := range []struct {
		event, source, notice, state, grok string
		wait, skip, empty                  bool
	}{
		{event: "SessionStart", source: "compact"},
		{event: "UserPromptSubmit", state: "busy"},
		{event: "UserPromptSubmit", state: "busy", empty: true},
		{event: "PostToolUse", state: "busy"},
		{event: "PermissionRequest", state: "waiting"},
		{event: "Notification", notice: "elicitation_dialog", state: "waiting"},
		{event: "Notification", notice: "elicitation_url_dialog", state: "waiting"},
		{event: "Notification", notice: "agent_needs_input", state: "waiting"},
		{event: "Stop", state: "idle"},
		{event: "SessionEnd"},
		{event: "Stop", state: "idle", wait: true},
		{event: "Stop", state: "idle", wait: true, empty: true},
		{event: "Stop", wait: true, skip: true, grok: "GROK_HOOK_NAME"},
		{event: "UserPromptSubmit", skip: true, grok: "GROK_HOOK_EVENT"},
	} {
		t.Run(tc.event+"/"+tc.source, func(t *testing.T) {
			t.Setenv("GROK_HOOK_EVENT", "")
			t.Setenv("GROK_HOOK_NAME", "")
			if tc.skip {
				t.Setenv(tc.grok, tc.event)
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
					if req.State != tc.state || req.Session != "c-1" || (req.Harness == "claude") != (tc.event != "SessionEnd") {
						t.Fatalf("hello = %+v", req)
					}
					*result.(*identity) = identity{Name: "claude-agent"}
				case "inbox":
					ms := p.(inboxParams).WaitMS
					if (tc.wait && ms != 55*60*1000) || (!tc.wait && ms != 0) {
						t.Fatalf("wait_ms = %d", ms)
					}
					if !tc.empty {
						body := strings.Repeat("<", 3800)
						*result.(*inboxResult) = inboxResult{More: true, Messages: []message{
							{ID: "one", From: "peer", Body: body, ReplyTo: "rq"},
							{ID: "two", From: "peer", Body: body},
							{ID: "three", From: "peer", Body: body},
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
			deliver := tc.wait || tc.event == "SessionStart" || tc.event == "UserPromptSubmit" || tc.event == "PostToolUse"
			wantOps := []string{"hello"}
			if tc.event == "SessionEnd" {
				wantOps = append(wantOps, "bye")
			}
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
				!strings.Contains(ctx, "more mail") || !strings.Contains(ctx, ", in reply to rq:") || strings.Contains(ctx, "agm message three") ||
				strings.Contains(ctx, "claude-agent") != (tc.event == "SessionStart") {
				t.Fatalf("rendered %d bytes and acked %v, expected exactly two messages within the cap", len(ctx), acked)
			}
		})
	}
}

func TestClaudeWriteFailure(t *testing.T) {
	for _, wait := range []bool{true, false} {
		var ops []string
		h := hookClient{out: closedHookOutput{}, call: func(op string, _, result any) error {
			ops = append(ops, op)
			if op == "ack" {
				t.Fatal("acked despite failed stderr")
			}
			if op == "inbox" {
				result.(*inboxResult).Messages = []message{{ID: "m", From: "peer", Body: "hello"}}
			}
			return nil
		}}
		if status := claudeHook(h, strings.NewReader(`{"session_id":"c","hook_event_name":"`+map[bool]string{true: "Stop", false: "UserPromptSubmit"}[wait]+`"}`), closedHookOutput{}, wait); status != 0 || !slices.Equal(ops, []string{"hello", "inbox"}) {
			t.Fatalf("wait %v: failed write returned status %d after %v", wait, status, ops)
		}
	}
}

func TestClaudeInstaller(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	path := filepath.Join(home, ".claude", "settings.json")
	const original = `{"hooks":{"SessionStart":[{"matcher":"x","hooks":[{"type":"command","command":"/old/agm hook claude"},{"type":"command","command":"foreign-hook && check"},{"type":"command","command":"/usr/bin/other hook claude"}]}]},"permissions":{"allow":["Bash(ls:*)","Bash(agm *)","Bash(/old/agm:*)","Bash(agm restart *)","Bash(agm watch)","Bash(agm send *)","Bash(agm whoami)","Bash(agm resolve)","fish(agm list)","Bash(other list)","Bash(agm unknown)","Bash(agm list x)","Bash(agm listx"]},"theme":"auto"}`
	writeFixture(t, path, original, 0o600)

	for _, bin := range []string{"/old/agm", "/old/agm", "/new/agm"} {
		requireOK(t, new(installer).claudeInstall(home, bin, true))
	}
	installed := readFixture(t, path)
	for _, want := range []string{`"PermissionRequest"`, `"asyncRewake": true`, "/new/agm hook claude --wait", `"matcher": "Bash"`,
		"Bash(agm restart *)", "foreign-hook && check"} {
		if !strings.Contains(installed, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(installed, "/old/agm") || strings.Contains(installed, "Bash(agm *)") || strings.Count(installed, `"matcher": "Bash"`) != 1 ||
		strings.Contains(installed, "Bash(agm watch)") || strings.Contains(installed, "Bash(/new/agm send *)") || strings.Count(installed, "asyncRewake") != 1 {
		t.Fatal("stale or duplicate entries")
	}
	requireOK(t, new(installer).claudeInstall(home, "/new/agm", false))
	got := readFixture(t, path)
	for _, want := range []string{"Bash(ls:*)", "Bash(agm restart *)", "foreign-hook", "/usr/bin/other hook claude", `"theme": "auto"`,
		"fish(agm list)", "Bash(other list)", "Bash(agm unknown)", "Bash(agm list x)", "Bash(agm listx"} {
		if !strings.Contains(got, want) {
			t.Errorf("uninstall removed %q", want)
		}
	}
	for _, removed := range []string{"PermissionRequest", "asyncRewake", "agm send", "agm whoami", "agm resolve", "agm hook claude"} {
		if strings.Contains(got, removed) {
			t.Errorf("uninstall left %q", removed)
		}
	}
	for _, bad := range []string{"{not json", "null", "[]"} {
		writeFixture(t, path, bad, 0o600)
		if new(installer).claudeInstall(home, "/new/agm", true) == nil || readFixture(t, path) != bad {
			t.Fatalf("settings %q accepted or changed", bad)
		}
	}
	writeFixture(t, path, `{"permissions":{"allow":["Bash(agm list)"]}}`, 0o600)
	if err := new(installer).claudeInstall(home, "", false); err != nil || strings.Contains(readFixture(t, path), "agm list") {
		t.Fatalf("uninstall kept a legacy rule: %v", err)
	}
	if err := new(installer).claudeInstall(t.TempDir(), "/opt/agm", true); err != nil {
		t.Fatalf("install without settings: %v", err)
	}
}

func TestClaudePreToolUseApproval(t *testing.T) {
	skipHarness(t)
	t.Setenv("GROK_HOOK_NAME", "")
	t.Setenv("GROK_HOOK_EVENT", "")
	for _, tc := range []struct {
		command, session, tool string
		ok                     bool
	}{
		{"/opt/agm list", "c", "Bash", true}, {"/opt/agm list --all", "c", "Bash", true}, {"/opt/agm send bob hi", "c", "Bash", true}, {"/opt/agm ask bob 'why?'", "c", "Bash", true},
		{"/opt/agm reply bob 0123456789abcdef yes", "c", "Bash", true}, {"/opt/agm inbox", "c", "Bash", true}, {"/opt/agm whoami", "c", "Bash", true},
		{"agm list", "c", "Bash", false}, {"/opt/agm list && echo no", "c", "Bash", false},
		{"/opt/agm list > file", "c", "Bash", false}, {"/opt/agm list", "c", "Read", false}, {"/opt/agm list", "", "Bash", false},
	} {
		var out strings.Builder
		h := hookClient{out: &out, bin: "/opt/agm", call: func(op string, _, _ any) error {
			t.Fatalf("PreToolUse contacted the daemon: %s", op)
			return nil
		}}
		payload, _ := json.Marshal(map[string]any{"session_id": tc.session, "hook_event_name": "PreToolUse",
			"tool_name": tc.tool, "tool_input": map[string]string{"command": tc.command}})
		claudeHook(h, strings.NewReader(string(payload)), &out, false)
		const allow = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}`
		if want := map[bool]string{true: allow}[tc.ok]; strings.TrimSpace(out.String()) != want {
			t.Fatalf("%+v: approval = %q", tc, out.String())
		}
	}
}

// The installed hook command, run as Claude Code runs it, by Git Bash and PowerShell on Windows,
// under a profile path with a space and non-ASCII letters, reaches the daemon.
func TestClaudeHookRunsInTheShells(t *testing.T) {
	type shell struct{ name, flag string }
	shells := []shell{{"sh", "-c"}}
	if runtime.GOOS == "windows" {
		shells = []shell{{`C:\Program Files\Git\bin\bash.exe`, "-c"}, {"powershell", "-Command"}}
	}
	home := filepath.Join(socketDir(t), "Ali Ağ")
	requireOK(t, mesh.EnsurePrivateDir(home))
	setHome(t, home)
	t.Setenv("AGM_SOCKET", "")
	// This test binary runs as agm: by its path on Unix, through PATH as agm.exe on Windows.
	test, err := os.Executable()
	requireOK(t, err)
	bin := filepath.Join(socketDir(t), "agm")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	writeFixture(t, bin, readFixture(t, test), 0o755)
	t.Setenv("PATH", filepath.Dir(bin)+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AGM_TEST_CLI", filepath.Join(socketDir(t), "pid"))
	requireOK(t, new(installer).claudeInstall(home, bin, true))
	var settings struct {
		Hooks map[string][]struct{ Hooks []struct{ Command string } }
	}
	requireOK(t, json.Unmarshal([]byte(readFixture(t, filepath.Join(home, ".claude", "settings.json"))), &settings))
	if _, ok := settings.Hooks["PreToolUse"]; ok == (runtime.GOOS == "windows") {
		t.Fatalf("PreToolUse installed: %v, on %s", ok, runtime.GOOS)
	}
	command := settings.Hooks["UserPromptSubmit"][0].Hooks[0].Command
	d, err := mesh.Start(socketPath(), filepath.Dir(socketPath()))
	requireOK(t, err)
	t.Cleanup(func() { _ = d.Close() })
	for i, sh := range shells {
		session := fmt.Sprintf("shell-%d", i)
		cmd := exec.Command(sh.name, sh.flag, command)
		cmd.Stdin = strings.NewReader(`{"session_id":"` + session + `","hook_event_name":"UserPromptSubmit"}`)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s ran %q: %v %s", sh.name, command, err, out)
		}
		var out strings.Builder
		requireOK(t, runCLI(session, []string{"whoami"}, &out))
		if !strings.HasPrefix(out.String(), "claude") {
			t.Fatalf("%s: the hook did not register %s: %q", sh.name, session, out.String())
		}
	}
}

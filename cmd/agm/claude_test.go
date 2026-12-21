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
	"time"

	"github.com/alpertarhan/agent-mesh/internal/integrations"
	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

func TestClaudeDelivery(t *testing.T) {
	for _, tc := range []struct {
		event, source, notice, state, grok, agent string
		wait, skip, empty                         bool
	}{
		{event: "SessionStart", source: "compact"},
		{event: "SessionStart", source: "compact", agent: "sub-1", skip: true},
		{event: "PostToolUse", state: "busy", agent: "sub-1", skip: true},
		{event: "UserPromptSubmit", state: "busy", agent: "teammate-1", skip: true},
		{event: "UserPromptSubmit", state: "busy"},
		{event: "UserPromptSubmit", state: "busy", empty: true},
		{event: "PostToolUse", state: "busy"},
		{event: "PostToolBatch", state: "busy"},
		{event: "PostToolBatch", state: "busy", agent: "sub-1", skip: true},
		{event: "PermissionRequest", state: "waiting"},
		{event: "Notification", notice: "elicitation_dialog", state: "waiting"},
		{event: "Notification", notice: "elicitation_url_dialog", state: "waiting"},
		{event: "Notification", notice: "agent_needs_input", state: "waiting"},
		{event: "Stop", state: "idle"},
		{event: "Stop", state: "idle", agent: "sub-1", skip: true},
		{event: "StopFailure", state: "idle"},
		{event: "StopFailure", state: "idle", agent: "sub-1", skip: true},
		{event: "Interrupt", source: "user", state: "idle"},
		{event: "SessionEnd"},
		{event: "SessionEnd", agent: "sub-1", skip: true},
		{event: "Stop", wait: true},
		{event: "Stop", wait: true, empty: true},
		{event: "Stop", wait: true, agent: "sub-1", skip: true},
		{event: "Stop", wait: true, skip: true, grok: "GROK_HOOK_NAME"},
		{event: "UserPromptSubmit", skip: true, grok: "GROK_HOOK_EVENT"},
	} {
		t.Run(tc.event+"/"+tc.source+"/"+tc.agent, func(t *testing.T) {
			t.Setenv("GROK_HOOK_EVENT", "")
			t.Setenv("GROK_HOOK_NAME", "")
			if tc.grok != "" {
				t.Setenv(tc.grok, tc.event)
			}
			var out, errOut strings.Builder
			var ops []string
			var acked []string
			h := hookClient{out: &out, bin: "agm"}
			h.call = func(op string, p, result any) error {
				ops = append(ops, op)
				switch op {
				case "hello":
					req := p.(helloParams)
					harness := "claude"
					if tc.event == "SessionEnd" || tc.wait {
						harness = ""
					}
					if req.State != tc.state || req.Session != "c-1" || req.Harness != harness || tc.agent != "" && req.Intro {
						t.Fatalf("hello = %+v", req)
					}
					*result.(*identity) = identity{Name: "claude-agent"}
				case "inbox":
					req := p.(inboxParams)
					if (tc.wait && (req.WaitMS != 55*60*1000 || !req.IdleOnly)) || (!tc.wait && (req.WaitMS != 0 || req.IdleOnly)) {
						t.Fatalf("inbox params = %+v (wait=%v)", req, tc.wait)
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
				"session_id": "c-1", "hook_event_name": tc.event, "source": tc.source, "notification_type": tc.notice, "agent_id": tc.agent,
			})
			status := claudeHook(h, strings.NewReader(string(payload)), &errOut, tc.wait)
			if tc.skip {
				if len(ops) != 0 || out.Len()+errOut.Len()+status != 0 {
					t.Fatalf("Claude handled an unrelated hook: %v, %d", ops, status)
				}
				return
			}
			// A subagent's hook leaves the mail queued, unread and unacked, for the main agent's next hook.
			deliver := tc.agent == "" && (tc.wait || tc.event == "SessionStart" || tc.event == "UserPromptSubmit" || tc.event == "PostToolUse" || tc.event == "PostToolBatch")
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
				strings.Count(ctx, peerMailNote) != 1 ||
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
	t.Setenv("PATH", home)
	writeFixture(t, filepath.Join(home, "claude"), "#!/bin/sh\necho '2.1.335 (Claude Code)'\n", 0o700)
	path := filepath.Join(home, ".claude", "settings.json")
	const original = `{"hooks":{"SessionStart":[{"matcher":"x","hooks":[{"type":"command","command":"/old/agm hook claude"},{"type":"command","command":"foreign-hook && check"},{"type":"command","command":"/usr/bin/other hook claude"}]}]},"permissions":{"allow":["Bash(ls:*)","Bash(agm *)","Bash(/old/agm:*)","Bash(agm restart *)","Bash(agm watch)","Bash(agm send *)","Bash(agm whoami)","Bash(agm resolve)","fish(agm list)","Bash(other list)","Bash(agm unknown)","Bash(agm list x)","Bash(agm listx"]},"theme":"auto"}`
	writeFixture(t, path, original, 0o600)

	for _, bin := range []string{"/old/agm", "/old/agm", "/new/agm"} {
		requireOK(t, new(installer).claudeInstall(home, bin, true))
	}
	installed := readFixture(t, path)
	for _, want := range []string{`"PermissionRequest"`, `"StopFailure"`, `"Interrupt"`, `"asyncRewake": true`, "/new/agm hook claude --wait",
		`"matcher": "Bash"`, `"if": "Bash(/new/agm *)"`, "Bash(agm restart *)", "foreign-hook && check"} {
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
	for _, removed := range []string{"PermissionRequest", "StopFailure", "asyncRewake", `"if":`, "agm send", "agm whoami", "agm resolve", "agm hook claude"} {
		if strings.Contains(got, removed) {
			t.Errorf("uninstall left %q", removed)
		}
	}
	writeFixture(t, path, `{"permissions":{"allow":["Bash(agm list)"]}}`, 0o600)
	if err := new(installer).claudeInstall(home, "", false); err != nil || strings.Contains(readFixture(t, path), "agm list") {
		t.Fatalf("uninstall kept a legacy rule: %v", err)
	}
}

func TestClaudeHookVersions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("PATH", home)
	path := filepath.Join(home, ".claude", "settings.json")
	writeFixture(t, path, `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"foreign-stop"}]}]}}`, 0o600)

	setVersion := func(ver string) {
		claudeBin := filepath.Join(home, "claude")
		if runtime.GOOS == "windows" {
			claudeBin = filepath.Join(home, "claude.cmd")
		}
		if ver == "" {
			_ = os.Remove(claudeBin)
			return
		}
		if runtime.GOOS == "windows" {
			writeFixture(t, claudeBin, "@if \"%1\"==\"--version\" echo "+ver+"\r\n", 0o700)
		} else {
			writeFixture(t, claudeBin, "#!/bin/sh\n[ \"$1\" = --version ] && echo '"+ver+" (Claude Code)'\n", 0o700)
		}
	}

	type hookEntry struct {
		Type        string `json:"type"`
		Command     string `json:"command"`
		If          string `json:"if"`
		Timeout     int    `json:"timeout"`
		AsyncRewake bool   `json:"asyncRewake"`
	}
	type settingsDoc struct {
		Hooks map[string][]struct {
			Matcher string      `json:"matcher"`
			Hooks   []hookEntry `json:"hooks"`
		} `json:"hooks"`
	}

	for _, tc := range []struct {
		version                                       string
		rewake, stopFailure, ifCond, batch, interrupt bool
	}{
		{"", false, false, false, false, false}, // claude missing from PATH -> nil version
		{"unknown", false, false, false, false, false},
		{"2.1.68", false, false, false, false, false},
		{"2.1.69", true, false, false, false, false},
		{"2.1.77", true, false, false, false, false},
		{"2.1.78", true, true, false, false, false},
		{"2.1.84", true, true, false, false, false},
		{"2.1.85", true, true, true, false, false},
		{"2.1.117", true, true, true, false, false},
		{"2.1.118", true, true, true, true, false},
		{"2.1.334", true, true, true, true, false},
		{"2.1.335", true, true, true, true, true},
		{"2.2.0", true, true, true, true, true},
		// Downgrade strips each gated feature cleanly, including --wait on < 2.1.69 and nil.
		{"2.1.84", true, true, false, false, false},
		{"2.1.77", true, false, false, false, false},
		{"2.1.68", false, false, false, false, false},
		{"", false, false, false, false, false},
	} {
		setVersion(tc.version)
		requireOK(t, new(installer).claudeInstall(home, testBin, true))
		raw := readFixture(t, path)
		var cfg settingsDoc
		requireOK(t, json.Unmarshal([]byte(raw), &cfg))

		// Foreign Stop hook must survive every upgrade and downgrade.
		if !strings.Contains(raw, `"foreign-stop"`) {
			t.Fatalf("version %q removed foreign Stop hook: %s", tc.version, raw)
		}
		_, hasBatch := cfg.Hooks["PostToolBatch"]
		_, hasPost := cfg.Hooks["PostToolUse"]
		_, hasInterrupt := cfg.Hooks["Interrupt"]
		_, hasStopFailure := cfg.Hooks["StopFailure"]
		if hasBatch != tc.batch || hasPost == tc.batch || hasInterrupt != tc.interrupt || hasStopFailure != tc.stopFailure {
			t.Errorf("version %q events: batch=%v post=%v interrupt=%v stopFailure=%v, want batch=%v interrupt=%v stopFailure=%v",
				tc.version, hasBatch, hasPost, hasInterrupt, hasStopFailure, tc.batch, tc.interrupt, tc.stopFailure)
		}

		// Verify Stop sync + asyncRewake (--wait) handler count and fields.
		hasRewake, hasWaitCmd := false, false
		for _, g := range cfg.Hooks["Stop"] {
			for _, h := range g.Hooks {
				if h.AsyncRewake {
					hasRewake = true
					if h.Timeout != 3600 {
						t.Errorf("version %q asyncRewake timeout = %d, want 3600", tc.version, h.Timeout)
					}
				}
				if strings.HasSuffix(h.Command, " --wait") {
					hasWaitCmd = true
				}
			}
		}
		if hasRewake != tc.rewake || hasWaitCmd != tc.rewake {
			t.Errorf("version %q Stop --wait: rewake=%v waitCmd=%v, want %v (raw=%s)", tc.version, hasRewake, hasWaitCmd, tc.rewake, raw)
		}

		// Verify PreToolUse "if" condition on Unix.
		if runtime.GOOS != "windows" {
			pre := cfg.Hooks["PreToolUse"]
			if len(pre) != 1 || len(pre[0].Hooks) != 1 {
				t.Fatalf("version %q PreToolUse = %+v", tc.version, pre)
			}
			wantIf := ""
			if tc.ifCond {
				wantIf = fmt.Sprintf("Bash(%s *)", agmCommand(testBin))
			}
			if pre[0].Hooks[0].If != wantIf {
				t.Errorf("version %q PreToolUse if = %q, want %q", tc.version, pre[0].Hooks[0].If, wantIf)
			}
		}
	}

	// Install on 2.1.335, then remove claude from PATH and uninstall: everything including --wait, StopFailure, and "if" goes.
	setVersion("2.1.335")
	requireOK(t, new(installer).claudeInstall(home, testBin, true))
	setVersion("")
	requireOK(t, new(installer).claudeInstall(home, testBin, false))
	after := readFixture(t, path)
	for _, removed := range []string{"asyncRewake", "--wait", "StopFailure", "PostToolBatch", "Interrupt", `"if":`, "hook claude"} {
		if strings.Contains(after, removed) {
			t.Errorf("uninstall with missing claude left %q: %s", removed, after)
		}
	}
	if !strings.Contains(after, `"foreign-stop"`) {
		t.Fatalf("uninstall removed foreign Stop hook: %s", after)
	}

	// Unsafe path falls back via agmCommand(bin) to "Bash(agm *)" in "if".
	if runtime.GOOS != "windows" {
		setVersion("2.1.85")
		spaceHome := t.TempDir()
		requireOK(t, new(installer).claudeInstall(spaceHome, "/opt/my agm", true))
		var cfg settingsDoc
		requireOK(t, json.Unmarshal([]byte(readFixture(t, filepath.Join(spaceHome, ".claude", "settings.json"))), &cfg))
		if got := cfg.Hooks["PreToolUse"][0].Hooks[0].If; got != "Bash(agm *)" {
			t.Fatalf("unsafe-path PreToolUse if = %q, want %q", got, "Bash(agm *)")
		}
	}
}

func TestClaudeWindowsStripsPreToolUse(t *testing.T) {
	// Verify Windows marks PreToolUse as removeOnly so reinstall and uninstall strip Unix-synced hooks.
	for _, tc := range []struct {
		name    string
		add     bool
		version []int
		foreign bool
	}{
		{name: "reinstall/2.1.335/with-foreign", add: true, version: []int{2, 1, 335}, foreign: true},
		{name: "reinstall/nil/only-ours", add: true, version: nil, foreign: false},
		{name: "uninstall/with-foreign", add: false, version: nil, foreign: true},
		{name: "uninstall/only-ours", add: false, version: nil, foreign: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events, stopWait := claudeEventsFor("windows", `C:\Users\Ali\bin\agm.exe`, tc.version, tc.add)
			spec, ok := events["PreToolUse"]
			if !ok || !spec.removeOnly || spec.ifCond != "" {
				t.Fatalf("windows PreToolUse spec = %+v (present=%v), want removeOnly=true, ifCond=\"\"", spec, ok)
			}
			var raw string
			if tc.foreign {
				raw = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/usr/local/bin/agm hook claude","if":"Bash(/usr/local/bin/agm *)","timeout":30},{"type":"command","command":"foreign-guard","timeout":5}]}]}}`
			} else {
				raw = `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/usr/local/bin/agm hook claude","if":"Bash(/usr/local/bin/agm *)","timeout":30}]}]}}`
			}
			var doc jsonConfig
			requireOK(t, json.Unmarshal([]byte(raw), &doc))
			changed, err := editEvents(doc, "hooks", "claude", `C:\Users\Ali\bin\agm.exe`, tc.add, stopWait, events)
			requireOK(t, err)
			if !changed {
				t.Fatal("expected PreToolUse removal to report changed")
			}
			var hooks map[string][]struct {
				Matcher string
				Hooks   []struct{ Command string }
			}
			if doc["hooks"] != nil {
				requireOK(t, json.Unmarshal(doc["hooks"], &hooks))
			}
			if tc.foreign {
				pre := hooks["PreToolUse"]
				if len(pre) != 1 || len(pre[0].Hooks) != 1 || pre[0].Hooks[0].Command != "foreign-guard" {
					t.Fatalf("PreToolUse = %+v, want only foreign-guard", pre)
				}
			} else if _, exists := hooks["PreToolUse"]; exists {
				t.Fatalf("PreToolUse key left behind: %+v", hooks["PreToolUse"])
			}
		})
	}

	// On Windows itself, also verify claudeInstall end-to-end strips a Unix-synced PreToolUse entry.
	if runtime.GOOS == "windows" {
		for _, add := range []bool{true, false} {
			home := t.TempDir()
			t.Setenv("PATH", home)
			path := filepath.Join(home, ".claude", "settings.json")
			writeFixture(t, path, `{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"/usr/local/bin/agm hook claude","if":"Bash(/usr/local/bin/agm *)","timeout":30},{"type":"command","command":"foreign-guard","timeout":5}]}]}}`, 0o600)
			requireOK(t, new(installer).claudeInstall(home, testBin, add))
			got := readFixture(t, path)
			if strings.Contains(got, "/usr/local/bin/agm hook claude") || !strings.Contains(got, "foreign-guard") {
				t.Fatalf("add=%v did not strip Unix PreToolUse cleanly: %s", add, got)
			}
		}
	}
}

func TestClaudeWaitCancelledOnBusy(t *testing.T) {
	t.Setenv("AGM_NAME", "")
	t.Setenv("GROK_HOOK_NAME", "")
	t.Setenv("GROK_HOOK_EVENT", "")
	sock := filepath.Join(socketDir(t), "agm.sock")
	t.Setenv("AGM_SOCKET", sock)
	d, err := mesh.Start(sock, filepath.Dir(sock))
	requireOK(t, err)
	t.Cleanup(func() { _ = d.Close() })

	runClaudeHook := func(payload string) string {
		c, err := dialMesh(time.Now().Add(5 * time.Second))
		requireOK(t, err)
		defer func() { _ = c.Close() }()
		requireOK(t, c.SetDeadline(time.Now().Add(5*time.Second)))
		var out, errOut strings.Builder
		claudeHook(hookClient{call: c.call, out: &out, bin: "agm"}, strings.NewReader(payload), &errOut, false)
		return out.String()
	}
	// Register session (consuming intro) and transition to idle via Stop.
	runClaudeHook(`{"session_id":"claude-s1","hook_event_name":"SessionStart"}`)
	runClaudeHook(`{"session_id":"claude-s1","hook_event_name":"Stop"}`)

	// Start Stop --wait connected directly to the live daemon.
	waitClient, err := dialMesh(time.Now().Add(5 * time.Second))
	requireOK(t, err)
	t.Cleanup(func() { _ = waitClient.Close() })
	requireOK(t, waitClient.SetDeadline(time.Now().Add(5*time.Second)))

	waitStarted := make(chan struct{})
	waitDone := make(chan int, 1)
	var waitOut, waitErr strings.Builder
	waitHook := hookClient{out: &waitOut, bin: "agm", call: func(method string, params, result any) error {
		if method == "inbox" {
			close(waitStarted)
		}
		return waitClient.call(method, params, result)
	}}
	go func() {
		waitDone <- claudeHook(waitHook, strings.NewReader(`{"session_id":"claude-s1","hook_event_name":"Stop"}`), &waitErr, true)
	}()

	<-waitStarted
	select {
	case st := <-waitDone:
		t.Fatalf("claude Stop --wait exited with %d while session was idle", st)
	case <-time.After(50 * time.Millisecond):
	}

	// UserPromptSubmit sets State: "busy", cancelling the IdleOnly waiter cleanly.
	runClaudeHook(`{"session_id":"claude-s1","hook_event_name":"UserPromptSubmit"}`)

	select {
	case st := <-waitDone:
		if st != 0 || waitErr.Len() != 0 {
			t.Fatalf("cancelled Stop --wait returned status %d, stderr %q", st, waitErr.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("claude Stop --wait was not cancelled when session became busy")
	}

	// Mail arriving mid-turn is delivered by PostToolUse with peerMailNote fallback.
	peer, err := dialMesh(time.Now().Add(5 * time.Second))
	requireOK(t, err)
	t.Cleanup(func() { _ = peer.Close() })
	requireOK(t, peer.SetDeadline(time.Now().Add(5*time.Second)))
	requireOK(t, peer.call("hello", helloParams{Protocol: 3, Session: "peer-1", Harness: "claude", Name: "peer"}, nil))
	requireOK(t, peer.call("send", map[string]any{"to": "claude", "body": "mid-turn msg"}, nil))

	postOut := runClaudeHook(`{"session_id":"claude-s1","hook_event_name":"PostToolUse"}`)
	var r struct {
		HookSpecificOutput struct{ HookEventName, AdditionalContext string }
	}
	requireOK(t, json.Unmarshal([]byte(postOut), &r))
	if r.HookSpecificOutput.HookEventName != "PostToolUse" ||
		!strings.HasPrefix(r.HookSpecificOutput.AdditionalContext, peerMailNote) ||
		!strings.Contains(r.HookSpecificOutput.AdditionalContext, "mid-turn msg") {
		t.Fatalf("PostToolUse delivery = %+v", r.HookSpecificOutput)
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
	bin := agmOnPATH(t)
	path := os.Getenv("PATH")
	t.Setenv("PATH", filepath.Dir(bin))
	requireOK(t, new(installer).claudeInstall(home, bin, true))
	t.Setenv("PATH", path)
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

// On Windows the lines an agent is given to run, the skill's send line and the hooks' reply hint,
// keep eight bodies byte for byte in both shells, each quoted by the skill's rule for it.
func TestWindowsLinesKeepBodiesInTheShells(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Git Bash and PowerShell on Windows")
	}
	home := filepath.Join(socketDir(t), "Ali Ağ")
	requireOK(t, mesh.EnsurePrivateDir(home))
	setHome(t, home)
	t.Setenv("AGM_SOCKET", "")
	bin := agmOnPATH(t)
	d, err := mesh.Start(socketPath(), filepath.Dir(socketPath()))
	requireOK(t, err)
	t.Cleanup(func() { _ = d.Close() })
	name := map[string]string{}
	for _, session := range []string{"rx", "tx"} {
		hook := exec.Command(bin, "hook", "claude")
		hook.Stdin = strings.NewReader(`{"session_id":"` + session + `","hook_event_name":"SessionStart"}`)
		requireOK(t, hook.Run())
		var out strings.Builder
		requireOK(t, runCLI(session, []string{"whoami"}, &out))
		name[session] = strings.TrimSpace(out.String())
	}
	skill := integrations.Find("claude-skill").Render(bin)
	var send string
	for _, line := range strings.Split(skill, "\n") {
		if strings.HasPrefix(line, "agm send ") {
			send, _, _ = strings.Cut(line, "#")
		}
	}
	c, err := dialMesh(time.Now().Add(5 * time.Second))
	requireOK(t, err)
	requireOK(t, c.call("hello", helloParams{Protocol: 3, Session: "rx"}, nil))
	var asked struct{ ID string }
	requireOK(t, c.call("send", map[string]any{"to": name["tx"], "body": "question", "ask": true}, &asked))
	_ = c.Close()
	hint := strings.TrimPrefix(strings.TrimSpace(strings.SplitAfter(messageText(message{ID: asked.ID, From: name["rx"], Ask: true}, bin), "\n")[2]), "To reply: ")
	lines := map[string]string{ // each run as tx, to rx, with the body in place of the placeholder
		"skill send": strings.Replace(strings.Replace(strings.TrimSpace(send), "<name>", name["rx"], 1), "'<text>'", "BODY", 1),
		"reply hint": strings.Replace(hint, "'<answer>'", "BODY", 1),
	}
	type shell struct {
		path, flag, prefix, apostrophe string
	}
	shells := map[string]shell{ // the skill's rule for each
		"Git Bash": {`C:\Program Files\Git\bin\bash.exe`, "-c", "MSYS_NO_PATHCONV=1 ", `'"'"'`},
		"pwsh":     {"pwsh", "-Command", "", "''"},
	}
	bodies := []string{"/review done", `C:\work\a b`, `a "quoted" word`, "ağ üç şık", "$HOME and $(echo x)", "--file=/x", "tick ` here", "don't"}
	for sh, how := range shells {
		for what, line := range lines {
			if !strings.HasPrefix(line, "agm ") || !strings.Contains(line, "BODY") {
				t.Fatalf("%s: unexpected line %q", what, line)
			}
			for _, body := range bodies {
				quoted := "'" + strings.ReplaceAll(body, "'", how.apostrophe) + "'"
				run := how.prefix + strings.Replace(strings.Replace(line, "BODY", quoted, 1), "agm ", "agm -as tx ", 1)
				out, err := exec.Command(how.path, how.flag, run).CombinedOutput()
				if err != nil {
					t.Fatalf("%s, %s %q: %v %s", sh, what, run, err, out)
				}
				var inbox strings.Builder
				requireOK(t, runCLI("rx", []string{"inbox"}, &inbox))
				if want := "\n  " + body + "\n"; !strings.Contains(inbox.String(), want) {
					t.Errorf("%s, %s: %q arrived as %q", sh, what, body, inbox.String())
				}
			}
		}
	}
}

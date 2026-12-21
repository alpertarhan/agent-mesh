package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

func TestZcodeHook(t *testing.T) {
	skipHarness(t)
	const introName = "zcode-agent"
	t.Setenv("AGM_NAME", "custom-z")
	messages := []message{
		{ID: "0123456789abcdef0123456789abcdef", From: "peer", Body: "question\nsecond line", Ask: true},
		{ID: "fedcba9876543210fedcba9876543210", From: "peer", Body: "answer", ReplyTo: "0123456789abcdef0123456789abcdef"},
	}
	for _, tc := range []struct {
		name, event, source, state string
		ttl                        int
		wantHelloIntro, meIntro    bool
		mail                       []message
		ops                        []string
	}{
		{name: "SessionStart/startup", event: "SessionStart", source: "startup", state: "idle", wantHelloIntro: true, meIntro: true, mail: messages, ops: []string{"hello"}},
		{name: "SessionStart/compact", event: "SessionStart", source: "compact", state: "", wantHelloIntro: true, meIntro: false, mail: messages, ops: []string{"hello"}},
		{name: "UserPromptSubmit/empty", event: "UserPromptSubmit", state: "busy", ttl: 300, wantHelloIntro: true, ops: []string{"hello", "inbox"}},
		{name: "UserPromptSubmit/mail", event: "UserPromptSubmit", state: "busy", ttl: 300, wantHelloIntro: true, mail: messages, ops: []string{"hello", "inbox", "ack"}},
		{name: "UserPromptSubmit/fallback-intro", event: "UserPromptSubmit", state: "busy", ttl: 300, wantHelloIntro: true, meIntro: true, mail: messages, ops: []string{"hello", "inbox", "ack"}},
		{name: "PostToolUse/empty", event: "PostToolUse", state: "busy", ttl: 300, wantHelloIntro: true, ops: []string{"hello", "inbox"}},
		{name: "PostToolUse/mail", event: "PostToolUse", state: "busy", ttl: 300, wantHelloIntro: true, mail: messages, ops: []string{"hello", "inbox", "ack"}},
		{name: "PostToolUseFailure/mail", event: "PostToolUseFailure", state: "busy", ttl: 300, wantHelloIntro: true, mail: messages, ops: []string{"hello", "inbox", "ack"}},
		{name: "PermissionRequest", event: "PermissionRequest", state: "waiting", mail: messages, ops: []string{"hello"}},
		{name: "Stop", event: "Stop", state: "idle", mail: messages, ops: []string{"hello"}},
		{name: "SessionEnd/ignored", event: "SessionEnd", mail: messages},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			var ops []string
			call := func(method string, params, result any) error {
				ops = append(ops, method)
				switch method {
				case "hello":
					p := params.(helloParams)
					if p.Protocol != 3 || p.Session != "z-1" || p.Harness != "zcode" ||
						p.Name != "custom-z" || p.State != tc.state || p.TTL != tc.ttl || p.Intro != tc.wantHelloIntro {
						t.Fatalf("hello: %+v", p)
					}
					*result.(*identity) = identity{Session: "z-1", Name: introName, Intro: tc.meIntro}
				case "inbox":
					result.(*inboxResult).Messages = tc.mail
				case "ack":
					wantIDs := []string{messages[0].ID, messages[1].ID}
					if got := params.(ackParams).IDs; !slices.Equal(got, wantIDs) || !strings.Contains(out.String(), "answer") {
						t.Fatalf("ack %v before showing the messages: %q", got, out.String())
					}
				}
				return nil
			}
			h := hookClient{call: call, out: &out, bin: "/opt/agm"}
			payload, _ := json.Marshal(map[string]string{
				"hook_event_name": tc.event,
				"session_id":      "z-1",
				"source":          tc.source,
			})
			zcodeHook(h, strings.NewReader(string(payload)))
			if !slices.Equal(ops, tc.ops) {
				t.Fatalf("ops = %v, want %v", ops, tc.ops)
			}
			s := out.String()
			wantIntro := tc.meIntro || tc.event == "SessionStart"
			wantAck := slices.Contains(tc.ops, "ack")
			if !wantIntro && !wantAck {
				if s != "" {
					t.Fatalf("non-delivery printed %q", s)
				}
				return
			}
			gotEvent, ctx := decodeHookContext(t, s)
			if gotEvent != tc.event {
				t.Fatalf("hookEventName = %q, want %q", gotEvent, tc.event)
			}
			if strings.Contains(ctx, introName) != wantIntro {
				t.Fatalf("intro presence mismatch (want %v): %q", wantIntro, ctx)
			}
			if strings.Contains(ctx, "start /opt/agm inbox --wait as a background command now") != wantIntro {
				t.Fatalf("wake hint mismatch (want %v): %q", wantIntro, ctx)
			}
			if strings.Count(ctx, peerMailNote) != 1 {
				t.Fatalf("expected exactly one peerMailNote, got %q", ctx)
			}
			if wantAck {
				if !wantIntro && !strings.HasPrefix(ctx, peerMailNote) {
					t.Fatalf("missing peerMailNote fallback prefix: %q", ctx)
				}
				for _, want := range []string{
					"agm question " + messages[0].ID + " from peer:",
					"\n  question\n  second line",
					"To reply: /opt/agm reply " + messages[0].ID + " '<answer>'\n",
					"in reply to " + messages[0].ID,
				} {
					if !strings.Contains(ctx, want) {
						t.Errorf("additionalContext missing %q: %q", want, ctx)
					}
				}
			}
		})
	}
}

func TestZcodeSingleIntroAndSessionBinding(t *testing.T) {
	skipHarness(t)
	dir := socketDir(t)
	sock := filepath.Join(dir, "s")
	t.Setenv("AGM_SOCKET", sock)
	t.Setenv("AGM_NAME", "z-worker")
	d, err := mesh.Start(sock, dir)
	requireOK(t, err)
	defer d.Close()

	// Seed a peer and queue mail for z-worker after SessionStart.
	peer, err := dialMesh(time.Now().Add(5 * time.Second))
	requireOK(t, err)
	defer peer.Close()
	requireOK(t, peer.call("hello", helloParams{Protocol: 3, Session: "peer-1", Harness: "pi", Name: "peer"}, nil))

	runEvent := func(payload string) string {
		c, err := dialMesh(time.Now().Add(5 * time.Second))
		requireOK(t, err)
		defer c.Close()
		var out strings.Builder
		h := hookClient{out: &out, bin: "/opt/agm", call: c.call}
		zcodeHook(h, strings.NewReader(payload))
		return out.String()
	}

	// 1. SessionStart registers idle and injects intro once without draining mail.
	startOut := runEvent(`{"hook_event_name":"SessionStart","session_id":"zc-1","source":"startup"}`)
	ev, ctx := decodeHookContext(t, startOut)
	if ev != "SessionStart" || !strings.Contains(ctx, "You are z-worker on agm.") || !strings.Contains(ctx, "inbox --wait") {
		t.Fatalf("SessionStart output: event=%q ctx=%q", ev, ctx)
	}

	// Queue a message while session is idle before Turn 1.
	requireOK(t, peer.call("send", map[string]string{"to": "z-worker", "body": "turn one mail"}, nil))

	// 2. Turn 1 UserPromptSubmit must NOT repeat intro, and must deliver & ack the queued mail with peerMailNote.
	turnOut := runEvent(`{"hook_event_name":"UserPromptSubmit","session_id":"zc-1"}`)
	ev, ctx = decodeHookContext(t, turnOut)
	if ev != "UserPromptSubmit" || strings.Contains(ctx, "You are z-worker") ||
		!strings.HasPrefix(ctx, peerMailNote) || !strings.Contains(ctx, "turn one mail") {
		t.Fatalf("Turn 1 output: event=%q ctx=%q", ev, ctx)
	}

	// 3. Subsequent PostToolUse with no new mail produces empty output.
	if empty := runEvent(`{"hook_event_name":"PostToolUse","session_id":"zc-1","tool_name":"Bash"}`); empty != "" {
		t.Fatalf("empty PostToolUse output = %q", empty)
	}

	// 4. ZCODE_SESSION_ID binds CLI commands to the registered ZCode session.
	for _, v := range sessionEnvVars {
		t.Setenv(v, "")
	}
	t.Setenv("ZCODE_SESSION_ID", "zc-1")
	var who strings.Builder
	requireOK(t, runCLI("", []string{"whoami"}, &who))
	if who.String() != "z-worker\n" {
		t.Fatalf("whoami via ZCODE_SESSION_ID = %q, want %q", who.String(), "z-worker\n")
	}
}

func TestZcodePreToolUseAllow(t *testing.T) {
	skipHarness(t)
	const wantAllow = `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}` + "\n"
	for _, tc := range []struct {
		name    string
		bin     string
		session string
		tool    string
		cmd     string
		allow   bool
	}{
		{"list", "/opt/agm", "z-1", "Bash", "/opt/agm list", true},
		{"send", "/opt/agm", "z-1", "Bash", "/opt/agm send peer 'hello world'", true},
		{"ask", "/opt/agm", "z-1", "Bash", "/opt/agm ask --async peer 'status?'", true},
		{"reply", "/opt/agm", "z-1", "Bash", "/opt/agm reply 0123456789abcdef0123456789abcdef 'done'", true},
		{"inbox wait", "/opt/agm", "z-1", "Bash", "/opt/agm inbox --wait", true},
		{"whoami", "/opt/agm", "z-1", "Bash", "/opt/agm whoami", true},
		{"self -as", "/opt/agm", "z-1", "Bash", "/opt/agm -as z-1 send peer hi", true},
		{"wrong -as", "/opt/agm", "z-1", "Bash", "/opt/agm -as other send peer hi", false},
		{"shell semicolon", "/opt/agm", "z-1", "Bash", "/opt/agm list; rm -rf /", false},
		{"shell chain", "/opt/agm", "z-1", "Bash", "/opt/agm list && id", false},
		{"cmd sub", "/opt/agm", "z-1", "Bash", `/opt/agm send peer "$(id)"`, false},
		{"install verb", "/opt/agm", "z-1", "Bash", "/opt/agm install", false},
		{"daemon verb", "/opt/agm", "z-1", "Bash", "/opt/agm daemon", false},
		{"rename verb", "/opt/agm", "z-1", "Bash", "/opt/agm rename bob", false},
		{"other command", "/opt/agm", "z-1", "Bash", "ls -la", false},
		{"non-Bash tool", "/opt/agm", "z-1", "Write", "/opt/agm list", false},
		{"bin with spaces", "/opt/my tools/agm", "z-1", "Bash", "/opt/my tools/agm list", false},
		{"subagent", "/opt/agm", "subagent_9", "Bash", "/opt/agm list", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			h := hookClient{
				out: &out, bin: tc.bin,
				call: func(method string, _, _ any) error {
					t.Fatalf("PreToolUse must not call daemon (%s)", method)
					return nil
				},
			}
			payload, _ := json.Marshal(map[string]any{
				"hook_event_name": "PreToolUse",
				"session_id":      tc.session,
				"tool_name":       tc.tool,
				"tool_input":      map[string]string{"command": tc.cmd},
			})
			zcodeHook(h, strings.NewReader(string(payload)))
			want := ""
			if tc.allow {
				want = wantAllow
			}
			if out.String() != want {
				t.Fatalf("output = %q, want %q", out.String(), want)
			}
		})
	}
}

func TestZcodeSubagentGuard(t *testing.T) {
	for _, tc := range []struct {
		name, session, agentID string
	}{
		{"subagent_prefix", "subagent_42", ""},
		{"agent_id", "z-parent", "child-1"},
		{"empty_session", "", ""},
	} {
		for _, event := range zcodeEvents.names() {
			t.Run(tc.name+"/"+event, func(t *testing.T) {
				var out strings.Builder
				h := hookClient{
					out: &out, bin: "/opt/agm",
					call: func(method string, _, _ any) error {
						t.Fatalf("%s/%s must not call %s", tc.name, event, method)
						return nil
					},
				}
				payload, _ := json.Marshal(map[string]any{
					"hook_event_name": event,
					"session_id":      tc.session,
					"agent_id":        tc.agentID,
					"tool_name":       "Bash",
					"tool_input":      map[string]string{"command": "/opt/agm list"},
				})
				zcodeHook(h, strings.NewReader(string(payload)))
				if out.Len() != 0 {
					t.Fatalf("unexpected output %q", out.String())
				}
			})
		}
	}
}

func TestZcodeBudgetAndFailedOutput(t *testing.T) {
	for _, bad := range []bool{false, true} {
		var out strings.Builder
		var writer io.Writer = &out
		if bad {
			writer = closedHookOutput{}
		}
		var acked []string
		fetched := false
		h := hookClient{
			out: writer, bin: "/opt/agm",
			call: func(method string, params, result any) error {
				switch method {
				case "hello":
					*result.(*identity) = identity{Session: "z-1", Name: "zcode-agent"}
				case "inbox":
					fetched = true
					body := strings.Repeat("x", params.(inboxParams).Max/4-2)
					in := result.(*inboxResult)
					in.More = true
					for _, id := range []string{"one", "two", "three", "four"} {
						in.Messages = append(in.Messages, message{ID: id, From: "peer", Body: body})
					}
				case "ack":
					acked = params.(ackParams).IDs
				}
				return nil
			},
		}
		zcodeHook(h, strings.NewReader(`{"hook_event_name":"PostToolUse","session_id":"z-1"}`))
		if bad {
			if len(acked) != 0 || !fetched {
				t.Fatalf("failed write acked %v, or hook never fetched mail", acked)
			}
			continue
		}
		gotEvent, ctx := decodeHookContext(t, out.String())
		if gotEvent != "PostToolUse" || len(ctx) > 8000 ||
			!strings.HasPrefix(ctx, peerMailNote) || strings.Count(ctx, peerMailNote) != 1 ||
			!slices.Equal(acked, []string{"one", "two", "three"}) ||
			!strings.Contains(ctx, "more mail") || strings.Contains(ctx, "agm message four") {
			t.Fatalf("wrote %d bytes (%s), acked %v", len(ctx), gotEvent, acked)
		}
	}
}

func TestZcodeInstaller(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	path := filepath.Join(home, ".zcode", "cli", "config.json")

	// Uninstall with missing config must be a no-op and must not create the file.
	inst := new(installer)
	requireOK(t, inst.zcodeInstall(home, "", false))
	if inst.changed {
		t.Fatal("uninstall of missing config reported changed")
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("config should not exist: %v", err)
	}

	// Refuse install when user explicitly set hooks.enabled = false.
	const disabled = `{"hooks":{"enabled":false},"ui":{"theme":"dark"}}`
	writeFixture(t, path, disabled, 0o600)
	if err := new(installer).zcodeInstall(home, "/opt/agm", true); err == nil || !strings.Contains(err.Error(), "hooks.enabled is false") || readFixture(t, path) != disabled {
		t.Fatalf("install over enabled:false: err=%v body=%s", err, readFixture(t, path))
	}

	// Preserve foreign config, foreign matcher groups, foreign handlers inside a shared group,
	// and foreign process handlers running agm with different args.
	const existing = `{
  "ui": {"theme": "dark"},
  "hooks": {
    "timeoutMs": 60000,
    "events": {
      "PreToolUse": [
        {
          "matcher": "Write|Edit",
          "hooks": [{"type": "command", "command": "./guard.sh"}]
        },
        {
          "matcher": "Bash",
          "hooks": [
            {"type": "process", "command": "/opt/agm", "args": ["list"], "timeoutMs": 5000},
            {"type": "process", "command": "/old/agm", "args": ["hook", "zcode"], "timeoutMs": 30000}
          ]
        }
      ]
    }
  }
}`
	writeFixture(t, path, existing, 0o600)

	// Install, idempotent reinstall, then moved-binary upgrade.
	inst = new(installer)
	requireOK(t, inst.zcodeInstall(home, "/opt/agm", true))
	if !inst.changed {
		t.Fatal("first install reported unchanged")
	}
	inst = new(installer)
	requireOK(t, inst.zcodeInstall(home, "/opt/agm", true))
	if inst.changed {
		t.Fatal("idempotent reinstall reported changed")
	}
	inst = new(installer)
	requireOK(t, inst.zcodeInstall(home, "/other/agm", true))
	if !inst.changed {
		t.Fatal("moved binary upgrade reported unchanged")
	}

	// Validate strict ZCode Zod schema shape.
	var raw map[string]json.RawMessage
	requireOK(t, json.Unmarshal([]byte(readFixture(t, path)), &raw))
	if string(raw["ui"]) == "" {
		t.Fatal("top-level ui config was dropped")
	}
	var hooksObj map[string]json.RawMessage
	requireOK(t, json.Unmarshal(raw["hooks"], &hooksObj))
	for k := range hooksObj {
		if !slices.Contains([]string{"enabled", "timeoutMs", "maxOutputBytes", "events"}, k) {
			t.Fatalf("unexpected key in hooks (violates strict schema): %q", k)
		}
	}
	if string(hooksObj["enabled"]) != "true" || string(hooksObj["timeoutMs"]) != "60000" {
		t.Fatalf("hooks header: enabled=%s timeoutMs=%s", hooksObj["enabled"], hooksObj["timeoutMs"])
	}
	var events map[string][]map[string]json.RawMessage
	requireOK(t, json.Unmarshal(hooksObj["events"], &events))
	wantEvents := []string{
		"SessionStart", "UserPromptSubmit", "PreToolUse",
		"PermissionRequest", "PostToolUse", "PostToolUseFailure", "Stop",
	}
	if len(events) != len(wantEvents) {
		t.Fatalf("events count = %d, want %d (%v)", len(events), len(wantEvents), events)
	}
	for _, ev := range wantEvents {
		groups := events[ev]
		if len(groups) == 0 {
			t.Fatalf("%s: missing groups", ev)
		}
		for _, g := range groups {
			for k := range g {
				if k != "matcher" && k != "hooks" {
					t.Fatalf("%s: unexpected group key %q (violates strict hookMatcherSchema)", ev, k)
				}
			}
		}
		last := groups[len(groups)-1]
		if ev == "PreToolUse" {
			if len(groups) != 3 || string(last["matcher"]) != `"Bash"` {
				t.Fatalf("PreToolUse groups = %v", groups)
			}
		} else if len(groups) != 1 || last["matcher"] != nil {
			t.Fatalf("%s: unexpected groups = %v", ev, groups)
		}
		var handlers []map[string]any
		requireOK(t, json.Unmarshal(last["hooks"], &handlers))
		if len(handlers) != 1 {
			t.Fatalf("%s: handlers = %v", ev, handlers)
		}
		h := handlers[0]
		if len(h) != 4 || h["type"] != "process" || h["command"] != "/other/agm" ||
			h["timeoutMs"] != float64(30_000) || !slices.Equal(anyStrings(t, h["args"]), []string{"hook", "zcode"}) {
			t.Fatalf("%s: invalid handler %v", ev, h)
		}
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("config mode changed: %v", st)
	}

	// Paths with spaces must be written raw (no shell quoting, no fallback to "agm") and upgrade/uninstall cleanly.
	spaceBin := "/opt/my tools/agm"
	requireOK(t, new(installer).zcodeInstall(home, spaceBin, true))
	requireOK(t, json.Unmarshal([]byte(readFixture(t, path)), &raw))
	requireOK(t, json.Unmarshal(raw["hooks"], &hooksObj))
	requireOK(t, json.Unmarshal(hooksObj["events"], &events))
	var stopHandlers []map[string]any
	requireOK(t, json.Unmarshal(events["Stop"][0]["hooks"], &stopHandlers))
	if stopHandlers[0]["command"] != spaceBin {
		t.Fatalf("path with spaces mangled: got %q, want %q", stopHandlers[0]["command"], spaceBin)
	}
	inst = new(installer)
	requireOK(t, inst.zcodeInstall(home, spaceBin, true))
	if inst.changed {
		t.Fatal("reinstall with space path reported changed")
	}

	// Uninstall strips only agm's hook handlers and preserves foreign hooks & config.
	inst = new(installer)
	requireOK(t, inst.zcodeInstall(home, "", false))
	if !inst.changed {
		t.Fatal("uninstall reported unchanged")
	}
	after := readFixture(t, path)
	if strings.Contains(after, `"zcode"`) || !strings.Contains(after, "./guard.sh") ||
		!strings.Contains(after, `"list"`) || !strings.Contains(after, `"dark"`) || !strings.Contains(after, "60000") {
		t.Fatalf("uninstall failed to preserve foreign config: %s", after)
	}
	// Second uninstall is a no-op.
	inst = new(installer)
	requireOK(t, inst.zcodeInstall(home, "", false))
	if inst.changed {
		t.Fatal("second uninstall reported changed")
	}

	// Uninstall still works even if user set hooks.enabled = false after installing.
	writeFixture(t, path, `{"hooks":{"enabled":false,"events":{"Stop":[{"hooks":[{"type":"process","command":"/opt/agm","args":["hook","zcode"],"timeoutMs":30000}]}]}}}`, 0o600)
	requireOK(t, new(installer).zcodeInstall(home, "", false))
	if got := readFixture(t, path); strings.Contains(got, "zcode") || strings.Contains(got, "events") || !strings.Contains(got, `"enabled": false`) {
		t.Fatalf("uninstall with enabled:false: %s", got)
	}

	// Invalid hook structures fail cleanly without mutating the file.
	for _, bad := range []string{
		`{"hooks":"bad"}`,
		`{"hooks":{"enabled":"yes"}}`,
		`{"hooks":{"events":[]}}`,
		`{"hooks":{"events":{"Stop":[{}]}}}`,
	} {
		writeFixture(t, path, bad, 0o600)
		if err := new(installer).zcodeInstall(home, "/opt/agm", true); err == nil || readFixture(t, path) != bad {
			t.Fatalf("bad config %s: err=%v body=%s", bad, err, readFixture(t, path))
		}
	}
	// Null hooks field is accepted cleanly on install.
	writeFixture(t, path, `{"hooks":null}`, 0o600)
	requireOK(t, new(installer).zcodeInstall(home, "/opt/agm", true))
}

func TestZcodeManageDetectAndRunHook(t *testing.T) {
	skipHarness(t)
	if err := windowsSupport("zcode"); err == nil {
		t.Fatal("zcode must not claim Windows support while waitLock is Unix-only")
	}

	// Auto-detection requires ~/.zcode/cli (not bare ~/.zcode).
	home := t.TempDir()
	setHome(t, home)
	requireOK(t, os.MkdirAll(filepath.Join(home, ".zcode"), 0o750))
	var out strings.Builder
	requireOK(t, runCLI("", []string{"install"}, &out))
	if strings.Contains(out.String(), "zcode:") {
		t.Fatalf("bare ~/.zcode should not auto-detect zcode: %q", out.String())
	}
	requireOK(t, os.MkdirAll(filepath.Join(home, ".zcode", "cli"), 0o750))
	out.Reset()
	requireOK(t, runCLI("", []string{"install"}, &out))
	if out.String() != "zcode: installed\nskill: unchanged\n" {
		t.Fatalf("auto-detect install output = %q", out.String())
	}
	out.Reset()
	requireOK(t, runCLI("", []string{"uninstall", "zcode"}, &out))
	if out.String() != "zcode: removed\n" {
		t.Fatalf("uninstall zcode output = %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".agents", "skills", "agent-mesh", "SKILL.md")); err != nil {
		t.Fatalf("uninstall zcode removed shared skill: %v", err)
	}

	// Explicit install zcode installs both hooks and shared skill.
	home2 := t.TempDir()
	setHome(t, home2)
	out.Reset()
	requireOK(t, runCLI("", []string{"install", "zcode"}, &out))
	if out.String() != "zcode: installed\n" {
		t.Fatalf("explicit install zcode output = %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(home2, ".agents", "skills", "agent-mesh", "SKILL.md")); err != nil {
		t.Fatalf("install zcode did not install shared skill: %v", err)
	}

	// runHook zcode: Stop sends harness PID; PreToolUse never dials the daemon.
	reqs := standIn(t, nil)
	stdin := os.Stdin
	t.Cleanup(func() { os.Stdin = stdin })
	send := func(payload string) int {
		r, w, err := os.Pipe()
		requireOK(t, err)
		defer func() { _ = r.Close() }()
		os.Stdin = r
		_, _ = io.WriteString(w, payload)
		_ = w.Close()
		return runHook([]string{"zcode"})
	}
	if status := send(`{"session_id":"z-9","hook_event_name":"Stop"}`); status != 0 {
		t.Fatalf("zcode Stop returned %d", status)
	}
	hello := (<-reqs)["params"].(map[string]any)
	if hello["harness"] != "zcode" || hello["state"] != "idle" || hello["pid"] != float64(harnessPID()) {
		t.Fatalf("zcode Stop hello = %v", hello)
	}
	// Point AGM_SOCKET at a nonexistent socket: PreToolUse must still return 0 without dialing.
	t.Setenv("AGM_SOCKET", filepath.Join(home2, "absent.sock"))
	if status := send(`{"session_id":"z-9","hook_event_name":"PreToolUse","tool_name":"Bash","tool_input":{"command":"ls"}}`); status != 0 {
		t.Fatalf("zcode PreToolUse returned %d", status)
	}
}

func anyStrings(t *testing.T, v any) []string {
	t.Helper()
	raw, ok := v.([]any)
	if !ok {
		t.Fatalf("expected []any, got %T (%v)", v, v)
	}
	out := make([]string, len(raw))
	for i, elem := range raw {
		s, ok := elem.(string)
		if !ok {
			t.Fatalf("expected string at %d, got %T", i, elem)
		}
		out[i] = s
	}
	return out
}

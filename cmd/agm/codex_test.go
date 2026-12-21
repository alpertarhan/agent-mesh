package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

func TestCodexHook(t *testing.T) {
	for _, tc := range []struct {
		event, state, agent string
		ops                 []string
	}{
		{event: "PreToolUse", state: "busy"}, // dropped from codexEvents
		{event: "PostToolUse", state: "busy", agent: "child-thread"},
		{event: "UserPromptSubmit", state: "busy", agent: "child-thread"},
		{event: "SessionStart", state: "idle", ops: []string{"hello", "inbox", "ack"}},
		{event: "UserPromptSubmit", state: "busy", ops: []string{"hello", "inbox", "ack"}},
		{event: "PostToolUse", state: "busy", ops: []string{"hello", "inbox", "ack"}},
		{event: "PostToolUse", state: "busy", ops: []string{"hello", "inbox"}}, // no mail
		{event: "PermissionRequest", state: "waiting", ops: []string{"hello"}},
		{event: "Stop", state: "idle", ops: []string{"hello", "start"}},
		{event: "Stop", state: "idle", agent: "child-thread"},
		{event: "SessionEnd", ops: []string{"hello", "bye"}},
		{event: "SessionEnd", agent: "child-thread"},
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
					if p := params.(inboxParams); p.WaitMS != 0 || p.IdleOnly {
						t.Fatalf("sync inbox params: %+v", p)
					}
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
	prevDelay := codexRetryDelay
	codexRetryDelay = time.Millisecond
	t.Cleanup(func() { codexRetryDelay = prevDelay })

	for _, tc := range []struct {
		name       string
		replyErr   error
		deliver    bool
		deliverErr error
		failN      int // number of initial deliver calls that fail
		want       []string
	}{
		{name: "accepted", deliver: true, failN: 0, want: []string{"hello", "inbox", "turn/start", "ack"}},
		{name: "retry succeeds", deliver: true, deliverErr: fmt.Errorf("%w: turn in progress", errCodexTurnStart), failN: 1, want: []string{"hello", "inbox", "turn/start", "turn/start", "ack"}},
		{name: "refused", deliver: true, deliverErr: fmt.Errorf("%w: turn in progress", errCodexTurnStart), failN: 2, want: []string{"hello", "inbox", "turn/start", "turn/start"}},
		{name: "not loaded no retry", deliver: true, deliverErr: errors.New("codex thread not loaded"), failN: 1, want: []string{"hello", "inbox", "turn/start"}},
		{name: "connection lost no retry", deliver: true, deliverErr: fmt.Errorf("codex app-server connection lost: %w", io.EOF), failN: 1, want: []string{"hello", "inbox", "turn/start"}},
		{name: "dial error no retry", deliver: true, deliverErr: fmt.Errorf("codex app-server unavailable: %w", errors.New("no such file")), failN: 1, want: []string{"hello", "inbox", "turn/start"}},
		{name: "too many pages no retry", deliver: true, deliverErr: errors.New("codex thread/loaded/list: too many pages"), failN: 1, want: []string{"hello", "inbox", "turn/start"}},
		{name: "duplicate cursor no retry", deliver: true, deliverErr: errors.New(`codex thread/loaded/list: duplicate cursor "loop"`), failN: 1, want: []string{"hello", "inbox", "turn/start"}},
		{name: "end", want: []string{"hello", "inbox"}},
		{name: "inbox error", replyErr: net.ErrClosed, want: []string{"hello", "inbox"}},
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
					p := params.(inboxParams)
					if p.WaitMS != 55*60*1000 || !p.IdleOnly {
						t.Fatalf("inbox params = %+v, want wait_ms=55m and idle_only=true", p)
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
			attempts := 0
			deliver := func(id, text string) error {
				ops = append(ops, "turn/start")
				attempts++
				if id != "thread" || !strings.HasPrefix(text, peerMailNote) ||
					strings.Count(text, peerMailNote) != 1 || !strings.Contains(text, "wake me") {
					t.Fatalf("wake sent to %q: %q", id, text)
				}
				if attempts <= tc.failN {
					return tc.deliverErr
				}
				return nil
			}
			codexWait(hookClient{call: call}, "thread", deliver)
			if !slices.Equal(ops, tc.want) {
				t.Fatalf("ops = %v, want %v", ops, tc.want)
			}
		})
	}
}

func TestCodexWaitCancelledOnBusy(t *testing.T) {
	t.Setenv("AGM_NAME", "")
	sock := filepath.Join(socketDir(t), "agm.sock")
	t.Setenv("AGM_SOCKET", sock)
	d, err := mesh.Start(sock, filepath.Dir(sock))
	requireOK(t, err)
	t.Cleanup(func() { _ = d.Close() })

	runCodexHook := func(payload string) string {
		c, err := dialMesh(time.Now().Add(5 * time.Second))
		requireOK(t, err)
		defer func() { _ = c.Close() }()
		requireOK(t, c.SetDeadline(time.Now().Add(5*time.Second)))
		var out strings.Builder
		codexHook(hookClient{call: c.call, out: &out, bin: "agm"}, strings.NewReader(payload), func(string) error { return nil })
		return out.String()
	}
	// Register codex session (with intro consumed) and transition to idle via Stop.
	runCodexHook(`{"session_id":"codex-s1","hook_event_name":"SessionStart"}`)
	runCodexHook(`{"session_id":"codex-s1","hook_event_name":"Stop"}`)

	// Start codexWait connected directly to the live daemon.
	waitClient, err := dialMesh(time.Now().Add(5 * time.Second))
	requireOK(t, err)
	t.Cleanup(func() { _ = waitClient.Close() })
	requireOK(t, waitClient.SetDeadline(time.Now().Add(5*time.Second)))

	waitStarted := make(chan struct{})
	waitDone := make(chan struct{})
	delivered := false
	waitHook := hookClient{call: func(method string, params, result any) error {
		if method == "inbox" {
			close(waitStarted)
		}
		return waitClient.call(method, params, result)
	}}
	go func() {
		defer close(waitDone)
		codexWait(waitHook, "codex-s1", func(string, string) error {
			delivered = true
			return nil
		})
	}()

	<-waitStarted
	select {
	case <-waitDone:
		t.Fatal("codexWait exited while session was still idle")
	case <-time.After(50 * time.Millisecond):
	}

	// UserPromptSubmit sets State: "busy", cancelling the IdleOnly waiter cleanly.
	runCodexHook(`{"session_id":"codex-s1","hook_event_name":"UserPromptSubmit"}`)

	select {
	case <-waitDone:
	case <-time.After(2 * time.Second):
		t.Fatal("codexWait was not cancelled when session became busy")
	}
	if delivered {
		t.Fatal("cancelled codexWait delivered mail")
	}

	// Mail arriving mid-turn is delivered by PostToolUse with peerMailNote fallback.
	peer, err := dialMesh(time.Now().Add(5 * time.Second))
	requireOK(t, err)
	t.Cleanup(func() { _ = peer.Close() })
	requireOK(t, peer.SetDeadline(time.Now().Add(5*time.Second)))
	requireOK(t, peer.call("hello", helloParams{Protocol: 3, Session: "peer-1", Harness: "codex", Name: "peer"}, nil))
	requireOK(t, peer.call("send", map[string]any{"to": "codex", "body": "mid-turn msg"}, nil))

	postOut := runCodexHook(`{"session_id":"codex-s1","hook_event_name":"PostToolUse"}`)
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

func TestCodexInstall(t *testing.T) {
	skipHarness(t)
	t.Setenv("CODEX_HOME", "")
	home := t.TempDir()
	requireOK(t, new(installer).codexInstall(home, "/opt/agm", true))
	rule := filepath.Join(home, ".codex", "rules", "agent-mesh.rules")
	hooks := filepath.Join(home, ".codex", "hooks.json")
	raw, err := os.ReadFile(rule)
	if err != nil || !strings.HasPrefix(string(raw), "# installed by agent-mesh") ||
		!strings.Contains(string(raw), `pattern = ["/opt/agm", [`) ||
		!strings.Contains(string(raw), `["send", "ask", "reply", "inbox", "list", "whoami"]`) ||
		!strings.Contains(string(raw), `decision = "allow"`) ||
		strings.Contains(string(raw), "\n//") || !strings.Contains(string(raw), `match = [["/opt/agm", "send", "peer", "hi"]]`) ||
		!strings.Contains(string(raw), `not_match = [["/opt/agm", "install"], ["/opt/agm", "daemon"]]`) {
		t.Fatalf("invalid execpolicy: %v, %s", err, raw)
	}
	// Paths with spaces stay valid Starlark token-list examples.
	spaceHome := t.TempDir()
	requireOK(t, new(installer).codexInstall(spaceHome, "/opt/my dir/agm", true))
	spaceRule := readFixture(t, filepath.Join(spaceHome, ".codex", "rules", "agent-mesh.rules"))
	if !strings.Contains(spaceRule, `match = [["/opt/my dir/agm", "send", "peer", "hi"]]`) ||
		!strings.Contains(spaceRule, `not_match = [["/opt/my dir/agm", "install"], ["/opt/my dir/agm", "daemon"]]`) {
		t.Fatalf("space path execpolicy = %s", spaceRule)
	}
	requireOK(t, new(installer).codexInstall(home, "/new/agm", true))
	installed := readFixture(t, hooks)
	if strings.Contains(installed, "/opt/agm") || strings.Contains(installed, `"PreToolUse"`) ||
		strings.Count(installed, `"command": "/new/agm hook codex"`) != 7 {
		t.Fatalf("stale, duplicate, or PreToolUse hooks: %s", installed)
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

	// Legacy v1.5.1 PreToolUse hooks are stripped on upgrade and uninstall while preserving foreign hooks.
	for _, add := range []bool{true, false} {
		legacyHome := t.TempDir()
		legacyHooks := filepath.Join(legacyHome, ".codex", "hooks.json")
		writeFixture(t, legacyHooks, `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"/old/agm hook codex","timeout":30},{"type":"command","command":"foreign-guard","timeout":5}]}],"Stop":[{"hooks":[{"type":"command","command":"/old/agm hook codex","timeout":30}]}]}}`, 0o600)
		requireOK(t, new(installer).codexInstall(legacyHome, "/new/agm", add))
		got := readFixture(t, legacyHooks)
		if strings.Contains(got, "/old/agm hook codex") || !strings.Contains(got, "foreign-guard") {
			t.Fatalf("add=%v did not strip legacy PreToolUse cleanly: %s", add, got)
		}
		var parsed struct {
			Hooks map[string][]struct{ Hooks []struct{ Command string } }
		}
		requireOK(t, json.Unmarshal([]byte(got), &parsed))
		if len(parsed.Hooks["PreToolUse"]) != 1 || len(parsed.Hooks["PreToolUse"][0].Hooks) != 1 ||
			parsed.Hooks["PreToolUse"][0].Hooks[0].Command != "foreign-guard" {
			t.Fatalf("add=%v PreToolUse = %+v", add, parsed.Hooks["PreToolUse"])
		}
	}
	// When legacy PreToolUse had only our hook, the PreToolUse key is removed entirely.
	onlyLegacy := t.TempDir()
	onlyHooks := filepath.Join(onlyLegacy, ".codex", "hooks.json")
	writeFixture(t, onlyHooks, `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"/old/agm hook codex","timeout":30}]}]}}`, 0o600)
	requireOK(t, new(installer).codexInstall(onlyLegacy, "/new/agm", true))
	if strings.Contains(readFixture(t, onlyHooks), `"PreToolUse"`) {
		t.Fatalf("upgrade left empty PreToolUse key: %s", readFixture(t, onlyHooks))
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

func TestCodexInstallCodexHome(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	custom := filepath.Join(t.TempDir(), "custom-codex")
	t.Setenv("CODEX_HOME", custom)

	requireOK(t, new(installer).codexInstall(home, "/opt/agm", true))
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Fatalf("wrote into default ~/.codex despite CODEX_HOME: %v", err)
	}
	hooks := filepath.Join(custom, "hooks.json")
	rule := filepath.Join(custom, "rules", "agent-mesh.rules")
	if got := readFixture(t, hooks); strings.Count(got, `"command": "/opt/agm hook codex"`) != 7 {
		t.Fatalf("CODEX_HOME hooks.json = %s", got)
	}
	if got := readFixture(t, rule); !strings.Contains(got, `pattern = ["/opt/agm", ["send", "ask", "reply", "inbox", "list", "whoami"]]`) {
		t.Fatalf("CODEX_HOME rules = %s", got)
	}
	requireOK(t, new(installer).codexInstall(home, "/opt/agm", false))
	if _, err := os.Stat(rule); !os.IsNotExist(err) || strings.Contains(readFixture(t, hooks), "hook codex") {
		t.Fatalf("CODEX_HOME uninstall left files behind: %v", err)
	}
}

func TestCodexManageCodexHome(t *testing.T) {
	skipHarness(t)

	// (a) Custom $CODEX_HOME (without ~/.codex) is detected by bare `agm install` and `agm uninstall`.
	home := t.TempDir()
	setHome(t, home)
	custom := filepath.Join(t.TempDir(), "custom-codex")
	requireOK(t, os.MkdirAll(custom, 0o750))
	t.Setenv("CODEX_HOME", custom)

	var out strings.Builder
	requireOK(t, runCLI("", []string{"install"}, &out))
	if out.String() != "codex: installed\nskill: installed\n" {
		t.Fatalf("bare install output = %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(home, ".codex")); !os.IsNotExist(err) {
		t.Fatalf("created ~/.codex despite CODEX_HOME: %v", err)
	}
	if got := readFixture(t, filepath.Join(custom, "hooks.json")); !strings.Contains(got, "hook codex") {
		t.Fatalf("CODEX_HOME hooks.json missing codex hooks: %s", got)
	}
	if _, err := os.Stat(filepath.Join(custom, "rules", "agent-mesh.rules")); err != nil {
		t.Fatalf("CODEX_HOME rules missing: %v", err)
	}

	out.Reset()
	requireOK(t, runCLI("", []string{"uninstall"}, &out))
	if out.String() != "codex: removed\nskill: removed\n" {
		t.Fatalf("bare uninstall output = %q", out.String())
	}
	if _, err := os.Stat(filepath.Join(custom, "rules", "agent-mesh.rules")); !os.IsNotExist(err) {
		t.Fatalf("CODEX_HOME rules left behind: %v", err)
	}
	if got := readFixture(t, filepath.Join(custom, "hooks.json")); strings.Contains(got, "hook codex") {
		t.Fatalf("CODEX_HOME hooks.json left hooks behind: %s", got)
	}

	// (b) Existing ~/.codex while $CODEX_HOME points to a nonexistent path does not falsely trigger codex.
	home2 := t.TempDir()
	setHome(t, home2)
	requireOK(t, os.MkdirAll(filepath.Join(home2, ".codex"), 0o750))
	missing := filepath.Join(t.TempDir(), "missing-codex")
	t.Setenv("CODEX_HOME", missing)

	out.Reset()
	requireOK(t, runCLI("", []string{"install"}, &out))
	if out.String() != "skill: installed\n" {
		t.Fatalf("bare install with missing CODEX_HOME = %q, want only skill", out.String())
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("bare install created missing CODEX_HOME: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home2, ".codex", "hooks.json")); !os.IsNotExist(err) {
		t.Fatalf("bare install wrote into ~/.codex despite CODEX_HOME: %v", err)
	}

	out.Reset()
	requireOK(t, runCLI("", []string{"uninstall"}, &out))
	if out.String() != "skill: removed\n" {
		t.Fatalf("bare uninstall with missing CODEX_HOME = %q, want only skill", out.String())
	}
}

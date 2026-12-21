package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func decodeHookContext(t *testing.T, raw string) (event, ctx string) {
	t.Helper()
	var resp struct {
		HookSpecificOutput struct {
			HookEventName     string `json:"hookEventName"`
			AdditionalContext string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(raw), &resp); err != nil {
		t.Fatalf("expected hookSpecificOutput JSON, got %q: %v", raw, err)
	}
	return resp.HookSpecificOutput.HookEventName, resp.HookSpecificOutput.AdditionalContext
}

func TestMuseHook(t *testing.T) {
	skipHarness(t)
	const introName = "muse-agent"
	t.Setenv("AGM_NAME", "") // Muse runs hooks with a cleared environment
	messages := []message{
		{ID: "q", From: "peer", Body: "question\nsecond line", Ask: true},
		{ID: "r", From: "peer", Body: "answer", ReplyTo: "q"},
	}
	for _, tc := range []struct {
		name, event, source, state string
		ttl                        int
		intro                      bool
		mail                       []message
		ops                        []string
	}{
		{name: "SessionStart/startup", event: "SessionStart", state: "idle", intro: true, ops: []string{"hello", "inbox"}},
		{name: "SessionStart/compact", event: "SessionStart", source: "compact", ops: []string{"hello", "inbox"}},
		{name: "UserPromptSubmit/empty", event: "UserPromptSubmit", state: "busy", ttl: 180, ops: []string{"hello", "inbox"}},
		{name: "UserPromptSubmit/mail", event: "UserPromptSubmit", state: "busy", ttl: 180, mail: messages, ops: []string{"hello", "inbox", "ack"}},
		{name: "PostToolBatch/empty", event: "PostToolBatch", state: "busy", ttl: 180, ops: []string{"hello", "inbox"}},
		{name: "PostToolBatch/mail", event: "PostToolBatch", state: "busy", ttl: 180, mail: messages, ops: []string{"hello", "inbox", "ack"}},
		{name: "PostToolBatch/intro+mail", event: "PostToolBatch", state: "busy", ttl: 180, intro: true, mail: messages, ops: []string{"hello", "inbox", "ack"}},
		{name: "PermissionRequest", event: "PermissionRequest", state: "waiting", mail: messages, ops: []string{"hello"}},
		{name: "StopFailure", event: "StopFailure", state: "idle", mail: messages, ops: []string{"hello"}},
		{name: "Stop", event: "Stop", state: "idle", mail: messages, ops: []string{"hello"}},
		{name: "PostToolUse/ignored", event: "PostToolUse", mail: messages},
		{name: "SessionEnd", event: "SessionEnd", ops: []string{"hello", "bye"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			var ops []string
			call := func(method string, params, result any) error {
				ops = append(ops, method)
				switch method {
				case "hello":
					p := params.(helloParams)
					if p.Protocol != 3 || p.Session != "m-1" || p.State != tc.state {
						t.Fatalf("hello: %+v", p)
					}
					if tc.event == "SessionEnd" {
						if p.Harness != "" || p.Intro || p.PID != 0 {
							t.Fatalf("end must bind without updating the session: %+v", p)
						}
					} else if p.Harness != "muse" || p.Name != "" || p.TTL != tc.ttl ||
						p.Intro != slices.Contains(tc.ops, "inbox") {
						t.Fatalf("register: %+v", p)
					}
					*result.(*identity) = identity{Name: introName, Intro: tc.intro}
				case "inbox":
					result.(*inboxResult).Messages = tc.mail
				case "ack":
					if got := params.(ackParams).IDs; !slices.Equal(got, []string{"q", "r"}) || !strings.Contains(out.String(), "answer") {
						t.Fatalf("ack %v before showing the messages: %q", got, out.String())
					}
				}
				return nil
			}
			h := hookClient{call: call, out: &out, bin: "/opt/agm"}
			payload, _ := json.Marshal(map[string]string{"hook_event_name": tc.event, "session_id": "m-1", "source": tc.source})
			museHook(h, strings.NewReader(string(payload)))
			if !slices.Equal(ops, tc.ops) {
				t.Fatalf("ops = %v, want %v", ops, tc.ops)
			}
			s := out.String()
			wantIntro := tc.intro || tc.event == "SessionStart"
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
			if strings.Contains(ctx, "inbox --wait") {
				t.Fatalf("Muse must set wake:false (no inbox --wait hint): %q", ctx)
			}
			if strings.Contains(ctx, introName) != wantIntro {
				t.Fatalf("intro presence mismatch (want %v): %q", wantIntro, ctx)
			}
			if strings.Count(ctx, peerMailNote) != 1 {
				t.Fatalf("expected exactly one peerMailNote, got %q", ctx)
			}
			if wantAck {
				if !wantIntro && !strings.HasPrefix(ctx, peerMailNote) {
					t.Fatalf("missing peerMailNote fallback prefix: %q", ctx)
				}
				for _, want := range []string{"agm question q from peer:", "\n  question\n  second line", "To reply: /opt/agm reply q '<answer>'\n", "in reply to q"} {
					if !strings.Contains(ctx, want) {
						t.Errorf("additionalContext missing %q: %q", want, ctx)
					}
				}
			}
		})
	}
}

func TestMuseSubagentIsolation(t *testing.T) {
	for _, event := range []string{
		"SessionStart", "UserPromptSubmit", "PostToolBatch",
		"PermissionRequest", "StopFailure", "Stop", "SessionEnd",
	} {
		t.Run(event, func(t *testing.T) {
			var out strings.Builder
			called := false
			h := hookClient{
				out: &out, bin: "/opt/agm",
				call: func(method string, _, _ any) error {
					called = true
					t.Errorf("subagent %s must not call %s", event, method)
					return nil
				},
			}
			payload, _ := json.Marshal(map[string]string{
				"hook_event_name": event,
				"session_id":      "m-parent",
				"agent_id":        "sub-1",
				"agent_type":      "general-purpose",
			})
			museHook(h, strings.NewReader(string(payload)))
			if called || out.Len() != 0 {
				t.Fatalf("subagent %s called=%v out=%q", event, called, out.String())
			}
		})
	}
}

type closedHookOutput struct{}

func (closedHookOutput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestMuseBudgetAndFailedOutput(t *testing.T) {
	for _, bad := range []bool{false, true} {
		var out strings.Builder
		var writer io.Writer = &out
		if bad {
			writer = closedHookOutput{}
		}
		var acked []string
		fetched := false
		h := hookClient{
			out: writer, bin: "/" + strings.Repeat("long/", 900) + "agm",
			call: func(method string, params, result any) error {
				switch method {
				case "hello":
					*result.(*identity) = identity{Name: "muse-agent", Intro: true}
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
		museHook(h, strings.NewReader(`{"hook_event_name":"UserPromptSubmit","session_id":"m-1"}`))
		if bad {
			if len(acked) != 0 || !fetched {
				t.Fatalf("failed write acked %v, or the hook never fetched mail", acked)
			}
			continue
		}
		gotEvent, ctx := decodeHookContext(t, out.String())
		if gotEvent != "UserPromptSubmit" || len(ctx) > 16_000 || strings.Index(ctx, "agm message") > 600 ||
			strings.Count(ctx, peerMailNote) != 1 || strings.Contains(ctx, "inbox --wait") ||
			!slices.Equal(acked, []string{"one", "two", "three"}) ||
			!strings.Contains(ctx, "more mail") || strings.Contains(ctx, "agm message four") {
			t.Fatalf("wrote %d bytes (%s), acked %v; want a bounded first batch with intro and queue hint", len(ctx), gotEvent, acked)
		}
	}
}

func TestReplyHintFallsBackToAgm(t *testing.T) {
	if s := messageText(message{ID: "q", From: "peer", Ask: true}, "/opt/a;gm"); !strings.Contains(s, "To reply: agm reply q '<answer>'\n") {
		t.Fatalf("unsafe path kept in the reply hint: %q", s)
	}
}

func TestMuseInstaller(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	path := filepath.Join(home, ".config", "muse", "settings.json")
	if err := new(installer).museInstall(home, "/opt/agm", true); err == nil || !strings.Contains(err.Error(), "start Muse before installing") {
		t.Fatalf("install created settings before Muse did: %v", err)
	}
	requireOK(t, new(installer).museInstall(home, "", false))
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("settings should not exist: %v", err)
	}

	const missing = `{"model":"user-model"}`
	writeFixture(t, path, missing, 0o600)
	if err := new(installer).museInstall(home, "/opt/agm", true); err == nil || readFixture(t, path) != missing {
		t.Fatalf("invalid settings changed: %v", err)
	}
	const original = `{"schema_version":1,"model":"user-model","hooks":null}`
	writeFixture(t, path, original, 0o600)
	unsafe := filepath.Join(t.TempDir(), "a;gm") // manage refuses it for every harness
	test, err := os.Executable()
	requireOK(t, err)
	writeFixture(t, unsafe, readFixture(t, test), 0o755)
	cmd := exec.Command(unsafe, "install", "muse")
	cmd.Env = append(os.Environ(), "AGM_TEST_CLI="+filepath.Join(home, "pid"), "HOME="+home, "USERPROFILE="+home)
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "shell metacharacters") || readFixture(t, path) != original {
		t.Fatalf("unsafe executable installed: %v %s", err, out)
	}
	for _, bin := range []string{"/opt/agm", "/opt/agm", "/other/agm"} {
		requireOK(t, new(installer).museInstall(home, bin, true))
	}
	var config struct {
		Schema int                                      `json:"schema_version"`
		Model  string                                   `json:"model"`
		Hooks  map[string][]map[string][]map[string]any `json:"hooks"`
	}
	wantEvents := []string{
		"SessionStart", "UserPromptSubmit", "PostToolBatch",
		"PermissionRequest", "StopFailure", "Stop", "SessionEnd",
	}
	if err := json.Unmarshal([]byte(readFixture(t, path)), &config); err != nil || config.Schema != 1 || config.Model != "user-model" || len(config.Hooks) != len(wantEvents) {
		t.Fatalf("settings: %v, %s", err, readFixture(t, path))
	}
	for _, event := range wantEvents {
		g := config.Hooks[event]
		if len(g) != 1 || len(g[0]) != 1 || len(g[0]["hooks"]) != 1 {
			t.Fatalf("%s: duplicate or invalid group: %v", event, g)
		}
		h := g[0]["hooks"][0]
		wantTimeout := float64(30)
		if event == "SessionEnd" {
			wantTimeout = 3
		}
		if h["timeout"] != wantTimeout || len(h) != 3 || h["type"] != "command" || h["command"] != "/other/agm hook muse" {
			t.Fatalf("%s: invalid handler %v", event, h)
		}
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("settings mode changed: %v, %v", st, err)
	}
	if err := new(installer).museInstall(home, "/other/agm", false); err != nil || strings.Contains(readFixture(t, path), "hook muse") || !strings.Contains(readFixture(t, path), "user-model") {
		t.Fatalf("uninstall did not preserve settings: %v, %s", err, readFixture(t, path))
	}
}

func TestIntroKeepsLongExecutablePath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the intro names agm, not the executable's path, on Windows")
	}
	bin := "/" + strings.Repeat("x", 195) + "/agm"
	if intro := introText(strings.Repeat("x", 32), bin, false); len(intro) > 600 || strings.Count(intro, bin) != 1 {
		t.Fatalf("intro must show 200-byte executable path once within 600 bytes: %q", intro)
	}
	if intro := introText(strings.Repeat("x", 32), bin, true); len(intro) > 600 || !strings.Contains(intro, "agm: start agm inbox --wait as a background command now") {
		t.Fatalf("intro with the waiter must stay within 600 bytes: %q", intro)
	}
}

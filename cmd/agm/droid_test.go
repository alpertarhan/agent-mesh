package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDroidHook(t *testing.T) {
	mail := []message{{ID: "q", From: "peer", Body: "how are you?", Ask: true}}
	for _, tc := range []struct {
		name, in, state string
		ops             []string
		intro, delivers bool
	}{
		{"start", `{"session_id":"d-1","hook_event_name":"SessionStart"}`, "idle", []string{"hello", "inbox", "ack"}, true, true},
		{"compact", `{"session_id":"d-1","hook_event_name":"SessionStart","source":"compact"}`, "", []string{"hello", "inbox", "ack"}, true, true},
		{"prompt", `{"session_id":"d-1","hook_event_name":"UserPromptSubmit"}`, "busy", []string{"hello", "inbox", "ack"}, false, true},
		{"prompt empty", `{"session_id":"d-1","hook_event_name":"UserPromptSubmit"}`, "busy", []string{"hello", "inbox"}, false, false},
		{"stop", `{"session_id":"d-1","hook_event_name":"Stop"}`, "idle", []string{"hello", "hello"}, false, false},
		{"permission", `{"session_id":"d-1","hook_event_name":"Notification","notification_type":"permission_prompt"}`, "waiting", []string{"hello", "hello"}, false, false},
		{"stopped turn", `{"session_id":"d-1","hook_event_name":"Notification","notification_type":"idle_prompt"}`, "idle", []string{"hello", "hello"}, false, false},
		{"other notice", `{"session_id":"d-1","hook_event_name":"Notification"}`, "", []string{"hello", "hello"}, false, false},
		// A Task subagent: only its SessionStart names the parent, and none of its hooks registers.
		{"subagent start", `{"session_id":"kid","hook_event_name":"SessionStart","calling_session_id":"d-1"}`, "", nil, false, false},
		{"subagent stop", `{"session_id":"kid","hook_event_name":"Stop"}`, "", []string{"hello"}, false, false},
		{"subagent notice", `{"session_id":"kid","hook_event_name":"Notification","notification_type":"permission_prompt"}`, "", []string{"hello"}, false, false},
		{"subagent end", `{"session_id":"kid","hook_event_name":"SessionEnd"}`, "", []string{"hello"}, false, false},
		{"end", `{"session_id":"d-1","hook_event_name":"SessionEnd"}`, "", []string{"hello", "bye"}, false, false},
		{"no id", `{"hook_event_name":"SessionStart"}`, "", nil, false, false},
		{"unknown event", `{"session_id":"d-1","hook_event_name":"PreToolUse"}`, "", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var ops []string
			var out strings.Builder
			h := hookClient{bin: "agm", out: &out, call: func(op string, arg, res any) error {
				ops = append(ops, op)
				switch op {
				case "hello":
					p := arg.(helloParams)
					if len(tc.ops) == 0 {
						t.Fatal("unexpected hello")
					}
					if p.Harness == "" && p.State == "" && !p.Intro && p.PID == 0 && (p.Session == "kid" || p.Session == "d-1") {
						if p.Session == "kid" {
							return errors.New("unknown_agent")
						}
						return nil // a bind: the session is known
					}
					end := tc.ops[len(tc.ops)-1] == "bye"
					wantIntro := tc.delivers || tc.name == "prompt empty"
					if p.Protocol != 3 || p.Session != "d-1" || p.State != tc.state || p.Intro != wantIntro ||
						(end && p.Harness != "") || !end && p.Harness != "droid" {
						t.Fatalf("hello: %+v", p)
					}
					*res.(*identity) = identity{Name: "droid-agent", Intro: tc.intro}
				case "inbox":
					if tc.delivers {
						res.(*inboxResult).Messages = mail
					}
				case "ack":
					if !strings.Contains(out.String(), "how are you?") {
						t.Fatalf("ack before the mail was written: %q", out.String())
					}
				}
				return nil
			}}
			droidHook(h, strings.NewReader(tc.in))
			if !slices.Equal(ops, tc.ops) {
				t.Fatalf("ops %v, want %v", ops, tc.ops)
			}
			var r struct {
				HookSpecificOutput struct{ AdditionalContext string }
			}
			if out.Len() > 0 {
				requireOK(t, json.Unmarshal([]byte(out.String()), &r))
			}
			s := r.HookSpecificOutput.AdditionalContext
			if tc.delivers != strings.Contains(s, "how are you?") || strings.Contains(s, "You are droid-agent") != (tc.delivers && (tc.intro || strings.HasPrefix(tc.name, "start") || tc.name == "compact")) {
				t.Fatalf("output %q", s)
			}
			if tc.delivers && strings.Count(s, peerMailNote) != 1 {
				t.Fatalf("peerMailNote count in %q = %d, want 1", s, strings.Count(s, peerMailNote))
			}
			if !tc.delivers && out.Len() != 0 {
				t.Fatalf("unexpected output when nothing delivered: %q", out.String())
			}
		})
	}
}

func TestDroidInstaller(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	dir := filepath.Join(home, ".factory")
	path := filepath.Join(dir, "hooks.json")

	// A rejected install or uninstall leaves the file as it was.
	for _, bad := range []string{`{"SessionStart":{}}`, `{"SessionStart":[null]}`, `{"SessionStart":[42]}`, `{"SessionStart":null}`, `{"SessionStart":[{"hooks":"x"}]}`} {
		writeFixture(t, path, bad, 0o600)
		if new(installer).droidInstall(home, "/opt/agm", true) == nil || new(installer).droidInstall(home, "/opt/agm", false) == nil || readFixture(t, path) != bad {
			t.Fatalf("bad shape %s accepted or changed: %s", bad, readFixture(t, path))
		}
	}

	writeFixture(t, dir+"/settings.json", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-stop"}]}]}}`, 0o600)
	writeFixture(t, path, `{"hooksDisabled":true}`, 0o600)
	if err := new(installer).droidInstall(home, "/opt/agm", true); err == nil || !strings.Contains(err.Error(), "Stop") || readFixture(t, path) != `{"hooksDisabled":true}` {
		t.Fatalf("install shadowed settings.json hooks: %v", err)
	}

	// A root Stop: [] already clears the settings.json handler, so installing is no new shadow.
	const original = `{"hooksDisabled":true,"Empty":[],"Other":[{"foo":1},null],"Foreign":[{"matcher":"x"}],"Stop":[],"Notification":[{"hooks":[{"type":"command","command":"mine"}]}]}`
	writeFixture(t, dir+"/settings.json", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-stop"}]}],"Notification":[{"hooks":[{"type":"command","command":"user-note"}]}]}}`, 0o600)
	writeFixture(t, path, original, 0o600)
	requireOK(t, new(installer).droidInstall(home, "/other/agm", true))
	for _, bin := range []string{"/opt/agm", "/opt/agm"} {
		requireOK(t, new(installer).droidInstall(home, bin, true))
	}
	body := readFixture(t, path)
	if n := strings.Count(body, "/opt/agm hook droid"); n != 5 || strings.Contains(body, "/other/agm") || strings.Contains(body, `"hooks": []`) ||
		!strings.Contains(body, `"hooksDisabled": true`) || !strings.Contains(body, `"Empty": []`) || !strings.Contains(body, `"foo": 1`) || !strings.Contains(body, `"command": "mine"`) {
		t.Fatalf("installed: %s", body)
	}
	requireOK(t, new(installer).droidInstall(home, "/opt/agm", false))
	body = readFixture(t, path)
	if strings.Contains(body, "hook droid") || strings.Contains(body, "SessionStart") || !strings.Contains(body, `"Stop": []`) ||
		!strings.Contains(body, `"command": "mine"`) || !strings.Contains(body, `"matcher": "x"`) || !strings.Contains(body, `"Empty": []`) {
		t.Fatalf("uninstalled: %s", body)
	}

	requireOK(t, os.Remove(dir+"/settings.json"))
	writeFixture(t, path, `{"hooksDisabled":false}`, 0o600)
	requireOK(t, new(installer).droidInstall(home, "/opt/agm", true))
	if err := new(installer).droidInstall(home, "/opt/agm", false); err != nil || strings.Contains(readFixture(t, path), "Stop") || !strings.Contains(readFixture(t, path), "hooksDisabled") {
		t.Fatalf("an absent event came back: %v %s", err, readFixture(t, path))
	}
	requireOK(t, new(installer).droidInstall(home, "/opt/agm", true))
	writeFixture(t, dir+"/settings.json", "{ // mine }", 0o600)
	if err := new(installer).droidInstall(home, "/opt/agm", false); err != nil || strings.Contains(readFixture(t, path), "hook droid") {
		t.Fatalf("an unparsable settings.json kept our hooks: %v", err)
	}
}

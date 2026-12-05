package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestV1DroidHook(t *testing.T) {
	mail := []v1Message{{ID: "q", From: "peer", Body: "how are you?", Ask: true}}
	for _, tc := range []struct {
		name, in, env, state string
		ops                  []string
		intro, delivers      bool
	}{
		{"start", `{"session_id":"d-1","hook_event_name":"SessionStart"}`, "", "idle", []string{"hello", "inbox", "ack"}, true, true},
		{"compact", `{"session_id":"d-1","hook_event_name":"SessionStart","source":"compact"}`, "", "", []string{"hello", "inbox", "ack"}, true, true},
		{"prompt", `{"session_id":"d-1","hook_event_name":"UserPromptSubmit"}`, "", "busy", []string{"hello", "inbox", "ack"}, false, true},
		{"env id", `{"hook_event_name":"UserPromptSubmit"}`, "d-1", "busy", []string{"hello", "inbox", "ack"}, false, true},
		{"stop", `{"session_id":"d-1","hook_event_name":"Stop"}`, "", "idle", []string{"hello"}, false, false},
		{"permission", `{"session_id":"d-1","hook_event_name":"Notification","notification_type":"permission_prompt"}`, "", "waiting", []string{"hello"}, false, false},
		{"stopped turn", `{"session_id":"d-1","hook_event_name":"Notification","notification_type":"idle_prompt"}`, "", "idle", []string{"hello"}, false, false},
		{"other notice", `{"session_id":"d-1","hook_event_name":"Notification"}`, "", "", []string{"hello"}, false, false},
		{"end", `{"session_id":"d-1","hook_event_name":"SessionEnd"}`, "", "", []string{"hello", "bye"}, false, false},
		{"end by env", `{"hook_event_name":"SessionEnd"}`, "d-1", "", []string{"hello", "bye"}, false, false},
		{"no id", `{"hook_event_name":"SessionStart"}`, "", "", nil, false, false},
		{"unknown event", `{"session_id":"d-1","hook_event_name":"PreToolUse"}`, "", "", nil, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("session_id", tc.env)
			var ops []string
			var out strings.Builder
			h := v1Hook{pid: 41, bin: "agm", out: &out, call: func(op string, arg, res any) error {
				ops = append(ops, op)
				switch op {
				case "hello":
					p := arg.(v1Hello)
					end := tc.ops[len(tc.ops)-1] == "bye"
					if p.Protocol != 3 || p.Session != "d-1" || p.State != tc.state || p.Intro != tc.delivers ||
						(end && p.Harness != "") || (!end && (p.Harness != "droid" || p.PID != 41)) {
						t.Fatalf("hello: %+v", p)
					}
					*res.(*v1Identity) = v1Identity{Name: "droid-agent", Intro: tc.intro}
				case "inbox":
					res.(*v1Inbox).Messages = mail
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
			s := out.String()
			if tc.delivers != strings.Contains(s, "how are you?") || strings.Contains(s, "You are droid-agent") != (tc.delivers && (tc.intro || strings.HasPrefix(tc.name, "start") || tc.name == "compact")) {
				t.Fatalf("output %q", s)
			}
		})
	}
}

func TestV1DroidInstaller(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".factory")
	path := filepath.Join(dir, "hooks.json")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(p, s string) {
		t.Helper()
		if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	// A rejected install or uninstall leaves the file as it was and writes no backup.
	for _, bad := range []string{`{"SessionStart":{}}`, `{"SessionStart":[null]}`, `{"SessionStart":[42]}`, `{"SessionStart":null}`, `{"SessionStart":[{"hooks":"x"}]}`} {
		write(path, bad)
		if droidInstall(home, "/opt/agm", true) == nil || droidInstall(home, "/opt/agm", false) == nil || read() != bad {
			t.Fatalf("bad shape %s accepted or changed: %s", bad, read())
		}
	}
	if _, err := os.Stat(path + ".bak"); err == nil {
		t.Fatal("wrote a backup")
	}

	write(dir+"/settings.json", `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"user-stop"}]}]}}`)
	write(path, `{"hooksDisabled":true}`)
	if err := droidInstall(home, "/opt/agm", true); err == nil || !strings.Contains(err.Error(), "Stop") || read() != `{"hooksDisabled":true}` {
		t.Fatalf("install shadowed settings.json hooks: %v", err)
	}

	// A root Stop: [] already clears the settings.json handler, so installing is no new shadow.
	const original = `{"hooksDisabled":true,"Empty":[],"Other":[{"foo":1},null],"Foreign":[{"matcher":"x"}],"Stop":[],"Notification":[{"hooks":[{"type":"command","command":"mine"}]}]}`
	write(path, original)
	if err := droidInstall(home, "/other/agm", true); err != nil {
		t.Fatal(err)
	}
	for _, bin := range []string{"/opt/agm", "/opt/agm"} {
		if err := droidInstall(home, bin, true); err != nil {
			t.Fatal(err)
		}
	}
	body := read()
	if n := strings.Count(body, "/opt/agm hook droid"); n != 5 || strings.Contains(body, "/other/agm") || strings.Count(body, `"hooks": []`) != 1 ||
		!strings.Contains(body, `"hooksDisabled": true`) || !strings.Contains(body, `"Empty": []`) || !strings.Contains(body, `"foo": 1`) || !strings.Contains(body, `"command": "mine"`) {
		t.Fatalf("installed: %s", body)
	}
	if err := droidInstall(home, "/opt/agm", false); err != nil {
		t.Fatal(err)
	}
	body = read()
	if strings.Contains(body, "hook droid") || strings.Contains(body, "SessionStart") || !strings.Contains(body, `"Stop": []`) ||
		!strings.Contains(body, `"command": "mine"`) || !strings.Contains(body, `"matcher": "x"`) || !strings.Contains(body, `"Empty": []`) {
		t.Fatalf("uninstalled: %s", body)
	}
	if _, err := os.Stat(path + ".bak"); err == nil {
		t.Fatal("wrote a backup")
	}

	if err := os.Remove(dir + "/settings.json"); err != nil {
		t.Fatal(err)
	}
	write(path, `{"hooksDisabled":false}`)
	if err := droidInstall(home, "/opt/a;gm", true); err == nil || read() != `{"hooksDisabled":false}` {
		t.Fatalf("unsafe executable installed: %v", err)
	}
	if err := droidInstall(home, "/opt/agm", true); err != nil {
		t.Fatal(err)
	}
	if err := droidInstall(home, "/opt/agm", false); err != nil || strings.Contains(read(), "Stop") || !strings.Contains(read(), "hooksDisabled") {
		t.Fatalf("an absent event came back: %v %s", err, read())
	}
	target := path + ".user"
	if err := os.Rename(path, target); err != nil || os.Symlink(target, path) != nil {
		t.Fatal(err)
	}
	if err := droidInstall(home, "/opt/agm", true); err == nil || strings.Contains(read(), "hook droid") {
		t.Fatalf("install edited a linked config: %v", err)
	}
}

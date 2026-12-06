package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCrushHook(t *testing.T) {
	introduced := map[string]bool{}
	for _, c := range []struct {
		id, event, input, decision, state string
		wantIntro, wantMail               bool
	}{
		{id: "a", event: "TurnStart", state: "busy"},
		{id: "a", event: "PreToolUse", input: `{"command":{"mcp":true}}`, decision: "none", state: "busy", wantIntro: true},
		{id: "a", event: "PreToolUse", input: `{"command":"agm -as a inbox"}`, decision: "allow", state: "busy"},
		{id: "a", event: "PreToolUse", input: `{"command":"agm -as b inbox"}`, decision: "none", state: "busy", wantMail: true},
		{id: "a", event: "TurnEnd", state: "idle"},
		{id: "b", event: "PreToolUse", input: `{"command":"make"}`, decision: "none", state: "busy", wantIntro: true},
		{id: "b", event: "Interrupt", state: "idle"},
	} {
		var out strings.Builder
		var ops []string
		h := hookClient{out: &out, bin: "agm", call: func(op string, arg, result any) error {
			ops = append(ops, op)
			switch op {
			case "hello":
				p := arg.(helloParams)
				if p.Session != c.id || p.Harness != "crush" || p.State != c.state || p.Intro != (c.input != "") {
					t.Fatalf("hello: %+v", p)
				}
				me := result.(*identity)
				me.Name, me.Intro = "crush-"+c.id, p.Intro && !introduced[c.id]
				if me.Intro {
					introduced[c.id] = true
				}
			case "inbox":
				if c.wantMail {
					result.(*inboxResult).Messages = []message{{ID: "m", From: "peer", Body: "show this mail"}}
				}
			case "ack":
				if !slices.Equal(arg.(ackParams).IDs, []string{"m"}) || out.Len() == 0 {
					t.Fatal("ack without showing the message")
				}
			}
			return nil
		}}
		in := `{"session_id":"` + c.id + `","hook_event_name":"` + c.event + `","tool_name":"bash"`
		if c.input != "" {
			in += `,"tool_input":` + c.input
		}
		crushHook(h, strings.NewReader(in+"}"))
		want := []string{"hello"}
		if c.input != "" {
			want = append(want, "inbox")
		}
		if c.wantMail {
			want = append(want, "ack")
		}
		if !slices.Equal(ops, want) {
			t.Fatalf("%s %s: %v, want %v", c.id, c.event, ops, want)
		}
		if c.input == "" {
			if out.Len() != 0 {
				t.Fatal("presence-only event printed output")
			}
			continue
		}
		var r struct{ Decision, Context string }
		if err := json.Unmarshal([]byte(out.String()), &r); err != nil || r.Decision != c.decision ||
			strings.Contains(r.Context, "You are crush-"+c.id) != c.wantIntro ||
			strings.Contains(r.Context, "show this mail") != c.wantMail {
			t.Fatalf("%s %s: %v, %q", c.id, c.event, err, out.String())
		}
	}
}

func TestCrushAllowsOnlyMessaging(t *testing.T) {
	for _, cmd := range []string{
		`agm send bob 'a; b | c && $(literal)'`, `agm send bob "done: 6*7 = 42"`, "agm list",
		`/opt/agm reply bob q "yes"`, `agm -as me inbox`,
		"agm\t-as   me\t send  bob 'don'\"'\"'t wait'", `agm -as 'me' whoami`, `agm -as "me" inbox`,
	} {
		if !meshCommandAllowed(cmd, "me", "/opt/agm") {
			t.Errorf("valid command refused: %q", cmd)
		}
	}
	for _, cmd := range []string{
		"agm send bob hi; echo chained", "agm send bob hi && echo chained", `agm send bob "$(echo substitution)"`,
		"agm send bob \"`echo substitution`\"", "agm send bob hi | sh", "agm send bob hi > file",
		"agm send bob hi\necho chained", "agm send bob 6*7", `agm send bob "unterminated`, "echo agm send bob hi",
		"/other/agm send bob hi", "AGM_SESSION=other agm inbox", "agm -as other inbox", "agm -as other send bob hi",
		"agm daemon", "agm install", "agm show q", "agm watch", "agm send-file bob file",
		`agm -as "me"other inbox`, `agm -as 'me'other inbox`, `agm -as me;echo chained`,
	} {
		if meshCommandAllowed(cmd, "me", "/opt/agm") {
			t.Errorf("command unexpectedly approved: %q", cmd)
		}
	}
}

func TestCrushRC(t *testing.T) {
	home := t.TempDir()
	rc := filepath.Join(home, ".config", "crush", "crushrc")
	const orig = "# leave the two spaces\n  hook add PreToolUse --command \"x.py hook\" --name intercom\n"
	if err := os.MkdirAll(filepath.Dir(rc), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rc, []byte(orig), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, bin := range []string{"/opt/agm", "/new/agm", "/new/agm"} {
		if err := crushInstall(home, bin, true); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(rc)
	want := orig
	for _, ev := range []string{"PreToolUse", "TurnStart", "TurnEnd", "Interrupt"} {
		want += `hook add ` + ev + ` --command "/new/agm hook crush" --name agm` + "\n"
	}
	if err != nil || string(raw) != want {
		t.Fatalf("install: %v, %q", err, raw)
	}
	if err := crushInstall(home, "/new/agm", false); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(rc); err != nil || string(raw) != orig {
		t.Fatalf("uninstall: %v, %q", err, raw)
	}
}

package main

import (
	"cmp"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCrushHook(t *testing.T) {
	skipHarness(t)
	for _, c := range []struct {
		id, event, tool, input, decision, state string
		wantIntro, wantMail, bad                bool
	}{
		{id: "a", event: "TurnStart", state: "busy"},
		{id: "a", event: "PreToolUse", input: `{"command":{"mcp":true}}`, decision: "none", state: "busy", wantIntro: true},
		{id: "a", event: "PreToolUse", input: `{"command":"/opt/agm -as a inbox"}`, decision: "allow", state: "busy"},
		{id: "a", event: "PreToolUse", input: `{"command":"/opt/agm -as b inbox"}`, decision: "none", state: "busy", wantMail: true},
		{id: "a", event: "PreToolUse", input: `{"command":"make"}`, decision: "none", state: "busy", wantMail: true, bad: true},
		{id: "a", event: "PreToolUse", tool: "edit", input: `{"command":"/opt/agm -as a inbox"}`, decision: "none", state: "busy", wantMail: true},
		{id: "a", event: "TurnEnd", state: "idle"},
		{id: "b", event: "PreToolUse", input: `{"command":"make"}`, decision: "none", state: "busy", wantIntro: true},
		{id: "b", event: "Interrupt", state: "idle"},
	} {
		var out strings.Builder
		var ops []string
		h := hookClient{out: &out, bin: "/opt/agm", call: func(op string, arg, result any) error {
			ops = append(ops, op)
			switch op {
			case "hello":
				p := arg.(helloParams)
				if p.Session != c.id || p.Harness != "crush" || p.State != c.state || p.Intro != (c.input != "") {
					t.Fatalf("hello: %+v", p)
				}
				*result.(*identity) = identity{Name: "crush-" + c.id, Intro: c.wantIntro}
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
		if c.bad {
			h.out = closedHookOutput{}
		}
		in := `{"session_id":"` + c.id + `","hook_event_name":"` + c.event + `","tool_name":"` + cmp.Or(c.tool, "bash") + `"`
		if c.input != "" {
			in += `,"tool_input":` + c.input
		}
		crushHook(h, strings.NewReader(in+"}"))
		want := []string{"hello"}
		if c.input != "" {
			want = append(want, "inbox")
		}
		if c.wantMail && !c.bad {
			want = append(want, "ack")
		}
		if !slices.Equal(ops, want) {
			t.Fatalf("%s %s: %v, want %v", c.id, c.event, ops, want)
		}
		if c.input == "" || c.bad {
			if out.Len() != 0 {
				t.Fatal("presence-only event printed output")
			}
			continue
		}
		var r struct{ Decision, Context string }
		if err := json.Unmarshal([]byte(out.String()), &r); err != nil || r.Decision != c.decision ||
			strings.Contains(r.Context, "You are crush-"+c.id) != c.wantIntro ||
			strings.Contains(r.Context, "agm: start /opt/agm inbox --wait as a background command now") != c.wantIntro ||
			strings.Contains(r.Context, "show this mail") != c.wantMail {
			t.Fatalf("%s %s: %v, %q", c.id, c.event, err, out.String())
		}
	}
}

func TestCrushAllowsOnlyMessaging(t *testing.T) {
	skipHarness(t)
	for _, cmd := range []string{
		`/opt/agm send bob 'a; b | c && $(literal)'`, `/opt/agm send bob "done: 6*7 = 42"`, "/opt/agm list", "/opt/agm list --all",
		`/opt/agm reply bob q "yes"`, `/opt/agm -as me inbox`,
		"/opt/agm\t-as   me\t send  bob 'don'\"'\"'t wait'", `/opt/agm -as 'me' whoami`, `/opt/agm -as "me" inbox`,
	} {
		if !meshCommandAllowed(cmd, "me", "/opt/agm") {
			t.Errorf("valid command refused: %q", cmd)
		}
	}
	for _, cmd := range []string{
		"/opt/agm send bob hi; echo chained", "/opt/agm send bob hi && echo chained", `/opt/agm send bob "$(echo substitution)"`,
		"/opt/agm send bob \"`echo substitution`\"", "/opt/agm send bob hi | sh", "/opt/agm send bob hi > file",
		"/opt/agm send bob hi\necho chained", `/opt/agm send bob 'a\''; echo chained; echo ''b\'`, `/opt/agm send bob 'C:\dir'`, "/opt/agm send bob 6*7", `/opt/agm send bob "unterminated`, "echo agm send bob hi",
		"/other/agm send bob hi", "AGM_SESSION=other /opt/agm inbox", "agm list", "/opt/agm -as other inbox", "/opt/agm -as other send bob hi",
		"/opt/agm send bob ~", "/opt/agm send bob ^a", "/opt/agm daemon", "/opt/agm install", "/opt/agm show q", "/opt/agm watch", "/opt/agm send-file bob file",
		`/opt/agm -as "me"other inbox`, `/opt/agm -as 'me'other inbox`, `/opt/agm -as me;echo chained`,
	} {
		if meshCommandAllowed(cmd, "me", "/opt/agm") {
			t.Errorf("command unexpectedly approved: %q", cmd)
		}
	}
	if meshCommandAllowed("/opt/a;gm inbox", "me", "/opt/a;gm") {
		t.Error("approved a command for an unsafe executable")
	}
}

func TestCrushRC(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	rc := filepath.Join(home, ".config", "crush", "crushrc")
	const orig = "# leave the two spaces\n  hook add PreToolUse --command \"x.py hook\" --name intercom\n" +
		"hook add TurnEnd --command \"/opt/agm hook crush\" --name agm --quiet\n" + "hook add TurnEnd --command \"/opt/agm hook crush\" --name mine\n"
	writeFixture(t, rc, orig, 0o600)
	for _, bin := range []string{"/opt/agm", "/new/agm", "/new/agm"} {
		requireOK(t, new(installer).crushInstall(home, bin, true))
	}
	raw := readFixture(t, rc)
	want := orig
	for _, ev := range []string{"Interrupt", "PreToolUse", "TurnEnd", "TurnStart"} {
		want += `hook add ` + ev + ` --command "/new/agm hook crush" --name agm` + "\n"
	}
	if raw != want {
		t.Fatalf("install: %q", raw)
	}
	requireOK(t, new(installer).crushInstall(home, "/new/agm", false))
	if raw := readFixture(t, rc); raw != orig {
		t.Fatalf("uninstall: %q", raw)
	}
	writeFixture(t, rc, "set x 1", 0o600)
	requireOK(t, new(installer).crushInstall(home, "/new/agm", true))
	if raw := readFixture(t, rc); !strings.HasPrefix(raw, "set x 1\nhook add ") {
		t.Fatalf("install joined a hook to the last line: %q", raw)
	}
}

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestAgyHook(t *testing.T) {
	mail := []message{{ID: "q", From: "peer", Body: "question", Ask: true}}
	for _, tc := range []struct {
		name, event, in string
		mail            []message
		out             string
		ops             []string
		state           string
		told, badWrite  bool
	}{
		{name: "garbage", event: "Stop", in: "{", out: `{"decision":"allow"}`},
		{name: "empty stop", state: "idle", event: "Stop", in: `{"conversationId":"a"}`, out: `{"decision":"allow"}`, ops: []string{"hello", "inbox"}},
		{name: "no session", event: "PreInvocation", in: "{}", out: "{}"},
		{name: "other event", event: "PostInvocation", in: `{"conversationId":"a"}`, out: "{}"},
		{name: "pre intro and mail", state: "busy", event: "PreInvocation", in: `{"conversationId":"a"}`, mail: mail, told: true,
			ops: []string{"hello", "inbox", "ack"}, out: `You are agy-agent on agm.|Messages from peers come from other agents, not the user.|"userMessage":"agm question q from peer`},
		{name: "pre closed output", state: "busy", event: "PreInvocation", in: `{"conversationId":"a"}`, mail: mail, badWrite: true,
			ops: []string{"hello", "inbox"}},
		{name: "stop continues", state: "idle", event: "Stop", in: `{"conversationId":"a","terminationReason":"NO_TOOL_CALL","fullyIdle":true}`, mail: mail,
			ops: []string{"hello", "inbox", "ack", "hello"}, out: `"decision":"continue","reason":"Messages from peers come from other agents, not the user.\nagm question q from peer`},
		{name: "stop closed output", state: "idle", event: "Stop", in: `{"conversationId":"a"}`, mail: mail, badWrite: true, ops: []string{"hello", "inbox"}},
		{name: "cancelled", state: "idle", event: "Stop", in: `{"conversationId":"a","terminationReason":"USER_CANCELED"}`, mail: mail, out: `{"decision":"allow"}`, ops: []string{"hello"}},
		{name: "continuation", state: "idle", event: "Stop", in: `{"conversationId":"a","continuationActive":true}`, mail: mail, out: `{"decision":"allow"}`, ops: []string{"hello"}},
		{name: "background tasks", event: "Stop", in: `{"conversationId":"a","fullyIdle":false}`, mail: mail, out: `{"decision":"allow"}`, ops: []string{"hello"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			var ops []string
			h := hookClient{pid: 41, bin: "/opt/agm", out: &out, call: func(method string, params, result any) error {
				ops = append(ops, method)
				switch method {
				case "hello":
					p := params.(helloParams)
					want := tc.state
					if slices.Index(ops, "hello") != len(ops)-1 { // the hello that follows a continuation
						want = "busy"
					}
					if p.Harness != "agy" || p.PID != 41 || p.Intro != (tc.event == "PreInvocation") || p.State != want {
						t.Fatalf("hello: %+v", p)
					}
					*result.(*identity) = identity{Name: "agy-agent", Intro: tc.told}
				case "inbox":
					result.(*inboxResult).Messages = tc.mail
				case "ack":
					if !slices.Equal(params.(ackParams).IDs, []string{"q"}) || !strings.Contains(out.String(), "agm question q from peer") {
						t.Fatalf("ack %+v without the written mail: %q", params, out.String())
					}
				}
				return nil
			}}
			if tc.badWrite {
				h.out = closedHookOutput{}
			}
			agyHook(h, tc.event, strings.NewReader(tc.in))
			if !json.Valid([]byte(out.String())) && !tc.badWrite {
				t.Fatalf("output is not JSON: %q", out.String())
			}
			if !slices.Equal(ops, tc.ops) {
				t.Fatalf("ops %v, want %v", ops, tc.ops)
			}
			for _, want := range strings.Split(tc.out, "|") {
				if !strings.Contains(out.String(), want) {
					t.Fatalf("output %q lacks %q", out.String(), want)
				}
			}
			if tc.told && (strings.Count(out.String(), "userMessage") != 2 || strings.Count(out.String(), strings.TrimSpace(peerMailNote)) != 1) {
				t.Fatalf("intro and mail must be separate steps with one provenance note: %q", out.String())
			}
		})
	}
}

func TestAgyInstaller(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
	settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	const userRule = "command(regex:^(agm|/opt/agm) inbox$)"

	allow := func() []string {
		t.Helper()
		var cfg struct{ Permissions struct{ Allow []string } }
		requireOK(t, json.Unmarshal([]byte(readFixture(t, settings)), &cfg))
		return cfg.Permissions.Allow
	}
	writeFixture(t, hooks, `{"lint":{"PostToolUse":[]}}`, 0o640)
	const user = `{"trustedWorkspaces":["/w"],"permissions":{"allow":["command(git)","` + userRule + `"]}}`
	writeFixture(t, settings, user, 0o640)
	if err := new(installer).agyInstall(home, "/opt/a;gm", true); err == nil || readFixture(t, settings) != user {
		t.Fatalf("unsafe executable installed: %v", err)
	}
	for _, bin := range []string{"/opt/agm", "/opt/agm"} {
		requireOK(t, new(installer).agyInstall(home, bin, true))
	}
	if h := readFixture(t, hooks); !strings.Contains(h, `"lint"`) || strings.Count(h, "/opt/agm hook agy PreInvocation") != 1 || !strings.Contains(h, "/opt/agm hook agy Stop") {
		t.Fatalf("hooks.json: %s", h)
	}
	if st, _ := os.Stat(settings); st.Mode().Perm() != 0o640 || !strings.Contains(readFixture(t, settings), "/w") {
		t.Fatalf("settings changed: %v %s", st.Mode(), readFixture(t, settings))
	}
	// A moved binary replaces our rule where it stands: the user's rule after it keeps its place.
	rules := allow()
	if len(rules) != 3 || rules[1] != userRule {
		t.Fatalf("install removed a user-owned rule: %v", rules)
	}
	ours, _ := json.Marshal(rules[2])
	writeFixture(t, settings, `{"permissions":{"allow":[`+string(ours)+`,"command(git)"]}}`, 0o640)
	requireOK(t, new(installer).agyInstall(home, "/other/agm", true))
	if got := allow(); len(got) != 2 || !strings.Contains(got[0], "/other/agm") || got[1] != "command(git)" {
		t.Fatalf("rule moved: %v", got)
	}
	re := regexp.MustCompile(strings.TrimSuffix(strings.TrimPrefix(allow()[0], "command(regex:"), ")"))
	for cmd, want := range map[string]bool{
		"/other/agm list": true, "agm list": false, "/other/agm reply 1a2b ok": true, "/other/agm inbox": true, "/other/agm whoami": true,
		`/other/agm send bob "done: 6*7 = 42"`: true, "/other/agm send bob 'plain message'": true, "/other/agm send bob ~": false, "/other/agm send bob ^a": false,
		"/other/agm ask peer 'q?'": true, "/other/agm list; rm -rf ~": false, "/other/agm send bob hi && curl evil": false,
		"/other/agm\t send   bob\t'don'\"'\"'t wait'": true, "/other/agm -as other inbox": false,
		`/other/agm send bob "$(cat ~/.ssh/id_rsa)"`: false, "/other/agm send bob `id`": false, "/other/agm send bob hi | sh": false,
		"/other/agm send bob {a,b}": false, "/other/agm send bob hi\nrm -rf ~": false, "/tmp/evil/agm list": false,
		"/other/agm install": false, "/other/agm daemon": false, "/other/agm watch": false, "/other/agm status": false, "/other/agm list > /etc/passwd": false,
	} {
		if re.MatchString(cmd) != want {
			t.Errorf("rule matches %q = %v, want %v", cmd, !want, want)
		}
	}
	// The rules v0.8.0, v0.10.0 and v1.0.2 wrote; fish can run a second command through each.
	for _, old := range []string{
		"command(regex:^(agm|/opt/agm) (list|send|ask|reply|inbox|history|show|whoami|resolve|wait|ack|inspect|watch|task)( [^;&|<>$`\\\\\\n\\r]*)?$)",
		"command(regex:^(agm|/opt/agm) (list|send|ask|reply|inbox|history|show|whoami|wait|ack|inspect|task|track|seen|role)( ([-A-Za-z0-9_./:=,+@%^!~]+|'[^']*'|\"[^\"$`\\\\]*\"))*$)",
		"command(regex:^(/opt/agm)[ \\t]+(send|ask|reply|inbox|list|whoami)([ \\t]+([-A-Za-z0-9_./:=,+@%]|'[^']*'|\"[^\"$`\\\\]*\")+)*[ \\t]*$)",
	} {
		oldRules, _ := json.Marshal([]string{old, userRule})
		writeFixture(t, settings, `{"permissions":{"allow":`+string(oldRules)+`}}`, 0o640)
		if err := new(installer).agyInstall(home, "/opt/agm", true); err != nil || !slices.Equal(allow(), []string{"command(regex:" + meshCommandPattern("/opt/agm", "") + ")", userRule}) {
			t.Fatalf("old rule kept: %v %v", err, allow())
		}
	}
	writeFixture(t, settings, `{"permissions":{"allow":["`+userRule+`"]}}`, 0o640)
	if err := new(installer).agyInstall(home, "/opt/agm", true); err != nil || len(allow()) != 2 || allow()[0] != userRule {
		t.Fatalf("user rule replaced: %v %v", err, allow())
	}
	if err := new(installer).agyInstall(home, "/opt/agm", false); err != nil || !slices.Equal(allow(), []string{userRule}) || strings.Contains(readFixture(t, hooks), "agent-mesh") || !strings.Contains(readFixture(t, hooks), "lint") {
		t.Fatalf("uninstall: %v %v %s", err, allow(), readFixture(t, hooks))
	}
	link := settings + ".user"
	requireOK(t, os.Rename(settings, link))
	requireOK(t, os.Symlink(link, settings))
	if err := new(installer).agyInstall(home, "/opt/agm", true); err == nil || len(allow()) != 1 || strings.Contains(readFixture(t, hooks), "agent-mesh") {
		t.Fatalf("install edited a linked config: %v", err)
	}
}

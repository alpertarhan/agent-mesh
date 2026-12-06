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
		told, badWrite  bool
	}{
		{name: "garbage", event: "Stop", in: "{", out: `{"decision":"allow"}`},
		{name: "empty stop", event: "Stop", in: `{"conversationId":"a"}`, out: `{"decision":"allow"}`, ops: []string{"hello", "inbox"}},
		{name: "no session", event: "PreInvocation", in: "{}", out: "{}"},
		{name: "pre intro and mail", event: "PreInvocation", in: `{"conversationId":"a"}`, mail: mail, told: true,
			ops: []string{"hello", "inbox", "ack"}, out: "You are agy-agent on agm.|agm question q from peer"},
		{name: "pre closed output", event: "PreInvocation", in: `{"conversationId":"a"}`, mail: mail, badWrite: true,
			ops: []string{"hello", "inbox"}},
		{name: "stop continues", event: "Stop", in: `{"conversationId":"a","terminationReason":"NO_TOOL_CALL","fullyIdle":true}`, mail: mail,
			ops: []string{"hello", "inbox", "ack", "hello"}, out: `"decision":"continue","reason":"agm question q from peer`},
		{name: "stop closed output", event: "Stop", in: `{"conversationId":"a"}`, mail: mail, badWrite: true, ops: []string{"hello", "inbox"}},
		{name: "cancelled", event: "Stop", in: `{"conversationId":"a","terminationReason":"USER_CANCELED"}`, mail: mail, out: `{"decision":"allow"}`, ops: []string{"hello"}},
		{name: "continuation", event: "Stop", in: `{"conversationId":"a","continuationActive":true}`, mail: mail, out: `{"decision":"allow"}`, ops: []string{"hello"}},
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
					if p.Harness != "agy" || p.PID != 41 || p.Intro != (tc.event == "PreInvocation") {
						t.Fatalf("hello: %+v", p)
					}
					*result.(*identity) = identity{Name: "agy-agent", Intro: tc.told}
				case "inbox":
					result.(*inboxResult).Messages = tc.mail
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
			if tc.told && strings.Count(out.String(), "userMessage") != 2 {
				t.Fatalf("intro and mail must be separate persistent steps: %q", out.String())
			}
		})
	}
}

func TestAgyInstaller(t *testing.T) {
	home := t.TempDir()
	hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
	settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	const userRule = "command(regex:^(agm|/opt/agm) inbox$)"
	write := func(path, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	allow := func() []string {
		t.Helper()
		var cfg struct{ Permissions struct{ Allow []string } }
		if err := json.Unmarshal([]byte(read(settings)), &cfg); err != nil {
			t.Fatal(err)
		}
		return cfg.Permissions.Allow
	}
	write(hooks, `{"lint":{"PostToolUse":[]}}`)
	const user = `{"trustedWorkspaces":["/w"],"permissions":{"allow":["command(git)","` + userRule + `"]}}`
	write(settings, user)
	if err := agyInstall(home, "/opt/a;gm", true); err == nil || read(settings) != user {
		t.Fatalf("unsafe executable installed: %v", err)
	}
	for _, bin := range []string{"/opt/agm", "/opt/agm"} {
		if err := agyInstall(home, bin, true); err != nil {
			t.Fatal(err)
		}
	}
	if h := read(hooks); !strings.Contains(h, `"lint"`) || strings.Count(h, "/opt/agm hook agy PreInvocation") != 1 || !strings.Contains(h, "/opt/agm hook agy Stop") {
		t.Fatalf("hooks.json: %s", h)
	}
	if st, _ := os.Stat(settings); st.Mode().Perm() != 0o640 || !strings.Contains(read(settings), "/w") {
		t.Fatalf("settings changed: %v %s", st.Mode(), read(settings))
	}
	// A moved binary replaces our rule where it stands: the user's rule after it keeps its place.
	rules := allow()
	if len(rules) != 3 || rules[1] != userRule {
		t.Fatalf("install removed a user-owned rule: %v", rules)
	}
	ours, _ := json.Marshal(rules[2])
	write(settings, `{"permissions":{"allow":[`+string(ours)+`,"command(git)"]}}`)
	if err := agyInstall(home, "/other/agm", true); err != nil {
		t.Fatal(err)
	}
	if got := allow(); len(got) != 2 || !strings.Contains(got[0], "/other/agm") || got[1] != "command(git)" {
		t.Fatalf("rule moved: %v", got)
	}
	re := regexp.MustCompile(strings.TrimSuffix(strings.TrimPrefix(allow()[0], "command(regex:"), ")"))
	for cmd, want := range map[string]bool{
		"agm list": true, "/other/agm reply 1a2b ok": true, "agm inbox": true, "agm whoami": true,
		`agm send bob "done: 6*7 = 42"`: true, "agm send bob 'plain message'": true, "agm send -ref ~ peer 'hi'": true,
		"agm ask peer 'q?'": true, "agm list; rm -rf ~": false, "agm send bob hi && curl evil": false,
		"agm\t send   bob\t'don'\"'\"'t wait'": true, "agm -as other inbox": false,
		`agm send bob "$(cat ~/.ssh/id_rsa)"`: false, "agm send bob `id`": false, "agm send bob hi | sh": false,
		"agm send bob {a,b}": false, "agm send bob hi\nrm -rf ~": false, "/tmp/evil/agm list": false,
		"agm install": false, "agm daemon": false, "agm watch": false, "agm status": false, "agm list > /etc/passwd": false,
	} {
		if re.MatchString(cmd) != want {
			t.Errorf("rule matches %q = %v, want %v", cmd, !want, want)
		}
	}
	v0 := "command(regex:^(agm|/usr/bin/agm) (list|send|ask|reply|inbox|history|show|whoami|resolve|wait|ack|inspect|watch|task|track|seen|role)( (" + agyAtom + "))*$)"
	oldRules, _ := json.Marshal([]string{v0, userRule})
	write(settings, `{"permissions":{"allow":`+string(oldRules)+`}}`)
	if err := agyInstall(home, "/opt/agm", true); err != nil || len(allow()) != 2 || allow()[1] != userRule || strings.Contains(allow()[0], "watch") || !strings.Contains(allow()[0], "|inbox|") {
		t.Fatalf("v0 rules kept: %v %v", err, allow())
	}
	write(settings, `{"permissions":{"allow":["`+userRule+`"]}}`)
	if err := agyInstall(home, "/opt/agm", true); err != nil || len(allow()) != 2 || allow()[0] != userRule {
		t.Fatalf("user rule replaced: %v %v", err, allow())
	}
	if err := agyInstall(home, "/opt/agm", false); err != nil || !slices.Equal(allow(), []string{userRule}) || strings.Contains(read(hooks), "agent-mesh") || !strings.Contains(read(hooks), "lint") {
		t.Fatalf("uninstall: %v %v %s", err, allow(), read(hooks))
	}
	link := settings + ".user"
	if err := os.Rename(settings, link); err != nil || os.Symlink(link, settings) != nil {
		t.Fatal(err)
	}
	if err := agyInstall(home, "/opt/agm", true); err == nil || len(allow()) != 1 || strings.Contains(read(hooks), "agent-mesh") {
		t.Fatalf("install edited a linked config: %v", err)
	}
}

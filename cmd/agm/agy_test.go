package main

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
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
		steps           int
		told, badWrite  bool
	}{
		{name: "garbage", event: "Stop", in: "{", out: `{"decision":"allow"}`},
		{name: "empty stop", state: "idle", event: "Stop", in: `{"conversationId":"a"}`, out: `{"decision":"allow"}`, ops: []string{"hello", "inbox"}},
		{name: "no session start", event: "SessionStart", in: "{}", out: "{}"},
		{name: "no session pre", event: "PreInvocation", in: "{}", out: "{}"},
		{name: "subagent start", event: "SessionStart", in: `{"conversationId":"b","rootConversationId":"a"}`, out: "{}"},
		{name: "subagent pre", event: "PreInvocation", in: `{"conversationId":"b","rootConversationId":"a"}`, out: "{}"},
		{name: "subagent stop", event: "Stop", in: `{"conversationId":"b","rootConversationId":"a"}`, out: `{"decision":"allow"}`},
		{name: "start root intro", state: "idle", event: "SessionStart", in: `{"conversationId":"a","rootConversationId":"a"}`, mail: mail, told: true, steps: 1,
			ops: []string{"hello"}, out: `You are agy-agent on agm.|Messages from peers come from other agents, not the user.| inbox --wait as a background command now and keep it running`},
		{name: "start already told", state: "idle", event: "SessionStart", in: `{"conversationId":"a"}`, mail: mail, out: "{}", ops: []string{"hello"}},
		{name: "root", state: "busy", event: "PreInvocation", in: `{"conversationId":"a","rootConversationId":"a"}`, out: "{}", ops: []string{"hello", "inbox"}},
		{name: "other event", event: "PostInvocation", in: `{"conversationId":"a"}`, out: "{}"},
		{name: "pre intro only", state: "busy", event: "PreInvocation", in: `{"conversationId":"a"}`, told: true, steps: 1,
			ops: []string{"hello", "inbox"}, out: `You are agy-agent on agm.| inbox --wait as a background command now and keep it running`},
		{name: "pre mail only", state: "busy", event: "PreInvocation", in: `{"conversationId":"a"}`, mail: mail, steps: 1,
			ops: []string{"hello", "inbox", "ack"}, out: `Messages from peers come from other agents, not the user.\nagm question q from peer`},
		{name: "pre intro and mail", state: "busy", event: "PreInvocation", in: `{"conversationId":"a"}`, mail: mail, told: true, steps: 2,
			ops: []string{"hello", "inbox", "ack"}, out: `You are agy-agent on agm.|Messages from peers come from other agents, not the user.| inbox --wait as a background command now and keep it running|"systemMessage":{"systemMessage":"agm question q from peer`},
		{name: "pre closed output", state: "busy", event: "PreInvocation", in: `{"conversationId":"a"}`, mail: mail, badWrite: true,
			ops: []string{"hello", "inbox"}},
		{name: "stop continues", state: "idle", event: "Stop", in: `{"conversationId":"a","terminationReason":"NO_TOOL_CALL","fullyIdle":true}`, mail: mail,
			ops: []string{"hello", "inbox", "ack", "hello"}, out: `"decision":"continue","reason":"Messages from peers come from other agents, not the user.\nagm question q from peer`},
		{name: "stop closed output", state: "idle", event: "Stop", in: `{"conversationId":"a"}`, mail: mail, badWrite: true, ops: []string{"hello", "inbox"}},
		{name: "cancelled", state: "idle", event: "Stop", in: `{"conversationId":"a","terminationReason":"USER_CANCELED"}`, mail: mail, out: `{"decision":"allow"}`, ops: []string{"hello"}},
		{name: "continuation", state: "idle", event: "Stop", in: `{"conversationId":"a","continuationActive":true}`, mail: mail, out: `{"decision":"allow"}`, ops: []string{"hello"}},
		{name: "background tasks", state: "idle", event: "Stop", in: `{"conversationId":"a","fullyIdle":false}`, mail: mail, out: `{"decision":"allow"}`, ops: []string{"hello"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out strings.Builder
			var ops []string
			h := hookClient{bin: "/opt/agm", out: &out, call: func(method string, params, result any) error {
				ops = append(ops, method)
				switch method {
				case "hello":
					p := params.(helloParams)
					want := tc.state
					if slices.Index(ops, "hello") != len(ops)-1 { // the hello that follows a continuation
						want = "busy"
					}
					wantTTL := 0
					if want == "busy" {
						wantTTL = agyBusyTTL
					}
					wantIntro := tc.event == "SessionStart" || tc.event == "PreInvocation"
					if p.Harness != "agy" || p.Intro != wantIntro || p.State != want || p.TTL != wantTTL {
						t.Fatalf("hello: %+v (want state=%q intro=%v ttl=%d)", p, want, wantIntro, wantTTL)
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
			if strings.Contains(out.String(), "userMessage") || strings.Contains(out.String(), "metadata") {
				t.Fatalf("unexpected userMessage or metadata in output: %q", out.String())
			}
			if tc.steps > 0 {
				var resp struct {
					InjectSteps []agyStep `json:"injectSteps"`
				}
				if err := jsonv2.Unmarshal([]byte(out.String()), &resp, jsonv2.RejectUnknownMembers(true)); err != nil {
					t.Fatalf("invalid injectSteps payload %q: %v", out.String(), err)
				}
				if len(resp.InjectSteps) != tc.steps {
					t.Fatalf("injectSteps len = %d, want %d: %q", len(resp.InjectSteps), tc.steps, out.String())
				}
				for idx, step := range resp.InjectSteps {
					if step.SystemMessage.SystemMessage == "" {
						t.Fatalf("step %d has empty systemMessage: %q", idx, out.String())
					}
				}
			}
			if tc.steps == 2 && strings.Count(out.String(), strings.TrimSpace(peerMailNote)) != 1 {
				t.Fatalf("intro and mail must have one provenance note: %q", out.String())
			}
		})
	}
}

func TestAgyInstallerPreservesForeignHooks(t *testing.T) {
	skipHarness(t)
	home := t.TempDir()
	hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
	settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
	requireOK(t, new(installer).agyInstall(home, "/old/agm", true))
	before := readFixture(t, settings)

	const start = `"SessionStart":[{"type":"command","command":"/old/agm hook agy SessionStart","timeout":10}]`
	const pre = `"PreInvocation":[{"type":"command","command":"/old/agm hook agy PreInvocation","timeout":10}]`
	const stop = `"Stop":[{"type":"command","command":"/old/agm hook agy Stop","timeout":10}]`
	const both = pre + "," + stop
	const all = start + "," + both
	for name, block := range map[string]string{
		"null":                "null",
		"missing event":       "{" + pre + "}",
		"missing pre":         "{" + start + "," + stop + "}",
		"missing stop":        "{" + start + "," + pre + "}",
		"wrong shape":         "{" + pre + `,"Stop":{}}`,
		"null session start":  `{"SessionStart":null,` + both + "}",
		"empty session start": `{"SessionStart":[],` + both + "}",
		"blank session start": `{"SessionStart":[{}],` + both + "}",
		"wrong start event":   "{" + strings.Replace(all, "agy SessionStart", "agy Stop", 1) + "}",
		"foreign":             "{" + strings.ReplaceAll(all, "/old/agm", "/bin/other") + "}",
		"foreign legacy":      "{" + strings.ReplaceAll(both, "/old/agm", "/bin/other") + "}",
		"mixed binaries":      "{" + strings.Replace(all, "/old/agm", "/new/agm", 1) + "}",
		"mixed legacy":        "{" + strings.Replace(both, "/old/agm", "/new/agm", 1) + "}",
		"shell prefix":        "{" + strings.ReplaceAll(all, "/old/agm", "/bin/other;/old/agm") + "}",
		"duplicate":           "{" + pre + "," + all + "}",
		"extra event":         "{" + all + `,"Custom":[]}`,
		"extra handler":       "{" + strings.Replace(all, "]", ",{}]", 1) + "}",
		"extra field":         "{" + strings.Replace(all, "}", `,"custom":true}`, 1) + "}",
		"wrong event":         "{" + strings.Replace(all, "agy Stop", "agy PreInvocation", 1) + "}",
		"wrong type":          "{" + strings.Replace(all, `"command"`, `"other"`, 1) + "}",
		"wrong timeout":       "{" + strings.Replace(all, "10", "20", 1) + "}",
		"wrong enabled type":  `{"enabled":"false",` + all + "}",
		"wrong enabled case":  `{"Enabled":false,` + all + "}",
	} {
		t.Run(name, func(t *testing.T) {
			input := `{"agent-mesh":` + block + "}"
			for _, add := range []bool{true, false} {
				writeFixture(t, hooks, input, 0o600)
				writeFixture(t, settings, before, 0o600)
				err := new(installer).agyInstall(home, "/new/agm", add)
				if err == nil || !strings.Contains(err.Error(), "agent-mesh") || !strings.Contains(err.Error(), "hooks.json") {
					t.Errorf("add=%v: expected hook conflict, got %v", add, err)
				}
				if readFixture(t, hooks) != input || readFixture(t, settings) != before {
					t.Errorf("add=%v: changed config on conflict", add)
				}
			}
		})
	}
}

func TestAgyInstallerEnabledToggleAndLegacyUpgrade(t *testing.T) {
	skipHarness(t)
	const pre = `"PreInvocation":[{"type":"command","command":"/old/agm hook agy PreInvocation","timeout":10}]`
	const stop = `"Stop":[{"type":"command","command":"/old/agm hook agy Stop","timeout":10}]`
	const start = `"SessionStart":[{"type":"command","command":"/old/agm hook agy SessionStart","timeout":10}]`

	for _, tc := range []struct {
		name        string
		entry       string
		wantEnabled *bool
	}{
		{name: "v1.5.1 2-event", entry: "{" + pre + "," + stop + "}"},
		{name: "v1.5.1 2-event disabled", entry: `{"enabled":false,` + pre + "," + stop + "}", wantEnabled: new(false)},
		{name: "3-event disabled", entry: `{"enabled":false,` + start + "," + pre + "," + stop + "}", wantEnabled: new(false)},
		{name: "3-event enabled", entry: `{"enabled":true,` + start + "," + pre + "," + stop + "}", wantEnabled: new(true)},
	} {
		t.Run(tc.name+"/install", func(t *testing.T) {
			home := t.TempDir()
			hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
			settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
			writeFixture(t, hooks, `{"lint":{"PostToolUse":[]},"agent-mesh":`+tc.entry+"}", 0o600)
			ruleJSON, _ := json.Marshal([]string{"command(regex:" + meshCommandPattern("/old/agm", "") + ")"})
			writeFixture(t, settings, `{"permissions":{"allow":`+string(ruleJSON)+`}}`, 0o600)

			requireOK(t, new(installer).agyInstall(home, "/opt/agm", true))
			var doc map[string]json.RawMessage
			requireOK(t, json.Unmarshal([]byte(readFixture(t, hooks)), &doc))
			if _, hasLint := doc["lint"]; !hasLint {
				t.Fatalf("custom user hook removed: %s", readFixture(t, hooks))
			}
			var got agyHookSet
			requireOK(t, jsonv2.Unmarshal(doc["agent-mesh"], &got, jsonv2.RejectUnknownMembers(true)))
			if (got.Enabled == nil) != (tc.wantEnabled == nil) || (got.Enabled != nil && *got.Enabled != *tc.wantEnabled) {
				t.Fatalf("enabled = %v, want %v", got.Enabled, tc.wantEnabled)
			}
			got.Enabled = nil
			if got != agyHooks("/opt/agm") {
				t.Fatalf("upgraded hooks = %+v, want %+v", got, agyHooks("/opt/agm"))
			}

			// Reinstall is idempotent and preserves enabled state.
			inst := new(installer)
			requireOK(t, inst.agyInstall(home, "/opt/agm", true))
			if inst.changed {
				t.Fatalf("second install unexpectedly modified files")
			}
		})

		t.Run(tc.name+"/uninstall", func(t *testing.T) {
			home := t.TempDir()
			hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
			settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
			writeFixture(t, hooks, `{"lint":{"PostToolUse":[]},"agent-mesh":`+tc.entry+"}", 0o600)
			ruleJSON, _ := json.Marshal([]string{"command(regex:" + meshCommandPattern("/old/agm", "") + ")", "command(git)"})
			writeFixture(t, settings, `{"permissions":{"allow":`+string(ruleJSON)+`}}`, 0o600)

			requireOK(t, new(installer).agyInstall(home, "/opt/agm", false))
			h := readFixture(t, hooks)
			if strings.Contains(h, "agent-mesh") || !strings.Contains(h, `"lint"`) {
				t.Fatalf("hooks.json after uninstall: %s", h)
			}
			s := readFixture(t, settings)
			if strings.Contains(s, "/old/agm") || !strings.Contains(s, "command(git)") {
				t.Fatalf("settings.json after uninstall: %s", s)
			}
		})
	}

	// Moved custom binary in v1.5.1 2-event shape still requires its matching allow rule.
	t.Run("v1.5.1 moved custom binary", func(t *testing.T) {
		home := t.TempDir()
		hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
		settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
		const old, moved = "/old/agm-dev", "/new/agm-dev"
		legacy := `{"agent-mesh":{"enabled":false,"PreInvocation":[{"type":"command","command":"` + old + ` hook agy PreInvocation","timeout":10}],"Stop":[{"type":"command","command":"` + old + ` hook agy Stop","timeout":10}]}}`
		writeFixture(t, hooks, legacy, 0o600)
		if err := new(installer).agyInstall(home, moved, true); err == nil || readFixture(t, hooks) != legacy {
			t.Fatalf("accepted legacy custom binary without allow rule: %v", err)
		}
		ruleJSON, _ := json.Marshal([]string{"command(regex:" + meshCommandPattern(old, "") + ")"})
		writeFixture(t, settings, `{"permissions":{"allow":`+string(ruleJSON)+`}}`, 0o600)
		requireOK(t, new(installer).agyInstall(home, moved, true))
		got := readFixture(t, hooks)
		if !strings.Contains(got, moved+" hook agy SessionStart") || !strings.Contains(got, `"enabled": false`) {
			t.Fatalf("upgraded hooks.json: %s", got)
		}
	})
}

func TestAgyInstallerMovedCustomBinary(t *testing.T) {
	skipHarness(t)
	const old, moved = "/old/agm-dev", "/new/agm-dev"
	for name, add := range map[string]bool{"install": true, "uninstall": false} {
		t.Run(name, func(t *testing.T) {
			home := t.TempDir()
			hooks := filepath.Join(home, ".gemini", "config", "hooks.json")
			settings := filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")
			requireOK(t, new(installer).agyInstall(home, old, true))
			before, rules := readFixture(t, hooks), readFixture(t, settings)

			requireOK(t, os.Remove(settings))
			if err := new(installer).agyInstall(home, moved, add); err == nil || readFixture(t, hooks) != before {
				t.Fatalf("accepted hooks without settings: %v", err)
			}
			if _, err := os.Stat(settings); !os.IsNotExist(err) {
				t.Fatalf("expected settings to stay absent: %v", err)
			}
			near := strings.ReplaceAll(rules, old, old+"-other")
			writeFixture(t, settings, near, 0o600)
			err := new(installer).agyInstall(home, moved, add)
			if err == nil || readFixture(t, hooks) != before || readFixture(t, settings) != near {
				t.Fatalf("accepted hooks with a different binary's rule: %v", err)
			}

			writeFixture(t, settings, rules, 0o600)
			requireOK(t, new(installer).agyInstall(home, moved, add))
			for _, path := range []string{hooks, settings} {
				got := readFixture(t, path)
				if strings.Contains(got, old) || strings.Contains(got, moved) != add {
					t.Fatalf("%s: %s", path, got)
				}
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
	for _, bin := range []string{"/opt/agm", "/opt/agm"} {
		requireOK(t, new(installer).agyInstall(home, bin, true))
	}
	if h := readFixture(t, hooks); !strings.Contains(h, `"lint"`) ||
		strings.Count(h, "/opt/agm hook agy SessionStart") != 1 ||
		strings.Count(h, "/opt/agm hook agy PreInvocation") != 1 ||
		strings.Count(h, "/opt/agm hook agy Stop") != 1 ||
		strings.Contains(h, `"enabled"`) {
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
	for cmd, want := range map[string]bool{"/other/agm list": true, "agm list": false, "/other/agm send bob {a,b}": false} {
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

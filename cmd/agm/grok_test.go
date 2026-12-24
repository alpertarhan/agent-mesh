package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestGrokHook(t *testing.T) {
	for _, c := range []struct {
		event, env, id, state, child string
		end                          bool
	}{
		{event: "UserPromptSubmit", id: "kid", child: "explore"},
		{event: "SessionEnd", id: "kid", child: "explore", end: true},
		{event: "SessionStart", env: "session_start", id: "a", state: "idle"},
		{env: "session_start", id: "b", state: "idle"},
		{event: "UserPromptSubmit", id: "a", state: "busy"},
		{event: "user_prompt_submit", id: "a", state: "busy"},
		{event: "Stop", id: "a", state: "idle"},
		{event: "SessionEnd", id: "a", end: true},
		{event: "session_end", id: "b", end: true},
		{env: "session_end", id: "c", end: true},
	} {
		t.Run(c.event+"/"+c.env+"/"+c.child, func(t *testing.T) {
			t.Setenv("GROK_SESSION_ID", c.id)
			t.Setenv("GROK_HOOK_EVENT", c.env)
			var ops []string
			var out strings.Builder
			h := hookClient{out: &out, call: func(op string, arg, _ any) error {
				ops = append(ops, op)
				if op == "hello" {
					p := arg.(helloParams)
					if p.Protocol != 3 || p.Session != c.id || p.Intro || p.State != c.state ||
						(c.end && p.Harness != "") || !c.end && p.Harness != "grok" {
						t.Fatalf("hello: %+v", p)
					}
				}
				return nil
			}}
			in := ""
			if c.event != "" {
				in = `{"hookEventName":"` + c.event + `","sessionId":"` + c.id + `","subagentType":"` + c.child + `","cwd":"/same"}
`
				t.Setenv("GROK_SESSION_ID", "wrong-env")
			}
			grokHook(h, strings.NewReader(in))
			want := []string{"hello"}
			if c.child != "" {
				want = nil // a subagent neither registers nor takes the pid
			} else if c.end {
				want = append(want, "bye")
			}
			if out.Len() != 0 || !slices.Equal(ops, want) {
				t.Fatalf("%v, want %v; Grok must never read or ack mail from a hook", ops, want)
			}
		})
	}
}

func TestGrokInstall(t *testing.T) {
	skipHarness(t)
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "empty", true: "shared"}[existing], func(t *testing.T) {
			home := t.TempDir()
			dir := filepath.Join(home, ".grok", "hooks")
			cfg, other := filepath.Join(dir, "agent-mesh.json"), filepath.Join(dir, "other.json")
			note := filepath.Join(home, ".grok", "AGENTS.md")
			const mine = "# User rules\n\nBe brief.\n"
			const hooks = `{"hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"/foreign/my-agm hook grok"}]}]}}`
			requireOK(t, os.MkdirAll(dir, 0o700))
			requireOK(t, os.WriteFile(other, []byte(hooks), 0o600))
			if existing {
				requireOK(t, os.WriteFile(cfg, []byte(hooks), 0o600))
				requireOK(t, os.WriteFile(note, []byte(mine), 0o600))
			}
			requireOK(t, new(installer).grokInstall(home, "/old/agm", true))
			before := readFixture(t, cfg) + readFixture(t, note)
			requireOK(t, new(installer).grokInstall(home, "/old/agm", true))
			if readFixture(t, cfg)+readFixture(t, note) != before {
				t.Fatal("install is not idempotent")
			}
			requireOK(t, new(installer).grokInstall(home, "/new/agm", true))
			got, text := readFixture(t, cfg), readFixture(t, note)
			if strings.Count(got, "/new/agm hook grok") != 4 || strings.Contains(got, "/old/agm") ||
				strings.Contains(got, "--wait") || strings.Contains(got, "permissions") ||
				strings.Contains(got, "/foreign/my-agm hook grok") != existing {
				t.Fatalf("unexpected hooks: %s", got)
			}
			if !strings.Contains(text, "/new/agm inbox") || !strings.Contains(text, "start /new/agm inbox --wait as a background command now") || strings.Contains(text, "/old/agm") ||
				strings.Count(text, "MESH_INTEGRATION_ID=grok") != 1 || strings.HasPrefix(text, mine) != existing {
				t.Fatalf("unexpected instructions: %q", text)
			}
			requireOK(t, new(installer).grokInstall(home, "/new/agm", false))
			if readFixture(t, other) != hooks {
				t.Fatal("edited another hook file")
			}
			if existing {
				if got := readFixture(t, cfg); !strings.Contains(got, "/foreign/my-agm hook grok") || strings.Contains(got, "/new/agm") {
					t.Fatalf("after uninstall: %s", got)
				}
				if readFixture(t, note) != mine {
					t.Fatal("uninstall touched user instructions")
				}
			} else {
				for _, p := range []string{cfg, note} {
					if _, err := os.Lstat(p); !os.IsNotExist(err) {
						t.Errorf("left %s behind: %v", p, err)
					}
				}
			}
		})
	}
	home := t.TempDir()
	note := filepath.Join(home, ".grok", "AGENTS.md")
	const mark = "<!-- MESH_INTEGRATION_ID=grok; x -->\n"
	prose := "Keep this inline mention: <!-- MESH_INTEGRATION_ID=grok; prose -->\n"
	writeFixture(t, note, prose+mark+"old\n<!-- end agent-mesh -->\n", 0o600)
	requireOK(t, new(installer).grokInstall(home, "/opt/agm", true))
	if got := readFixture(t, note); !strings.HasPrefix(got, prose) || strings.Count(got, "MESH_INTEGRATION_ID=grok") != 2 {
		t.Fatalf("inline marker hid the managed block: %q", got)
	}
	requireOK(t, new(installer).grokInstall(home, "/opt/agm", false))
	if got := readFixture(t, note); got != prose {
		t.Fatalf("uninstall with inline marker left %q, want %q", got, prose)
	}
	writeFixture(t, note, prose+mark+"Keep this rule.\n"+mark+"managed\n<!-- end agent-mesh -->\n", 0o600)
	requireOK(t, new(installer).grokInstall(home, "/opt/agm", false))
	if got := readFixture(t, note); got != prose+"Keep this rule.\n" {
		t.Fatalf("orphan block removed user text: %q", got)
	}
	dup := prose + mark + "one\n<!-- end agent-mesh -->\nKeep between.\n" + mark + "two\n<!-- end agent-mesh -->\n"
	writeFixture(t, note, dup, 0o600)
	requireOK(t, new(installer).grokInstall(home, "/opt/agm", true))
	if got := readFixture(t, note); !strings.Contains(got, "Keep between.\n") || strings.Count(got, "MESH_INTEGRATION_ID=grok") != 2 {
		t.Fatalf("reinstall did not collapse duplicate blocks: %q", got)
	}
	requireOK(t, new(installer).grokInstall(home, "/opt/agm", false))
	if got := readFixture(t, note); got != prose+"Keep between.\n" {
		t.Fatalf("uninstall left duplicate blocks or lost prose: %q", got)
	}

	crlf := strings.ReplaceAll("Before\n"+mark+"managed\n<!-- end agent-mesh -->\nAfter\n", "\n", "\r\n")
	writeFixture(t, note, crlf, 0o600)
	requireOK(t, new(installer).grokInstall(home, "/opt/agm", true))
	requireOK(t, new(installer).grokInstall(home, "/opt/agm", false))
	if got := readFixture(t, note); got != "Before\r\nAfter\r\n" {
		t.Fatalf("CRLF note changed user prose: %q", got)
	}

	ambiguous := mark + "managed\n<!-- end agent-mesh --><!-- MESH_INTEGRATION_ID=grok; prose --> Keep this user rule.\n"
	writeFixture(t, note, ambiguous, 0o600)
	configPath := filepath.Join(home, ".grok", "hooks", "agent-mesh.json")
	writeFixture(t, configPath, "{\"keep\":true}\n", 0o600)
	beforeConfig := readFixture(t, configPath)
	for _, add := range []bool{true, false} {
		if err := new(installer).grokInstall(home, "/opt/agm", add); err == nil {
			t.Fatalf("ambiguous note accepted on add=%v", add)
		}
		if got := readFixture(t, note); got != ambiguous {
			t.Fatalf("ambiguous note changed on add=%v: %q", add, got)
		}
		afterConfig := readFixture(t, configPath)
		if afterConfig != beforeConfig {
			t.Fatalf("ambiguous note changed hooks on add=%v", add)
		}
	}

	for before, after := range map[string]string{
		"a\n" + mark + "Run it.\n<!-- end agent-mesh -->\nb\n": "a\nb\n", // user text after the block
		"a\n" + mark + "b\n": "a\nb\n", // no end marker: only the marker line
		"a\n" + mark + "b\nkeep <!-- end agent-mesh --> inline\n": "a\nb\nkeep <!-- end agent-mesh --> inline\n",
		"see " + mark + "b\n": "see " + mark + "b\n", // not at a line start
	} {
		writeFixture(t, note, before, 0o600)
		requireOK(t, new(installer).grokInstall(home, "/opt/agm", false))
		if got := readFixture(t, note); got != after {
			t.Fatalf("uninstall of %q left %q, want %q", before, got, after)
		}
	}
}

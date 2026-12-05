package main

import (
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

func harnessOf(b *broker.Broker, id string) string {
	for _, s := range b.List() {
		if s.ID == id {
			return s.Harness
		}
	}
	return "not registered"
}

// A session first registered by a command, not by a hook or `hello -harness`, is
// known as the harness whose variable named it: list -harness, name@harness targets
// and waking all read the harness.
func TestHelloTakesHarnessFromTheEnvVariable(t *testing.T) {
	for _, v := range []struct{ env, harness string }{
		{"CODEX_SESSION_ID", "codex"},
		{"CODEX_THREAD_ID", "codex"},
		{"ANTIGRAVITY_CONVERSATION_ID", "agy"},
		{"GROK_SESSION_ID", "grok"},
		{"MUSE_SESSION_ID", "muse"},
		{"PI_SESSION_ID", "pi"},
	} {
		b, _ := testBroker(t)
		clearIdentityEnv(t)
		t.Setenv(v.env, "s-1")
		if _, stderr, code := agm(t, "", "hello", "-name", "acme-cli"); code != 0 {
			t.Fatalf("%s: hello: %d %q", v.env, code, stderr)
		}
		if got := harnessOf(b, "s-1"); got != v.harness {
			t.Fatalf("%s: harness %q, want %q", v.env, got, v.harness)
		}
	}
}

// A Codex subagent's shell has its own thread in CODEX_THREAD_ID, which no hook
// registers; CODEX_SESSION_ID is the identity the root thread and all its
// descendants share.
func TestHelloReadsCodexSessionIDBeforeThreadID(t *testing.T) {
	b, _ := testBroker(t)
	clearIdentityEnv(t)
	t.Setenv("CODEX_SESSION_ID", "root-1")
	t.Setenv("CODEX_THREAD_ID", "sub-1")
	if _, stderr, code := agm(t, "", "hello"); code != 0 {
		t.Fatalf("hello: %d %q", code, stderr)
	}
	if list := b.List(); len(list) != 1 || list[0].ID != "root-1" || list[0].Harness != "codex" {
		t.Fatalf("registered %+v, want root-1 as codex", list)
	}
}

// A hook says which harness it serves; an identity variable in its environment
// never replaces that.
func TestHookHarnessWinsOverTheEnvVariable(t *testing.T) {
	b, _ := testBroker(t)
	clearIdentityEnv(t)
	t.Setenv("MUSE_SESSION_ID", "m-1")
	c, err := helloAs("m-1", broker.SessionInfo{Harness: "claude"}, false, false, "")
	if err != nil {
		t.Fatal(err)
	}
	c.nc.Close()
	if got := harnessOf(b, "m-1"); got != "claude" {
		t.Fatalf("hook session has harness %q, want claude", got)
	}
}

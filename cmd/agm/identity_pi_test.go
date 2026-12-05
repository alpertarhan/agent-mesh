package main

import (
	"os"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// identityEnv: every variable that can name a session, $AGM_SESSION first.
var identityEnv = []string{"AGM_SESSION", "CODEX_SESSION_ID", "CODEX_THREAD_ID", "ANTIGRAVITY_CONVERSATION_ID", "GROK_SESSION_ID", "MUSE_SESSION_ID", "PI_SESSION_ID"}

func clearIdentityEnv(t *testing.T) {
	t.Helper()
	for _, env := range identityEnv {
		t.Setenv(env, "")
	}
}

// pi gives every tool process PI_SESSION_ID and each subagent its own value while
// they share one process, so it is read before process ancestry.
func TestIdentifyReadsPiSessionIDBeforeAncestry(t *testing.T) {
	clearIdentityEnv(t)
	b, _ := testBroker(t)
	b.Hello(broker.SessionInfo{ID: "parent-1", Name: "parent", Harness: "pi", PID: os.Getppid()}, nil, false, false)
	c, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.nc.Close()
	if id, source, harness, err := c.identify("", nil); err != nil || id != "parent-1" || harness != "" || !strings.Contains(source, "process ancestry") {
		t.Fatalf("parent: %q %q %q %v", id, source, harness, err)
	}
	t.Setenv("PI_SESSION_ID", "subagent-1")
	if id, source, harness, err := c.identify("", nil); err != nil || id != "subagent-1" || harness != "pi" || source != "env PI_SESSION_ID" {
		t.Fatalf("subagent: %q %q %q %v", id, source, harness, err)
	}
}

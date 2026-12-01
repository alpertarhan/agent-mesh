package main

import (
	"os"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// pi gives every tool process PI_SESSION_ID and each subagent its own value while
// they share one process, so it is read before process ancestry.
func TestIdentifyReadsPiSessionIDBeforeAncestry(t *testing.T) {
	for _, env := range []string{"AGM_SESSION", "CODEX_THREAD_ID", "ANTIGRAVITY_CONVERSATION_ID", "GROK_SESSION_ID", "MUSE_SESSION_ID", "PI_SESSION_ID"} {
		t.Setenv(env, "")
	}
	b, _ := testBroker(t)
	b.Hello(broker.SessionInfo{ID: "parent-1", Name: "parent", Harness: "pi", PID: os.Getppid()}, nil, false, false)
	c, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.nc.Close()
	if id, source, err := c.identify(""); err != nil || id != "parent-1" || !strings.Contains(source, "process ancestry") {
		t.Fatalf("parent: %q %q %v", id, source, err)
	}
	t.Setenv("PI_SESSION_ID", "subagent-1")
	if id, source, err := c.identify(""); err != nil || id != "subagent-1" || source != "env PI_SESSION_ID" {
		t.Fatalf("subagent: %q %q %v", id, source, err)
	}
}

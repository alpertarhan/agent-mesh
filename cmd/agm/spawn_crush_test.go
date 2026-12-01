package main

import (
	"fmt"
	"strings"
	"testing"
)

// The task is typed into whatever runs in the pane, so it may only follow once the
// pane's agent is crush; a slow start would otherwise hand it to the pane's shell.
func TestSpawnTypesTheTaskOnlyIntoCrush(t *testing.T) {
	oldOut, oldRun := herdrOutput, herdrRun
	t.Cleanup(func() { herdrOutput, herdrRun = oldOut, oldRun })
	var agent string
	var typed []string
	herdrOutput = func(...string) ([]byte, error) {
		return []byte(fmt.Sprintf("{\"result\":{\"pane\":{\"agent\":%q}}}", agent)), nil
	}
	herdrRun = func(args ...string) error { typed = append(typed, strings.Join(args, " ")); return nil }

	agent = "fish"
	err := typePrompt("crush", "p1", "[agent-mesh] do it; rm -rf x")
	if err == nil || !strings.Contains(err.Error(), "not typed") {
		t.Fatalf("typed into a fish pane: %v", err)
	}
	if len(typed) != 0 {
		t.Fatalf("herdr ran: %v", typed)
	}

	agent = "crush"
	if err := typePrompt("crush", "p1", "[agent-mesh] do it"); err != nil {
		t.Fatal(err)
	}
	if len(typed) != 2 || !strings.HasSuffix(typed[0], " [agent-mesh] do it") || typed[1] != "pane send-keys p1 Enter" {
		t.Fatalf("typed: %v", typed)
	}
}

package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// whoami is identity and declarations only. inspect keeps the details and leaves out
// what the harness did not report, instead of printing "unknown" for it.
func TestWhoamiIsIdentityAndInspectHidesUnknowns(t *testing.T) {
	tps := 42.5
	session := broker.SessionInfo{ID: "w-1", Name: "w", Harness: "pi", ReportsTo: "l", Activity: "idle", Queued: 2, Cwd: "/w",
		Task:     &broker.TaskInfo{Summary: "fix the build"},
		Presence: &broker.Presence{Provider: "anthropic", Metrics: &broker.RequestMetrics{TPS: &tps, TTFTSource: "observed", DurationMS: 1200, OutputTokens: 80}},
	}
	list := []broker.SessionInfo{{ID: "l", Name: "Lead"}, session}

	var buf bytes.Buffer
	printWhoami(&buf, whoami{ID: "w-1", Source: "flag", Registered: true, Session: &list[1]}, list)
	who := buf.String()
	for _, want := range []string{"session  w-1\n", "source   flag\n", "name     w\n", "harness  pi\n", "task     fix the build\n", "reports to Lead (l)\n"} {
		if !strings.Contains(who, want) {
			t.Errorf("whoami lacks %q:\n%s", want, who)
		}
	}
	for _, not := range []string{"activity", "queued", "cwd", "observed", "TPS", "unknown"} {
		if strings.Contains(who, not) {
			t.Errorf("whoami prints %q:\n%s", not, who)
		}
	}

	buf.Reset()
	printSession(&buf, session)
	in := buf.String()
	for _, want := range []string{"name     w\n", "harness  pi\n", "state    offline\n", "queued   2\n", "cwd      /w\n", "activity idle\n",
		"model    provider anthropic (model unknown)\n", "last TPS ~42.5 tokens/s\n", "metric age ", "timing   observed TTFT; 1200ms request; 80 output tokens\n"} {
		if !strings.Contains(in, want) {
			t.Errorf("inspect lacks %q:\n%s", want, in)
		}
	}
	for _, not := range []string{"last TTFT", "context", "tokens   ", "response ", "presence unknown", "model    unknown"} {
		if strings.Contains(in, not) {
			t.Errorf("inspect prints %q for a session that did not report it:\n%s", not, in)
		}
	}

	buf.Reset()
	printSession(&buf, broker.SessionInfo{ID: "x", Name: "x"})
	bare := buf.String()
	if strings.TrimSpace(bare) != "session  x\nname     x\nstate    offline\nqueued   0\npresence unknown (adapter has not reported)" {
		t.Fatalf("a session that reported nothing:\n%s", bare)
	}
}

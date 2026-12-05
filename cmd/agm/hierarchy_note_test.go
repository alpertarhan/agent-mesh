package main

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

func TestWhoamiReportsLine(t *testing.T) {
	list := []broker.SessionInfo{
		{ID: "l", Name: "Lead"},
		{ID: "b", Name: "bravo", ReportsTo: "l"},
		{ID: "a", Name: "Alpha", ReportsTo: "l"},
		{ID: "x", Name: "other"},
	}
	var buf bytes.Buffer
	printWhoami(&buf, whoami{ID: "l", Source: "flag", Registered: true, Session: &list[0]}, list)
	if !strings.Contains(buf.String(), "\nreports  Alpha, bravo\n") {
		t.Fatalf("lead whoami: %q", buf.String())
	}
	buf.Reset()
	printWhoami(&buf, whoami{ID: "x", Source: "flag", Registered: true, Session: &list[3]}, list)
	if strings.Contains(buf.String(), "reports") {
		t.Fatalf("whoami without reports: %q", buf.String())
	}
}

func TestHookHierarchyNote(t *testing.T) {
	testBroker(t)
	run := func(id, event string) string {
		t.Helper()
		data, _ := json.Marshal(map[string]any{"session_id": id, "hook_event_name": event, "cwd": "/w"})
		var buf bytes.Buffer
		if err := hook("claude", nil, bytes.NewReader(data), &buf, io.Discard); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	// Hook-registered sessions get generated names, so the notes are matched by shape.
	// The names are quoted, and inside the JSON output a quote is written \".
	const lead, report = "You report to ", "Agents that report to you: "
	leadRe := regexp.MustCompile(`You report to \\"[^\\"]+\\" \(\w+\)\. Give it progress and blockers\.`)
	reportRe := regexp.MustCompile(`Agents that report to you: \\"[^\\"]+\\" \(\w+\)`)
	run("hn-lead", "SessionStart")
	if out := run("hn-worker", "SessionStart"); strings.Contains(out, lead) || strings.Contains(out, report) {
		t.Fatalf("intro with no hierarchy: %q", out)
	}
	if _, stderr, code := agm(t, "hn-worker", "report-to", "hn-lead"); code != 0 {
		t.Fatalf("report-to: %s", stderr)
	}
	if out := run("hn-worker", "SessionStart"); !leadRe.MatchString(out) {
		t.Fatalf("report intro: %q", out)
	}
	if out := run("hn-lead", "SessionStart"); !reportRe.MatchString(out) {
		t.Fatalf("lead intro: %q", out)
	}
	// Told again on every prompt, but never on events that only record presence or can block.
	if out := run("hn-worker", "UserPromptSubmit"); !leadRe.MatchString(out) || !strings.Contains(out, integrations.LabelNote()) {
		t.Fatalf("prompt context: %q", out)
	}
	for _, event := range []string{"Stop", "PostToolUse"} {
		if out := run("hn-worker", event); out != "" {
			t.Fatalf("%s carries the note: %q", event, out)
		}
	}
}

package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

func TestReportToWhoamiAndTreeCLI(t *testing.T) {
	b, _ := testBroker(t)
	run := func(as string, args ...string) string {
		t.Helper()
		return mustRun(t, as, args...)
	}
	for _, s := range []struct{ id, name, harness string }{
		{"lead-1", "Lead", "claude"}, {"w-1", "worker", "pi"}, {"w-2", "Archie", "omp"}, {"w-3", "child", "pi"}, {"solo", "solo", "pi"},
	} {
		if err := b.Hello(broker.SessionInfo{ID: s.id, Name: s.name, Harness: s.harness}, nil, false, false); err != nil {
			t.Fatal(err)
		}
	}
	// A name resolves like a send recipient; the operator form needs only -as.
	if out := run("w-1", "report-to", "lead"); out != "worker reports to Lead\n" {
		t.Fatalf("report-to: %q", out)
	}
	run("w-2", "report-to", "-json", "lead-1")
	run("w-3", "report-to", "w-1")
	if out := run("", "inspect", "-json", "w-1"); !strings.Contains(out, `"reports_to":"lead-1"`) {
		t.Fatalf("inspect: %s", out)
	}
	who := run("w-1", "whoami")
	if !strings.Contains(who, "reports to Lead (lead-1)\n") {
		t.Fatalf("whoami: %s", who)
	}
	if who := run("solo", "whoami"); strings.Contains(who, "reports to") {
		t.Fatalf("whoami without a lead: %s", who)
	}
	want := "Lead  unknown  claude\n" +
		"├─ Archie  unknown  omp\n" +
		"└─ worker  unknown  pi\n" +
		"   └─ child  unknown  pi\n" +
		"solo  unknown  pi\n"
	// Nothing is connected, so every session is offline.
	want = strings.ReplaceAll(want, "unknown", "offline")
	if tree := run("", "list", "-tree"); tree != want {
		t.Fatalf("tree:\n%s\nwant:\n%s", tree, want)
	}
	if out := run("", "list", "-tree", "-json"); !strings.HasPrefix(out, "[") {
		t.Fatalf("-json must keep the list: %s", out)
	}
	if _, stderr, code := agm(t, "", "list", "-tree", "-metrics"); code != 2 {
		t.Fatalf("-tree -metrics: %s (%d)", stderr, code)
	}

	// Errors and clearing.
	if _, stderr, code := agm(t, "w-1", "report-to", "w-3", "-json"); code == 0 || stderr == "" {
		t.Fatalf("a trailing flag must be refused: %s", stderr)
	}
	_, stderr, code := agm(t, "lead-1", "report-to", "-json", "w-3") // lead-1 -> w-3 -> w-1 -> lead-1
	if code == 0 || jsonError(t, stderr) != broker.CodeReportCycle {
		t.Fatalf("cycle: %s (%d)", stderr, code)
	}
	_, stderr, code = agm(t, "w-1", "report-to", "-json", "nobody")
	if code == 0 || jsonError(t, stderr) != broker.CodeUnknownTarget {
		t.Fatalf("unknown: %s (%d)", stderr, code)
	}
	for _, args := range [][]string{{"report-to"}, {"report-to", "-clear", "lead"}} {
		_, stderr, code := agm(t, "w-1", args...)
		if code != 2 {
			t.Fatalf("%v: %s (%d)", args, stderr, code)
		}
	}
	if out := run("w-1", "report-to", "-clear"); out != "worker reports to no one\n" {
		t.Fatalf("clear: %q", out)
	}
	var j struct {
		ReportsTo string `json:"reports_to"`
		Cleared   bool
	}
	if err := json.Unmarshal([]byte(run("w-2", "report-to", "-clear", "-json")), &j); err != nil || j.ReportsTo != "" || !j.Cleared {
		t.Fatalf("clear -json: %+v %v", j, err)
	}

	// -of sets another session's lead by name, with no -as.
	if out := run("", "report-to", "-of", "solo", "w-2"); out != "solo reports to Archie\n" {
		t.Fatalf("-of: %q", out)
	}
	if _, stderr, code := agm(t, "", "report-to", "-of", "nobody", "-json", "w-2"); code == 0 || jsonError(t, stderr) != broker.CodeUnknownTarget {
		t.Fatalf("-of unknown: %s (%d)", stderr, code)
	}
	if out := run("", "report-to", "-of", "solo", "-clear"); out != "solo reports to no one\n" {
		t.Fatalf("-of clear: %q", out)
	}
}

// The reporting tree falls back to the spawning parent and survives a parent cycle.
func TestListTreeParentFallbackAndCycle(t *testing.T) {
	mk := func(id, name, parent, reports string, live bool) broker.SessionInfo {
		return broker.SessionInfo{ID: id, Name: name, Harness: "pi", Parent: parent, ReportsTo: reports, Live: live, Activity: "busy"}
	}
	connected := mk("d", "d", "a", "", false)
	connected.Connected, connected.Activity = true, ""
	var sb strings.Builder
	printTree(&sb, &sb, []broker.SessionInfo{
		mk("a", "a", "", "", true),
		mk("b", "b", "a", "", true),
		mk("c", "c", "a", "gone", false), // unknown reports_to: falls back to the parent
		mk("x", "x", "y", "", true),      // x and y spawned each other
		mk("y", "y", "x", "", true),
		connected, // connected without a process: what it is doing, as in `agm list`
	})
	want := "a  busy  pi\n├─ b  busy  pi\n├─ c  offline  pi\n└─ d  unknown  pi\nx  busy  pi\n└─ y  busy  pi\n"
	if sb.String() != want {
		t.Fatalf("tree:\n%s\nwant:\n%s", sb.String(), want)
	}
	sb.Reset()
	printTree(&sb, &sb, nil)
	if !strings.Contains(sb.String(), "no sessions yet") {
		t.Fatalf("empty tree: %q", sb.String())
	}
}

func TestReportToCapabilityGate(t *testing.T) {
	c := &client{proto: broker.Protocol}
	if err := c.needReportTo(); err == nil || !strings.Contains(err.Error(), "lacks agm report-to") {
		t.Fatalf("missing capability: %v", err)
	}
	c.reportTo = broker.ReportToSupport
	if err := c.needReportTo(); err != nil {
		t.Fatal(err)
	}
}

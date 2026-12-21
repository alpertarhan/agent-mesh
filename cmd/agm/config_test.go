package main

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestCheckBin(t *testing.T) {
	skipHarness(t)
	for bin, ok := range map[string]bool{
		"/opt/agm-1.0/agm": true, "agm": false, "/opt/my agm": false, "/opt/a\tb/agm": false, "/opt/a#b/agm": false, "/opt/$HOME/agm": false, "/opt/a\x01b/agm": false,
	} {
		if (checkBin(bin) == nil) != ok {
			t.Errorf("checkBin(%q) accepted = %v, want %v", bin, !ok, ok)
		}
	}
}

func TestEditEventsKeepsOtherHosts(t *testing.T) {
	skipHarness(t)
	doc := jsonConfig{}
	foreign := "/opt/agm hook codex"
	setField(doc, "hooks", map[string]any{"Stop": []any{
		map[string]any{"hooks": []any{map[string]any{"type": "command", "command": foreign}}},
		map[string]any{"hooks": []any{map[string]any{"type": "http", "command": "/opt/agm hook claude"}}},
	}}, false)
	type group struct {
		Hooks []struct {
			Command     string
			Timeout     int
			AsyncRewake bool
		}
	}
	hooks := func() map[string][]group {
		var h map[string][]group
		requireOK(t, json.Unmarshal(doc["hooks"], &h))
		return h
	}
	for _, add := range []bool{true, false} {
		_, err := editEvents(doc, "hooks", "claude", "/opt/agm", add, true, claudeEvents)
		requireOK(t, err)
		h := hooks()
		if add && (len(h["SessionEnd"]) != 1 || h["SessionEnd"][0].Hooks[0].Timeout != 3 ||
			len(h["Interrupt"]) != 1 || h["Interrupt"][0].Hooks[0].Timeout != 30 ||
			len(h["Stop"]) != 3 || h["Stop"][2].Hooks[0].Timeout != 30 ||
			h["Stop"][2].Hooks[1].Timeout != 3600 || !h["Stop"][2].Hooks[1].AsyncRewake) {
			t.Fatalf("install timeouts: %+v", h)
		}
		if !slices.ContainsFunc(h["Stop"], func(g group) bool { return g.Hooks[0].Command == foreign }) {
			t.Fatalf("add=%v removed another host's hook: %+v", add, h)
		}
		if !add && (len(h) != 1 || len(h["Stop"]) != 2) {
			t.Fatalf("uninstall left claude hooks: %+v", h)
		}
	}
}

func TestOurBinaryWindowsNames(t *testing.T) {
	for _, tc := range []struct {
		path string
		want bool
	}{
		{"agm", true},
		{"agm.exe", true},
		{"/usr/local/bin/agm.exe", true},
		{"agm-windows-x64.exe", true},
		{"/opt/agm-windows-x64.exe", true},
		{"/opt/agm-linux-x64", true},
		{"/opt/custom-agm", true},
		{"/opt/other.exe", false},
	} {
		if got := ourBinary(tc.path, "/opt/custom-agm"); got != tc.want {
			t.Errorf("ourBinary(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestEditEventsIfCond(t *testing.T) {
	skipHarness(t)
	doc := jsonConfig{}
	specs := eventSpecs{
		"PreToolUse": {matcher: "Bash", ifCond: "Bash(/opt/agm *)"},
		"Stop":       {state: "idle"},
	}
	changed, err := editEvents(doc, "hooks", "claude", "/opt/agm", true, false, specs)
	requireOK(t, err)
	if !changed {
		t.Fatal("expected install change")
	}
	var hooks map[string][]struct {
		Matcher string
		Hooks   []struct {
			Type    string
			Command string
			If      string
			Timeout int
		}
	}
	requireOK(t, json.Unmarshal(doc["hooks"], &hooks))
	pre := hooks["PreToolUse"]
	if len(pre) != 1 || pre[0].Matcher != "Bash" || len(pre[0].Hooks) != 1 ||
		pre[0].Hooks[0].If != "Bash(/opt/agm *)" || pre[0].Hooks[0].Command != "/opt/agm hook claude" {
		t.Fatalf("PreToolUse = %+v", pre)
	}
	stop := hooks["Stop"]
	if len(stop) != 1 || len(stop[0].Hooks) != 1 || stop[0].Hooks[0].If != "" {
		t.Fatalf("Stop unexpectedly set if: %+v", stop)
	}
	// Uninstall cleanly removes handlers that carry an "if" condition.
	changed, err = editEvents(doc, "hooks", "claude", "/opt/agm", false, false, specs)
	requireOK(t, err)
	if !changed || len(doc["hooks"]) != 0 {
		t.Fatalf("uninstall left hooks behind: changed=%v doc=%s", changed, doc["hooks"])
	}
}

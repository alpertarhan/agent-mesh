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

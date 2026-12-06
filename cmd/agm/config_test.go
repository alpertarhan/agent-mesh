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
	hooks := func() map[string][]struct {
		Hooks []struct {
			Command string
			Timeout int
		}
	} {
		var h map[string][]struct {
			Hooks []struct {
				Command string
				Timeout int
			}
		}
		requireOK(t, json.Unmarshal(doc["hooks"], &h))
		return h
	}
	for _, add := range []bool{true, false} {
		_, err := editEvents(doc, "hooks", "claude", "/opt/agm", add, true, claudeEvents)
		requireOK(t, err)
		h := hooks()
		if add && (len(h["SessionEnd"]) != 1 || h["SessionEnd"][0].Hooks[0].Timeout != 3 || len(h["Stop"]) != 3 || h["Stop"][2].Hooks[0].Timeout != 30) {
			t.Fatalf("install timeouts: %+v", h)
		}
		if !slices.ContainsFunc(h["Stop"], func(g struct {
			Hooks []struct {
				Command string
				Timeout int
			}
		}) bool {
			return g.Hooks[0].Command == foreign
		}) {
			t.Fatalf("add=%v removed another host's hook: %+v", add, h)
		}
		if !add && (len(h) != 1 || len(h["Stop"]) != 2) {
			t.Fatalf("uninstall left claude hooks: %+v", h)
		}
	}
}

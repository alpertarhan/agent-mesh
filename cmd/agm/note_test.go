package main

import (
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

func TestMailNote(t *testing.T) {
	for _, c := range []struct {
		s    broker.SessionInfo
		want string
	}{
		{broker.SessionInfo{ID: "a", Name: "w", Harness: "grok"}, "note: w (grok) takes in mail only when it runs `agm inbox`; nothing wakes it when idle"},
		{broker.SessionInfo{ID: "a", Harness: "Muse"}, "note: a (muse) takes in mail at its next user prompt; nothing wakes it when idle"},
		{broker.SessionInfo{ID: "a", Harness: "crush"}, "note: a (crush) takes in mail at its next tool call; nothing wakes it when idle"},
		{broker.SessionInfo{ID: "a", Harness: "crush", Pane: "3"}, ""},
		{broker.SessionInfo{ID: "a", Harness: "pi"}, ""},
		{broker.SessionInfo{ID: "a", Harness: "claude"}, ""},
		{broker.SessionInfo{ID: "host/a", Harness: "grok"}, ""},
		{broker.SessionInfo{ID: "a"}, ""},
	} {
		if got := mailNote(c.s); got != c.want {
			t.Errorf("mailNote(%+v) = %q, want %q", c.s, got, c.want)
		}
	}
}

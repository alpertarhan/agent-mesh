package main

import (
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

func TestUntilMet(t *testing.T) {
	busy := broker.SessionInfo{ID: "a", Live: true, Activity: "busy"}
	mailOnly := broker.SessionInfo{ID: "a", Activity: "busy"}
	for _, c := range []struct {
		state string
		s     broker.SessionInfo
		want  bool
	}{
		{"busy", busy, true},
		{"idle", busy, false},
		{"idle", broker.SessionInfo{ID: "a", Connected: true}, false},
		{"unknown", broker.SessionInfo{ID: "a", Connected: true}, true},
		{"offline", mailOnly, true},
		{"busy", mailOnly, false},
		{"offline", busy, false},
		{"done", broker.SessionInfo{ID: "a", Task: &broker.TaskInfo{State: "working"}}, false},
		{"done", busy, false},
	} {
		if got := untilMet(c.state, c.s); got != c.want {
			t.Errorf("untilMet(%q, %+v) = %v, want %v", c.state, c.s, got, c.want)
		}
	}
	if !untilMet("done", broker.SessionInfo{ID: "a", Task: &broker.TaskInfo{State: "done"}}) {
		t.Error("a task its owner marked done meets -until done")
	}
}

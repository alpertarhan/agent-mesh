package studio

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

func TestViewSessionsMail(t *testing.T) {
	got := ViewSessions([]broker.SessionInfo{
		{ID: "a", Harness: "pi"},
		{ID: "b", Harness: "grok", Cwd: "/secret", Pane: "7"},
		{ID: "c", Harness: "crush", Pane: "7"},
		{ID: "d"},
	})
	for i, want := range []string{"push", "inbox", "push", ""} {
		if got[i].Mail != want {
			t.Errorf("session %d: mail %q, want %q", i, got[i].Mail, want)
		}
	}
	// The pane decided the mode; neither it nor the working directory goes over the wire.
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "/secret") || strings.Contains(string(b), "\"pane\"") {
		t.Errorf("the browser view leaks a path or a pane: %s", b)
	}
}

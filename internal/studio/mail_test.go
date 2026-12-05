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
		{ID: "b", Harness: "grok", Cwd: "/secret"},
		{ID: "c", Harness: "crush"},
		{ID: "d"},
	})
	for i, want := range []string{"push", "inbox", "prompt", ""} {
		if got[i].Mail != want {
			t.Errorf("session %d: mail %q, want %q", i, got[i].Mail, want)
		}
	}
	// The working directory does not go over the wire.
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "/secret") {
		t.Errorf("the browser view leaks a path: %s", b)
	}
}

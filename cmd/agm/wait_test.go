package main

import (
	"strings"
	"testing"
	"time"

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

// A session that is not up yet is waited for, not an error: agm spawn returns before the new session
// says hello.
func TestWaitForASessionNotUpYet(t *testing.T) {
	b, _ := testBroker(t)
	type result struct {
		out, errOut string
		code        int
	}
	got := make(chan result, 1)
	go func() {
		out, errOut, code := agm(t, "", "wait", "-until", "offline", "-timeout", "10s", "late")
		got <- result{out, errOut, code}
	}()
	time.Sleep(300 * time.Millisecond)
	if err := b.Hello(broker.SessionInfo{ID: "late", Name: "late"}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-got:
		if r.code != 0 || !strings.Contains(r.out, "late offline") {
			t.Fatalf("wait: %d %q %q", r.code, r.out, r.errOut)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("wait did not return")
	}
}

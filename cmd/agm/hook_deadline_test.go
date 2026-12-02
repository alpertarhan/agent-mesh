package main

import (
	"bytes"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A daemon that accepts the connection and never answers must not hold a hook for
// the 30 s of a command: harnesses kill their hooks after 3 to 30 s. The hook gives
// up after 2 s, exits 0 and leaves the mail queued for the next event.
func TestHookStopsWaitingWhenTheDaemonDoesNotAnswer(t *testing.T) {
	b, dir := testBroker(t)
	if err := hook("claude", nil, strings.NewReader(`{"session_id":"hooked-1","hook_event_name":"SessionStart","cwd":"/w"}`), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := agm(t, "sender-1", "send", "hooked-1", "still here?"); code != 0 {
		t.Fatalf("send: %s", stderr)
	}
	silent, err := net.Listen("unix", filepath.Join(dir, "silent.sock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { silent.Close() })
	go func() {
		var held []net.Conn // accepted and never answered
		for {
			c, err := silent.Accept()
			if err != nil {
				for _, c := range held {
					c.Close()
				}
				return
			}
			held = append(held, c)
		}
	}()
	t.Setenv("AGM_SOCKET", silent.Addr().String())
	for _, event := range []string{"SessionEnd", "UserPromptSubmit"} {
		var out bytes.Buffer
		start := time.Now()
		err := hook("claude", nil, strings.NewReader(`{"session_id":"hooked-1","hook_event_name":"`+event+`"}`), &out, io.Discard)
		if elapsed := time.Since(start); err != nil || out.Len() != 0 || elapsed > 5*time.Second {
			t.Fatalf("%s against a daemon that never answers: %v after %s, output %q", event, err, elapsed, out.String())
		}
	}

	// Nothing was taken or closed: the session still has its mail and gets it from
	// the next event that reaches an answering daemon.
	if msgs, err := b.Inbox("hooked-1"); err != nil || len(msgs) != 1 {
		t.Fatalf("queued %d message(s) (%v), want 1", len(msgs), err)
	}
	t.Setenv("AGM_SOCKET", filepath.Join(dir, "s.sock"))
	var out bytes.Buffer
	if err := hook("claude", nil, strings.NewReader(`{"session_id":"hooked-1","hook_event_name":"UserPromptSubmit"}`), &out, io.Discard); err != nil || !strings.Contains(out.String(), "still here?") {
		t.Fatalf("the next event did not deliver the queued mail: %v\n%s", err, out.String())
	}
}

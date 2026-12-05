package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

func TestHookFitsClaudeAndCodexHostLimits(t *testing.T) {
	for _, harness := range []string{"claude", "codex"} {
		for _, event := range []string{"SessionStart", "UserPromptSubmit", "Stop"} {
			t.Run(harness+"/"+event, func(t *testing.T) {
				b, _ := testBroker(t)
				for _, id := range []string{"sender", "acme-target"} {
					if err := b.Hello(broker.SessionInfo{ID: id}, nil, false, false); err != nil {
						t.Fatal(err)
					}
				}
				for i := range 8 {
					body := fmt.Sprintf("acme-%d ", i) + strings.Repeat("x", 1993)
					if _, err := b.Send("sender", broker.SendReq{To: "acme-target", Text: body}, nil); err != nil {
						t.Fatal(err)
					}
				}
				var out bytes.Buffer
				payload := fmt.Sprintf(`{"session_id":"acme-target","hook_event_name":%q}`, event)
				if err := hook(harness, nil, strings.NewReader(payload), &out, io.Discard); err != nil {
					t.Fatal(err)
				}
				var result struct {
					HookSpecificOutput struct{ AdditionalContext string }
					Reason             string
				}
				if err := json.Unmarshal(out.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				body := result.HookSpecificOutput.AdditionalContext
				if event == "Stop" {
					body = result.Reason
				}
				inbox, err := b.Inbox("acme-target")
				if err != nil {
					t.Fatal(err)
				}
				if len(body) > 9_500 || !strings.Contains(body, "acme-0") ||
					len(inbox) == 0 || !strings.Contains(body, "More mail remains queued") {
					t.Errorf("body = %d bytes, queued = %d; want bounded nonempty batch and deferred-mail hint",
						len(body), len(inbox))
				}
				for _, m := range inbox {
					if strings.Contains(body, m.ID) {
						t.Errorf("deferred message %s was printed", m.ID)
					}
				}
			})
		}
	}
}

func TestClaudeStopWaitFitsHostLimit(t *testing.T) {
	b, _ := testBroker(t)
	for _, id := range []string{"sender", "target"} {
		if err := b.Hello(broker.SessionInfo{ID: id}, nil, false, false); err != nil {
			t.Fatal(err)
		}
	}
	for range 8 {
		if _, err := b.Send("sender", broker.SendReq{To: "target", Text: strings.Repeat("x", 2000)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	payload := strings.NewReader(`{"session_id":"target","hook_event_name":"Stop"}`)
	if err := hook("claude", []string{"--wait"}, payload, io.Discard, &out); err != exitCode(2) {
		t.Fatalf("waiter returned %v, want exit 2", err)
	}
	inbox, err := b.Inbox("target")
	if err != nil {
		t.Fatal(err)
	}
	if out.Len() > 9500 || len(inbox) == 0 || !strings.Contains(out.String(), "More mail remains queued") {
		t.Fatalf("waiter wrote %d bytes and left %d queued, want a bounded batch with a deferred-mail hint",
			out.Len(), len(inbox))
	}
}

func TestMusePromptDeliversWithOversizedRoster(t *testing.T) {
	b, _ := testBroker(t)
	if err := b.Hello(broker.SessionInfo{ID: "acme-target"}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	if err := b.Hello(broker.SessionInfo{ID: "acme-lead", Name: "acme lead"}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	if err := b.SetReportsTo("acme-target", "acme-lead"); err != nil {
		t.Fatal(err)
	}
	cwd := strings.Repeat("/"+strings.Repeat("d", 63), 63)
	for i := range 270 {
		info := broker.SessionInfo{ID: fmt.Sprintf("acme-unrelated-%03d", i), Cwd: cwd}
		if i < 10 {
			info.Name = fmt.Sprintf("acme report %02d", i)
		}
		if err := b.Hello(info, nil, false, false); err != nil {
			t.Fatal(err)
		}
		if i < 10 {
			if err := b.SetReportsTo(info.ID, "acme-target"); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := b.Send("acme-lead", broker.SendReq{To: "acme-target", Text: "mail despite large roster"}, nil); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	in := strings.NewReader(`{"session_id":"acme-target","hook_event_name":"UserPromptSubmit"}`)
	if err := hook("muse", nil, in, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	for _, want := range []string{"mail despite large roster", `You report to "acme lead"`, "acme report 07", "+2 more"} {
		if !strings.Contains(got, want) {
			t.Fatalf("Muse output lost %q when the roster exceeded one frame: %q", want, got)
		}
	}
	if strings.Contains(got, "acme report 08") {
		t.Fatalf("Muse returned more than eight report names: %q", got)
	}
}

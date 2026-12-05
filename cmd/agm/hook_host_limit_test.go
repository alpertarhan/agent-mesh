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
			if harness == "claude" && event == "Stop" {
				continue // Claude's Stop is presence-only: its mail waits for the next prompt or the Stop waiter
			}
			t.Run(harness+"/"+event, func(t *testing.T) {
				b, _ := testBroker(t)
				for _, id := range []string{"sender", "acme-target"} {
					if err := b.Hello(broker.SessionInfo{ID: id}, nil, false, false); err != nil {
						t.Fatal(err)
					}
				}
				var ids []string
				for i := range 6 {
					body := fmt.Sprintf("acme-%d ", i) + strings.Repeat("x\n", 420) + "x"
					msg, err := b.Send("sender", broker.SendReq{To: "acme-target", Text: body}, nil)
					if err != nil {
						t.Fatal(err)
					}
					ids = append(ids, msg.ID)
				}
				deliver := func(event string) (string, []*broker.Message) {
					t.Helper()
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
					more := strings.Contains(body, "More mail remains queued")
					if len(body) == 0 || len(body) > 8_000 || more != (len(inbox) > 0) {
						t.Fatalf("%s: body = %d bytes, queued = %d, deferred-mail hint = %t",
							event, len(body), len(inbox), more)
					}
					return body, inbox
				}
				first, remaining := deliver(event)
				if len(remaining) == 0 || len(remaining) == len(ids) {
					t.Fatalf("first event left %d of %d messages; want a partial batch", len(remaining), len(ids))
				}
				second, inbox := deliver("UserPromptSubmit")
				if len(inbox) != 0 {
					t.Fatalf("second event left %d messages queued", len(inbox))
				}
				cut := len(ids) - len(remaining)
				for i, id := range ids {
					if strings.Contains(first, id) != (i < cut) || strings.Contains(second, id) != (i >= cut) {
						t.Errorf("message %s did not arrive in exactly its expected batch", id)
					}
				}
				for i, msg := range remaining {
					if msg.ID != ids[cut+i] {
						t.Errorf("deferred message %d = %s, want %s", i, msg.ID, ids[cut+i])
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
	if out.Len() > 8_000 || len(inbox) == 0 || !strings.Contains(out.String(), "More mail remains queued") {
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

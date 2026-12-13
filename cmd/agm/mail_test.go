package main

import (
	"io"
	"strings"
	"testing"
)

func TestHookSessionTitle(t *testing.T) {
	for _, tc := range []struct {
		harness, event, agent, env, want string
		specs                            eventSpecs
	}{
		{"claude", "SessionStart", "", "", "API Team", claudeEvents},
		{"claude", "UserPromptSubmit", "", "", "API Team", claudeEvents},
		{"claude", "UserPromptSubmit", "child", "", "", claudeEvents},
		{"claude", "PostToolBatch", "", "", "", claudeEvents},
		{"droid", "UserPromptSubmit", "", "", "API Team", droidEvents},
		{"droid", "UserPromptSubmit", "", "fixed", "fixed", droidEvents},
		{"droid", "SessionStart", "", "", "", droidEvents},
		{"codex", "UserPromptSubmit", "", "", "", codexEvents},
	} {
		t.Setenv("AGM_NAME", tc.env)
		ev := readHook(strings.NewReader(`{"session_id":"s","session_title":"API Team"}`))
		ev.Event, ev.AgentID = tc.event, tc.agent
		var sent helloParams
		h := hookClient{call: func(_ string, params, _ any) error {
			sent = params.(helloParams)
			return nil
		}}
		if _, _, ok := h.register(ev, tc.harness, tc.specs); !ok || sent.Name != tc.want {
			t.Errorf("%s %s: name %q, want %q", tc.harness, tc.event, sent.Name, tc.want)
		}
	}
}

func TestLegacyQuestion(t *testing.T) {
	text := messageText(message{ID: "0123456789abcdef", From: "old", Body: "question", Ask: true}, "agm")
	if !strings.Contains(text, "\n  question\nLegacy ID:") || strings.Contains(text, "agm reply") {
		t.Fatalf("legacy question: %q", text)
	}
}

func TestBatchTextBudget(t *testing.T) {
	m := message{ID: "0123456789abcdef", From: "bob", Body: "hello"}
	l := len(messageText(m, "/opt/agm"))
	for _, more := range []bool{true, false} {
		limit := 2*l + len(mailHint) - 1 // two messages fit, but not with the hint
		text, ids := batchText(inboxResult{Messages: []message{m, m}, More: more}, "", limit, "/opt/agm")
		if len(text) > limit || len(ids) != 1 || !strings.HasSuffix(text, mailHint) {
			t.Fatalf("more=%v: %d bytes for a %d limit, ids %v:\n%s", more, len(text), limit, ids, text)
		}
	}
}

// Each hook takes a message that fills its limit exactly, and leaves one a byte larger queued.
func TestHookBudgets(t *testing.T) {
	t.Setenv("GROK_HOOK_NAME", "")
	t.Setenv("GROK_HOOK_EVENT", "")
	prompt := `{"session_id":"s","hook_event_name":"UserPromptSubmit"}`
	for _, tc := range []struct {
		name, intro string
		limit       int
		run         func(hookClient)
	}{
		{"claude", "", 8000, func(h hookClient) { claudeHook(h, strings.NewReader(prompt), io.Discard, false) }},
		{"claude waiter", "", 8000, func(h hookClient) {
			claudeHook(h, strings.NewReader(`{"session_id":"s","hook_event_name":"Stop"}`), io.Discard, true)
		}},
		{"muse", "", 16_000, func(h hookClient) { museHook(h, strings.NewReader(prompt)) }},
		{"codex waiter", peerMailNote, 16_000, func(h hookClient) { codexWait(h, "s", func(string, string) error { return nil }) }},
	} {
		for _, over := range []int{0, 1} {
			m := message{ID: "0123456789abcdef", From: "peer"}
			m.Body = strings.Repeat("x", tc.limit+over-len(tc.intro)-len(mailHint)-len(messageText(m, "agm")))
			acked := false
			tc.run(hookClient{out: io.Discard, bin: "agm", call: func(op string, _, result any) error {
				switch op {
				case "inbox":
					result.(*inboxResult).Messages = []message{m}
				case "ack":
					acked = true
				}
				return nil
			}})
			if acked != (over == 0) {
				t.Errorf("%s: a message %d byte over the %d limit acked = %v", tc.name, over, tc.limit, acked)
			}
		}
	}
}

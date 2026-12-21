package main

import (
	"io"
	"runtime"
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
		called := false
		h := hookClient{call: func(_ string, params, _ any) error {
			called = true
			sent = params.(helloParams)
			return nil
		}}
		_, _, ok := h.register(ev, tc.harness, tc.specs)
		wantOK := tc.agent == ""
		if ok != wantOK || called != wantOK || sent.Name != tc.want {
			t.Errorf("%s %s (agent=%q): ok=%v called=%v name=%q, want ok=%v name=%q", tc.harness, tc.event, tc.agent, ok, called, sent.Name, wantOK, tc.want)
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
		{"claude", peerMailNote, 8000, func(h hookClient) { claudeHook(h, strings.NewReader(prompt), io.Discard, false) }},
		{"claude waiter", peerMailNote, 8000, func(h hookClient) {
			claudeHook(h, strings.NewReader(`{"session_id":"s","hook_event_name":"Stop"}`), io.Discard, true)
		}},
		{"muse", peerMailNote, 16_000, func(h hookClient) { museHook(h, strings.NewReader(prompt)) }},
		{"droid", peerMailNote, 16_000, func(h hookClient) { droidHook(h, strings.NewReader(prompt)) }},
		{"zcode", peerMailNote, 8000, func(h hookClient) { zcodeHook(h, strings.NewReader(prompt)) }},
		{"crush", peerMailNote, 16_000, func(h hookClient) {
			crushHook(h, strings.NewReader(`{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"bash","tool_input":{"command":"make"}}`))
		}},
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

func TestEventSpecIntroWithoutMail(t *testing.T) {
	specs := eventSpecs{
		"SessionStart":     {state: "idle", intro: true},
		"UserPromptSubmit": {state: "busy", mail: true},
		"Stop":             {state: "idle"},
	}
	var got []helloParams
	told := false
	h := hookClient{bin: "/opt/agm", call: func(method string, params, result any) error {
		if method != "hello" {
			t.Fatalf("unexpected method %q", method)
		}
		p := params.(helloParams)
		got = append(got, p)
		first := p.Intro && !told
		told = told || p.Intro
		*result.(*identity) = identity{Session: p.Session, Name: "zcode-1", Intro: first}
		return nil
	}}
	// SessionStart sets Intro: true without pulling mail, so Turn 1 does not double-intro.
	me, mail, ok := h.register(hookEvent{Session: "z1", Event: "SessionStart"}, "zcode", specs)
	if !ok || mail || !me.Intro || !got[0].Intro || got[0].State != "idle" {
		t.Fatalf("SessionStart: me=%+v mail=%v ok=%v sent=%+v", me, mail, ok, got[0])
	}
	if intro := h.intro(me, "SessionStart", true); !strings.Contains(intro, "You are zcode-1") {
		t.Fatalf("SessionStart intro = %q", intro)
	}
	me, mail, ok = h.register(hookEvent{Session: "z1", Event: "UserPromptSubmit"}, "zcode", specs)
	if !ok || !mail || me.Intro || !got[1].Intro || got[1].State != "busy" {
		t.Fatalf("UserPromptSubmit: me=%+v mail=%v ok=%v sent=%+v", me, mail, ok, got[1])
	}
	if intro := h.intro(me, "UserPromptSubmit", true); intro != "" {
		t.Fatalf("Turn 1 double-intro: %q", intro)
	}
	me, mail, ok = h.register(hookEvent{Session: "z1", Event: "Stop"}, "zcode", specs)
	if !ok || mail || me.Intro || got[2].Intro {
		t.Fatalf("Stop: me=%+v mail=%v ok=%v sent=%+v", me, mail, ok, got[2])
	}
}

func TestMailWithPeerNoteAndIdleOnly(t *testing.T) {
	msg := message{ID: "0123456789abcdef0123456789abcdef", From: "peer", Body: "hi"}
	// Empty intro + empty inbox returns empty text (no bare peerMailNote).
	var gotParams inboxParams
	h := hookClient{bin: "/opt/agm", call: func(_ string, params, result any) error {
		gotParams = params.(inboxParams)
		return nil
	}}
	text, ids := h.mailWith("", 8000, inboxParams{WaitMS: 5000, IdleOnly: true})
	if text != "" || len(ids) != 0 || !gotParams.IdleOnly || gotParams.WaitMS != 5000 || gotParams.Max != 8000-len(peerMailNote)-len(mailHint) {
		t.Fatalf("empty mailWith: text=%q ids=%v params=%+v", text, ids, gotParams)
	}
	// Empty intro + mail prepends peerMailNote once and stays within limit.
	h.call = func(_ string, params, result any) error {
		result.(*inboxResult).Messages = []message{msg}
		return nil
	}
	text, ids = h.mailWith("", 8000, inboxParams{})
	if len(ids) != 1 || !strings.HasPrefix(text, peerMailNote) || strings.Count(text, peerMailNote) != 1 || !strings.Contains(text, "hi") {
		t.Fatalf("fallback note: text=%q ids=%v", text, ids)
	}
	// Non-empty intro (which already contains peerMailNote) is not double-prefixed.
	intro := introText("coder", "/opt/agm", false)
	text, ids = h.mailWith(intro, 8000, inboxParams{})
	if len(ids) != 1 || !strings.HasPrefix(text, intro) || strings.Count(text, peerMailNote) != 1 {
		t.Fatalf("with intro: text=%q ids=%v", text, ids)
	}
	// Oversized single message with empty intro emits mailHint without bare peerMailNote.
	h.call = func(_ string, _, result any) error {
		big := msg
		big.Body = strings.Repeat("x", 1000)
		result.(*inboxResult).Messages = []message{big}
		return nil
	}
	text, ids = h.mailWith("", 500, inboxParams{})
	if len(ids) != 0 || text != mailHint {
		t.Fatalf("oversized mailWith: text=%q ids=%v", text, ids)
	}
	// Empty intro + 0 returned messages + batch.More == true emits mailHint without bare peerMailNote.
	h.call = func(_ string, _, result any) error {
		result.(*inboxResult).More = true
		return nil
	}
	text, ids = h.mailWith("", 8000, inboxParams{})
	if len(ids) != 0 || text != mailHint {
		t.Fatalf("empty batch with More=true: text=%q ids=%v", text, ids)
	}
}

func TestMeshCommandAllowedHardening(t *testing.T) {
	// Fish backslash quote-desync bypass must be rejected.
	if meshCommandAllowed(`/opt/agm -as 'abc\' list ' ; echo PWNED #'`, `abc\`, "/opt/agm") {
		t.Fatal("fish backslash quote-desync bypassed meshCommandAllowed")
	}
	if meshCommandAllowed(`/opt/agm -as 'a\'"'"'b' list`, `a\'b`, "/opt/agm") {
		t.Fatal("backslash+quote self allowed -as prefix")
	}
	for _, badSelf := range []string{`abc\`, "a\nb", "a\rb", "a\x00b", "a\x7fb", "a\x1bb"} {
		pat := meshCommandPattern("/opt/agm", badSelf)
		if strings.Contains(pat, "-as") {
			t.Errorf("meshCommandPattern kept -as prefix for unsafe self %q: %s", badSelf, pat)
		}
		if meshCommandAllowed("/opt/agm -as '"+badSelf+"' list", badSelf, "/opt/agm") {
			t.Errorf("meshCommandAllowed accepted -as for unsafe self %q", badSelf)
		}
	}
	// Invalid or empty bin paths always fail closed.
	for _, badBin := range []string{"", "agm", "/opt/my agm", "/opt/a;gm", "/opt/agm\n"} {
		if meshCommandAllowed("/opt/agm list", "me", badBin) || meshCommandAllowed(badBin+" list", "me", badBin) {
			t.Errorf("meshCommandAllowed accepted invalid bin %q", badBin)
		}
	}
	if runtime.GOOS == "windows" {
		if meshCommandAllowed(`C:\agm.exe list`, "me", `C:\agm.exe`) {
			t.Fatal("meshCommandAllowed did not fail closed on Windows")
		}
		return
	}
	// Plain commands without -as still pass when self has an unsafe char, and normal self still allows -as.
	if !meshCommandAllowed("/opt/agm list", `abc\`, "/opt/agm") {
		t.Fatal("plain command without -as rejected for backslash self")
	}
	if !meshCommandAllowed("/opt/agm -as 'me' list", "me", "/opt/agm") {
		t.Fatal("normal -as command rejected")
	}
}

func TestCompactClearsSpecTTL(t *testing.T) {
	specs := eventSpecs{"SessionStart": {state: "idle", ttl: 300, mail: true}}
	var sent helloParams
	h := hookClient{call: func(_ string, params, _ any) error {
		sent = params.(helloParams)
		return nil
	}}
	_, _, ok := h.register(hookEvent{Session: "s", Event: "SessionStart", Source: "compact"}, "zcode", specs)
	if !ok || sent.State != "" || sent.TTL != 0 {
		t.Fatalf("compact register sent %+v (ok=%v), want empty state and ttl=0", sent, ok)
	}
}

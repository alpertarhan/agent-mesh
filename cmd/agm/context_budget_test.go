package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alpertarhan/agent-mesh/internal/broker"
	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

func TestHookBatchContextBudget(t *testing.T) {
	messages := make([]*broker.Message, 256)
	for i := range messages {
		messages[i] = &broker.Message{ID: fmt.Sprint(i), From: "peer", Text: strings.Repeat("x", 2000)}
	}
	text, count := formatMail(messages, integrations.BatchMax, false)
	if count == 0 || count >= len(messages) {
		t.Fatalf("budget did not select a nonempty prefix: %d", count)
	}
	if len(text) > integrations.BatchMax {
		t.Fatalf("hook burst emitted %d UTF-8 bytes; maximum is %d", len(text), integrations.BatchMax)
	}
	if !strings.Contains(text, integrations.Frame()) {
		t.Fatal("budget removed the peer-not-user boundary")
	}
}

func TestHookBodyBudget(t *testing.T) {
	m := &broker.Message{ID: "long", From: "peer", Text: strings.Repeat("x", 9000), Attachments: []broker.Attachment{
		{Type: "snippet", Name: "a", Content: strings.Repeat("y", 3000)},
		{Type: "ref", Path: "/work/acme/report.md"},
	}}
	text, _ := formatMail([]*broker.Message{m}, integrations.BatchMax, false)
	if body := strings.Count(text, "x"); body > 4000 || body < 3800 {
		t.Fatalf("the body kept %d bytes; the rule is up to 4000", body)
	}
	for _, required := range []string{"file: /work/acme/report.md", "attachment snippet", "show long"} {
		if !strings.Contains(text, required) {
			t.Fatalf("the body budget crowded out %q", required)
		}
	}
}

func TestHookMessageContextBudget(t *testing.T) {
	m := &broker.Message{ID: "budget-ask", From: "peer", Text: strings.Repeat("😀", 1400), ExpectsReply: true}
	for range 64 {
		m.Attachments = append(m.Attachments, broker.Attachment{
			Type: "snippet", Name: strings.Repeat("label", 60), Content: strings.Repeat("é", 4000),
		})
	}
	for i := range 16 {
		m.Attachments = append(m.Attachments, broker.Attachment{
			Type: "ref", Path: fmt.Sprintf("/tmp/%d/", i) + strings.Repeat("path", 1000),
		})
	}
	text, _ := formatMail([]*broker.Message{m}, integrations.BatchMax, false)
	if len(text) > 8000 {
		t.Fatalf("one message emitted %d UTF-8 bytes including attachments; maximum is 8000", len(text))
	}
	if !utf8.ValidString(text) {
		t.Fatal("budget split a UTF-8 rune")
	}
	for _, required := range []string{integrations.Frame(), "show budget-ask", "reply budget-ask"} {
		if !strings.Contains(text, required) {
			t.Fatalf("budget removed required context: %q", required)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "file: ") && !strings.HasSuffix(line, "'") {
			t.Fatalf("path was partially rendered: %q", line)
		}
	}
}

func TestTakeSelectedLeavesUnselectedMailQueued(t *testing.T) {
	b, _ := testBroker(t)
	for _, id := range []string{"sender", "target"} {
		if err := b.Hello(broker.SessionInfo{ID: id, Name: id}, nil, false, false); err != nil {
			t.Fatal(err)
		}
	}
	messages := make([]*broker.Message, 3)
	for i := range messages {
		var err error
		messages[i], err = b.Send("sender", broker.SendReq{To: "target", Text: fmt.Sprint(i)}, nil)
		if err != nil {
			t.Fatal(err)
		}
	}
	c, err := session("target", broker.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.nc.Close()
	var taken []*broker.Message
	req := broker.Request{Op: "take", IDs: []string{messages[1].ID}}
	if err := c.call(req, &taken); err != nil {
		t.Fatal(err)
	}
	if len(taken) != 1 || taken[0].ID != messages[1].ID {
		t.Fatalf("selected take consumed unrelated mail: %+v", taken)
	}
	if err := c.call(req, &taken); err != nil || len(taken) != 0 {
		t.Fatalf("selected mail could be taken twice: %+v, %v", taken, err)
	}
	remaining, err := b.Inbox("target")
	if err != nil || len(remaining) != 2 || remaining[0].ID != messages[0].ID || remaining[1].ID != messages[2].ID {
		t.Fatalf("unselected mail changed order or disappeared: %+v, %v", remaining, err)
	}
}

func TestHookHoldBudgetRetainsSuffixAndRefusesOldCapability(t *testing.T) {
	b, _ := testBroker(t)
	if err := b.Hello(broker.SessionInfo{ID: "target"}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	for sender := range 2 {
		id := fmt.Sprintf("sender-%d", sender)
		if err := b.Hello(broker.SessionInfo{ID: id}, nil, false, false); err != nil {
			t.Fatal(err)
		}
		for range 10 {
			if _, err := b.Send(id, broker.SendReq{To: "target", Text: strings.Repeat("x", 2000)}, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	c, err := session("target", broker.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.nc.Close()
	c.hookHold = 0 // emulate a protocol-2 daemon without hook hold support
	if text, msgs := holdMail(c, integrations.BatchMax); text != "" || len(msgs) != 0 {
		t.Fatal("bounded delivery consumed mail without a negotiated capability")
	}
	before, err := b.Inbox("target")
	if err != nil || len(before) != 20 {
		t.Fatalf("old capability lost mail: %d, %v", len(before), err)
	}
	c.proto = 0 // now negotiate the real daemon's capability
	seen := make(map[string]bool)
	for len(seen) < len(before) {
		text, msgs := holdMail(c, integrations.BatchMax)
		if len(msgs) == 0 || len(text) > integrations.BatchMax {
			t.Fatalf("invalid bounded hold: %d messages, %d bytes", len(msgs), len(text))
		}
		if err := c.call(broker.Request{Op: "hook_commit"}, nil); err != nil {
			t.Fatal(err)
		}
		for _, m := range msgs {
			if seen[m.ID] {
				t.Fatal("message delivered twice")
			}
			seen[m.ID] = true
			if _, err := b.Show("target", m.ID); err != nil {
				t.Fatalf("full message no longer retrievable: %v", err)
			}
		}
		remaining, err := b.Inbox("target")
		if err != nil || len(remaining)+len(seen) != len(before) {
			t.Fatalf("mail disappeared between deliveries: %d remaining, %d delivered, %v", len(remaining), len(seen), err)
		}
		if len(remaining) > 0 && !strings.Contains(text, queuedMailHint) {
			t.Fatal("missing deferred-mail notice")
		}
	}
}

func TestHookHoldReportsQueuedBehindFirstFrame(t *testing.T) {
	b, _ := testBroker(t)
	for _, id := range []string{"sender", "target"} {
		if err := b.Hello(broker.SessionInfo{ID: id, Name: id}, nil, false, false); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if _, err := b.Send("sender", broker.SendReq{To: "target", Text: strings.Repeat("x", 600_000)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if before, err := b.Inbox("target"); len(before) != 1 || err != nil {
		t.Fatalf("fixture did not hit the frame limit: %d, %v", len(before), err)
	}
	c, err := session("target", broker.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.nc.Close()
	text, msgs := holdMail(c, integrations.BatchMax)
	if len(msgs) != 1 || !strings.Contains(text, queuedMailHint) {
		t.Fatalf("first-frame delivery lost the deferred-mail hint: %d messages, %q", len(msgs), text)
	}
}

func TestHookHoldKeepsRoomForDeferredMailHint(t *testing.T) {
	b, _ := testBroker(t)
	for _, id := range []string{"sender", "target"} {
		if err := b.Hello(broker.SessionInfo{ID: id}, nil, false, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, size := range []int{520_000, 1024, 600_000} {
		if _, err := b.Send("sender", broker.SendReq{To: "target", Text: strings.Repeat("x", size)}, nil); err != nil {
			t.Fatal(err)
		}
	}
	visible, err := b.Inbox("target")
	if err != nil || len(visible) != 2 {
		t.Fatalf("need two visible messages and one behind the wire frame, got %d: %v", len(visible), err)
	}
	full, _ := formatMail(visible, integrations.BatchMax, false)
	c, err := session("target", broker.SessionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	defer c.nc.Close()
	text, held := holdMail(c, len(full))
	if len(held) != 1 || held[0].ID != visible[0].ID ||
		!strings.Contains(text, visible[0].ID) || !strings.Contains(text, queuedMailHint) {
		t.Fatalf("len(held)=%d, bytes=%d, hint=%t; want one rendered message with the deferred-mail hint",
			len(held), len(text), strings.Contains(text, queuedMailHint))
	}
}

func TestHookMetadataCannotConsumeBodyBudget(t *testing.T) {
	m := &broker.Message{ID: "metadata", From: "peer", FromName: strings.Repeat("🧪", 4000), Text: "short", ExpectsReply: true}
	text, count := formatMail([]*broker.Message{m}, integrations.BatchMax, false)
	if count != 1 || len(text) > integrations.MessageMax || !utf8.ValidString(text) {
		t.Fatalf("invalid metadata budget: %d messages, %d bytes", count, len(text))
	}
	for _, required := range []string{integrations.Frame(), "show metadata", "reply metadata"} {
		if !strings.Contains(text, required) {
			t.Fatalf("metadata crowded out %q", required)
		}
	}
}

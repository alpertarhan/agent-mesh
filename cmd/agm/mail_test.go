package main

import (
	"strings"
	"testing"
)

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

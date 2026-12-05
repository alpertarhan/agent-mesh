package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

const v1Wait = 55 * time.Minute

type v1Hello struct {
	Protocol int    `json:"protocol"`
	Session  string `json:"session"`
	Harness  string `json:"harness,omitempty"`
	Name     string `json:"name,omitempty"`
	State    string `json:"state,omitempty"`
	PID      int    `json:"pid,omitempty"`
	TTL      int    `json:"ttl,omitempty"`
	Intro    bool   `json:"intro,omitempty"`
}

type v1Identity struct {
	Name  string `json:"name"`
	Intro bool   `json:"intro"`
}

type v1Message struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	Body    string `json:"body"`
	ReplyTo string `json:"reply_to"`
	Ask     bool   `json:"ask"`
}

type v1InboxParams struct {
	Max    int `json:"max_bytes"`
	WaitMS int `json:"wait_ms,omitempty"`
}

type v1Inbox struct {
	Messages []v1Message `json:"messages"`
	More     bool        `json:"more"`
}

type v1Ack struct {
	IDs []string `json:"ids"`
}

type v1Hook struct {
	call func(method string, params, result any) error
	out  io.Writer
	bin  string
	pid  int
}

func v1Intro(name, bin string) string {
	tail := ". Run agm list to find agents, agm send NAME 'message' to send, and agm inbox to read mail.\n"
	text := "You are " + name + " on agm. Its CLI is " + bin + tail
	if len(text) > 600 {
		return "You are " + name + " on agm. Put the installed agm on PATH" + tail
	}
	return text
}

func renderV1Message(m v1Message) string {
	kind := "message"
	if m.Ask {
		kind = "question"
	}
	head := "agm " + kind + " " + m.ID + " from " + m.From
	if m.ReplyTo != "" {
		head += ", in reply to " + m.ReplyTo
	}
	text := head + ":\n  " + strings.ReplaceAll(m.Body, "\n", "\n  ") + "\n"
	if m.Ask {
		text += fmt.Sprintf("To reply: agm reply %s %s '<answer>'\n", m.From, m.ID)
	}
	return text
}

func (h v1Hook) hookContext(event, text string, ids []string) {
	if text == "" {
		return
	}
	payload := map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": event, "additionalContext": text,
	}}
	enc := json.NewEncoder(h.out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(payload); err == nil && len(ids) > 0 {
		_ = h.call("ack", v1Ack{IDs: ids}, nil)
	}
}

func (h v1Hook) mail(intro string, limit, waitMS int) (string, []string) {
	const hint = "agm: more mail is queued.\n"
	var batch v1Inbox
	params := v1InboxParams{Max: max(4000, limit-len(intro)-len(hint)), WaitMS: waitMS}
	if h.call("inbox", params, &batch) != nil {
		return intro, nil
	}
	var out strings.Builder
	out.WriteString(intro)
	var ids []string
	for _, m := range batch.Messages {
		text := renderV1Message(m)
		if out.Len()+len(text)+len(hint) > limit {
			break
		}
		out.WriteString(text)
		ids = append(ids, m.ID)
	}
	if batch.More || len(ids) < len(batch.Messages) {
		out.WriteString(hint)
	}
	return out.String(), ids
}

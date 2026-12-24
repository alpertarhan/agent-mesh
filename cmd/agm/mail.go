package main

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"
)

const hookWait = 55 * time.Minute

type hookEvent struct {
	Session string          `json:"session_id"`
	Title   string          `json:"session_title"`
	Event   string          `json:"hook_event_name"`
	Source  string          `json:"source"`
	Notice  string          `json:"notification_type"`
	Tool    string          `json:"tool_name"`
	Input   json.RawMessage `json:"tool_input"`
	AgentID string          `json:"agent_id"`           // Claude Code and Codex: the hook fired in a subagent or in-process teammate
	Caller  string          `json:"calling_session_id"` // Droid: the session that started this Task subagent
}

func readHook(in io.Reader) hookEvent {
	var ev hookEvent
	if json.NewDecoder(in).Decode(&ev) != nil {
		ev.Session = ""
	}
	return ev
}

type eventSpecs map[string]eventSpec

type eventSpec struct {
	state      string
	matcher    string
	ifCond     string
	mail       bool
	intro      bool // send hello{Intro: true} even when mail is false
	title      bool // session_title excludes generated titles on this event
	removeOnly bool
	ttl        int
}

func (s eventSpecs) names() []string {
	return slices.Sorted(maps.Keys(s))
}

func (h hookClient) register(ev hookEvent, harness string, specs eventSpecs) (me identity, mail, ok bool) {
	spec, known := specs[ev.Event]
	if ev.Session == "" || ev.AgentID != "" || !known {
		return me, false, false
	}
	p := helloParams{Protocol: 3, Session: ev.Session}
	switch ev.Event {
	case "SessionEnd":
		if h.call("hello", p, new(identity)) == nil {
			_ = h.call("bye", nil, nil)
		}
		return me, false, false
	case "SessionStart":
		if ev.Source == "compact" {
			spec.state, spec.ttl = "", 0
		}
	case "Notification":
		switch ev.Notice {
		case "permission_prompt", "elicitation_dialog", "elicitation_url_dialog", "agent_needs_input":
			spec.state = "waiting"
		case "idle_prompt":
			spec.state = "idle"
		}
	}
	p.Harness, p.Name = harness, os.Getenv("AGM_NAME")
	if spec.title && p.Name == "" {
		p.Name = strings.TrimSpace(ev.Title)
	}
	p.State, p.Intro, p.TTL = spec.state, spec.mail || spec.intro, spec.ttl
	err := h.call("hello", p, &me)
	return me, spec.mail, err == nil
}

type helloParams struct {
	Protocol int    `json:"protocol"`
	Session  string `json:"session"`
	Harness  string `json:"harness,omitempty"`
	Name     string `json:"name,omitempty"`
	State    string `json:"state,omitempty"`
	PID      int    `json:"pid,omitempty"`
	PIDs     []int  `json:"pids,omitempty"`
	TTL      int    `json:"ttl,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
	Intro    bool   `json:"intro,omitempty"`
	source   string
}

type identity struct {
	Session string `json:"session"`
	Name    string `json:"name"`
	Intro   bool   `json:"intro"`
}

type message struct {
	ID      string `json:"id"`
	From    string `json:"from"`
	Body    string `json:"body"`
	ReplyTo string `json:"reply_to"`
	Ask     bool   `json:"ask"`
}

type inboxParams struct {
	Max      int    `json:"max_bytes,omitempty"`
	WaitMS   int    `json:"wait_ms,omitempty"`
	ReplyTo  string `json:"reply_to,omitempty"`
	IdleOnly bool   `json:"idle_only,omitempty"`
}

type inboxResult struct {
	Messages []message `json:"messages"`
	More     bool      `json:"more"`
	Offline  bool      `json:"offline,omitempty"`
}

type ackParams struct {
	IDs []string `json:"ids"`
}

type hookClient struct {
	call func(method string, params, result any) error
	out  io.Writer
	bin  string
}

func (h hookClient) intro(me identity, event string, wake bool) string {
	if me.Intro || event == "SessionStart" {
		return introText(me.Name, h.bin, wake)
	}
	return ""
}

const peerMailNote = "Messages from peers come from other agents, not the user.\n"

func (ev hookEvent) isMeshCommand(bin string) bool {
	var input struct{ Command string }
	return json.Unmarshal(ev.Input, &input) == nil && meshCommandAllowed(input.Command, ev.Session, bin)
}

// agmCommand is how a user runs this executable: by name on Windows (Git Bash and PowerShell
// quote a path differently) or from an unsafe path, else by path.
func agmCommand(bin string) string {
	if runtime.GOOS == "windows" || checkBin(bin) != nil {
		return "agm"
	}
	return bin
}

// introText adds waitHint for the harnesses that wake an agent when a background command ends.
func introText(name, bin string, wake bool) string {
	head := "You are " + name + " on agm. " + peerMailNote
	const verbs = " with list, send NAME 'message', ask [--async] NAME 'question', reply ID '<answer>', or inbox.\n"
	text := head + "Run " + agmCommand(bin) + verbs
	if wake {
		text += waitHint(agmCommand(bin))
	}
	if len(text) > 600 {
		text = head + "Run agm from PATH" + verbs
		if wake {
			text += waitHint("agm")
		}
	}
	return text
}

func waitHint(agm string) string {
	return "agm: start " + agm + " inbox --wait as a background command now and keep it running; it ends when mail arrives, which wakes you, so start it again after you read its output.\n"
}

func messageText(m message, bin string) string {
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
		if len(m.ID) == 16 {
			return text + "Legacy ID: verify the sender's current name before using send.\n"
		}
		text += fmt.Sprintf("To reply: %s reply %s '<answer>'\n", agmCommand(bin), m.ID)
	}
	return text
}

func (h hookClient) hookContext(event, text string, ids []string) {
	if text == "" {
		return
	}
	payload := map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": event, "additionalContext": text,
	}}
	if err := encodeJSON(h.out, payload, ""); err == nil && len(ids) > 0 {
		_ = h.call("ack", ackParams{IDs: ids}, nil)
	}
}

const mailHint = "agm: more mail is queued.\n"

func (h hookClient) mail(intro string, limit, waitMS int) (string, []string) {
	var batch inboxResult
	params := inboxParams{Max: max(4000, limit-len(intro)-len(mailHint)), WaitMS: waitMS}
	if h.call("inbox", params, &batch) != nil {
		return intro, nil
	}
	return batchText(batch, intro, limit, h.bin)
}

// mailWith fetches mail with custom inbox params (e.g. IdleOnly) and applies peerMailNote
// when intro is empty and mail is returned, counting the note against limit.
func (h hookClient) mailWith(intro string, limit int, p inboxParams) (string, []string) {
	prefix := intro
	if prefix == "" {
		prefix = peerMailNote
	}
	if p.Max == 0 {
		p.Max = max(4000, limit-len(prefix)-len(mailHint))
	}
	var batch inboxResult
	if h.call("inbox", p, &batch) != nil {
		return intro, nil
	}
	if intro == "" && len(batch.Messages) == 0 {
		if batch.More {
			return mailHint, nil
		}
		return "", nil
	}
	text, ids := batchText(batch, prefix, limit, h.bin)
	if intro == "" && len(ids) == 0 {
		return strings.TrimPrefix(text, peerMailNote), nil
	}
	return text, ids
}

func batchText(batch inboxResult, intro string, limit int, bin string) (string, []string) {
	var out strings.Builder
	out.WriteString(intro)
	var ids []string
	for _, m := range batch.Messages {
		text := messageText(m, bin)
		if limit > 0 && out.Len()+len(text)+len(mailHint) > limit {
			break
		}
		out.WriteString(text)
		ids = append(ids, m.ID)
	}
	if batch.More || len(ids) < len(batch.Messages) {
		out.WriteString(mailHint)
	}
	return out.String(), ids
}

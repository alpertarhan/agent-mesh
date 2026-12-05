package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

const hookBodyMax = 2000
const museOutputMax = 16000 // Muse rejects the entire hook answer above 16 KiB.

// exitCode makes main exit with code without printing an error.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit %d", int(e)) }

// hookEvent is the stdin payload of crush, Claude Code, Codex, Antigravity and Grok
// Build hooks.
type hookEvent struct {
	// Antigravity: camelCase fields; the event name is passed as an argument.
	ConversationID     string   `json:"conversationId"`
	WorkspacePaths     []string `json:"workspacePaths"`
	TerminationReason  string   `json:"terminationReason"`
	ContinuationActive bool     `json:"continuationActive"`
	FullyIdle          *bool    `json:"fullyIdle"`

	// Grok Build: camelCase on stdin, the same values in its environment.
	GrokSessionID string `json:"sessionId"`
	GrokEvent     string `json:"hookEventName"`

	SessionID        string `json:"session_id"`
	Cwd              string `json:"cwd"`
	Event            string `json:"hook_event_name"`
	StopHookActive   bool   `json:"stop_hook_active"`
	Prompt           string `json:"prompt"` // UserPromptSubmit
	ToolName         string `json:"tool_name"`
	GrokToolName     string `json:"toolName"`
	Source           string `json:"source"`            // SessionStart
	Model            string `json:"model"`             // Codex every event; Claude Code and Muse SessionStart
	ModelName        string `json:"modelName"`         // Antigravity
	NotificationType string `json:"notification_type"` // Notification
	ToolInput        struct {
		Command string `json:"command"`
	} `json:"tool_input"`
}

// hook is a harness hook entry point. It registers the calling session and delivers
// its mailbox in the harness's hook output format. Delivery errors are swallowed so
// a mesh problem never breaks the harness.
func hook(harness string, args []string, in io.Reader, out, errOut io.Writer) error {
	switch harness {
	case "crush", "claude", "codex", "agy", "grok", "droid", "muse":
	default:
		return fmt.Errorf("unsupported harness %q", harness)
	}
	// Grok runs the hooks Claude Code registers too, and marks the processes it spawns as
	// hooks. A Grok session is served by its own hooks: before any wait, hello or take.
	if harness == "claude" && (os.Getenv("GROK_HOOK_EVENT") != "" || os.Getenv("GROK_HOOK_NAME") != "") {
		return nil
	}
	agyEvent := ""
	if harness == "agy" && len(args) == 1 {
		agyEvent = args[0]
	}
	var ev hookEvent
	var typeErr *json.UnmarshalTypeError
	// A mistyped field (an MCP tool's non-string command) leaves the rest of the event decoded.
	if err := json.NewDecoder(in).Decode(&ev); err != nil && !errors.As(err, &typeErr) && (harness != "grok" || err != io.EOF) { // Grok also passes its values in the environment
		if harness == "agy" {
			_ = agyNoop(out, agyEvent)
		}
		return nil
	}
	if harness == "agy" {
		if len(args) != 1 {
			_ = agyNoop(out, "")
			return nil
		}
		ev.SessionID, ev.Event, args = ev.ConversationID, args[0], nil
		if len(ev.WorkspacePaths) > 0 {
			ev.Cwd = ev.WorkspacePaths[0]
		}
	}
	if harness == "grok" {
		ev.SessionID, ev.Event = cmp(ev.GrokSessionID, os.Getenv("GROK_SESSION_ID")), cmp(ev.GrokEvent, os.Getenv("GROK_HOOK_EVENT"))
		if ev.Event == "session_end" { // Grok 1.0.92 spells it so, on stdin and in the environment
			ev.Event = "SessionEnd"
		}
		ev.Cwd = cmp(ev.Cwd, os.Getenv("GROK_WORKSPACE_ROOT"))
	}
	if harness == "droid" && ev.SessionID == "" { // hook env only: never a substitute in ordinary tool shells
		ev.SessionID = os.Getenv("session_id")
	}
	if ev.SessionID == "" {
		if harness == "agy" {
			_ = agyNoop(out, agyEvent)
		}
		return nil
	}
	// A dead harness closes our stdout: get EPIPE and release the hold on close.
	signal.Ignore(syscall.SIGPIPE)
	info := broker.SessionInfo{Name: cmp(spawnName(ev.Prompt), os.Getenv("AGM_NAME")), Harness: harness, Cwd: ev.Cwd, PID: harnessPID()}
	if harness != "codex" { // Codex hooks run under its shared daemon: env is not the TUI's
		info.Pane = herdrPane()
	}

	if len(args) == 1 && args[0] == "--wait" {
		return wait(ev.SessionID, info, errOut)
	}
	// Harnesses kill their hooks after 3 to 30 s: a daemon that does not answer costs
	// 2 s here and the mail stays queued for the next event. The Stop waiter has an hour
	// and keeps the longer deadline of a command.
	if rpcDeadline.IsZero() {
		rpcDeadline = time.Now().Add(hookDeadline)
		defer func() { rpcDeadline = time.Time{} }() // a caller that runs hooks in-process keeps its own
	}
	if ev.Event == "SessionEnd" {
		if c, err := helloAs(ev.SessionID, broker.SessionInfo{}, true, false); err == nil { // it only says bye
			defer c.nc.Close()
			_ = c.call(broker.Request{Op: "bye"}, nil)
		}
		if harness == "agy" {
			_ = agyNoop(out, ev.Event)
		}
		return nil
	}
	// A hook on an event that cannot carry context says hello for presence only: it does not count as
	// having told the agent, so a crush turn that starts before the first tool call changes nothing.
	p := presenceOnly(harness, ev.Event)
	if harness == "agy" && ev.Event == "Stop" {
		p = true // an agy Stop hello must not mark the session told
	}
	c, err := helloAs(ev.SessionID, info, p, false)
	if err != nil {
		if harness == "agy" {
			_ = agyNoop(out, ev.Event)
		}
		return nil
	}
	defer c.nc.Close() // an uncommitted hold is released when this connection closes
	if harness == "agy" {
		if presenceOnly(harness, ev.Event) || (ev.Event == "Stop" && !agyStopAllowsContinue(ev)) {
			reportPresence(c, hookPresence(harness, ev))
			_ = agyNoop(out, ev.Event)
			return nil
		}
		mail, msgs := hold(c)
		p := hookPresence(harness, ev)
		if ev.Event == "Stop" && mail != "" && p != nil {
			p.State = "busy" // Stop returning "continue" keeps the turn active
		}
		reportPresence(c, p)
		intro := ""
		if ev.Event == "PreInvocation" {
			intro = hierarchyNote(c, ev.SessionID)
			if c.fresh {
				// The broker's told flag is the memory across hook processes: once a
				// session is told, later model calls do not receive the intro again.
				intro = "[agent-mesh] " + integrations.Instruction(meshCmd(), ev.SessionID) + "\n" + intro
			}
		}
		return finishHookMail(c, msgs, agyOutput(out, ev.Event, intro, mail))
	}
	reportPresence(c, hookPresence(harness, ev))
	if presenceOnly(harness, ev.Event) {
		return nil // no context channel on this event: leave mail queued for the next one that has
	}
	if harness == "grok" {
		return nil // Grok ignores hook output: mail stays queued until the agent runs agm inbox
	}
	if harness == "droid" && ev.Event != "SessionStart" && ev.Event != "UserPromptSubmit" {
		return nil // presence only: no injectable context on this event, leave mail queued for `agm inbox`
	}
	// Muse 1.4.25 passes plain text on from prompts only, and mail is not pushed at Stop.
	// So a Stop handler that an earlier install left in the settings file takes no mail
	// and blocks nothing: the next prompt speaks it.
	if harness == "muse" && ev.Event != "SessionStart" && ev.Event != "UserPromptSubmit" {
		return nil
	}
	intro := "[agent-mesh] " + integrations.Instruction(meshCmd(), ev.SessionID) + "\n"
	// crush has no session-start event: the tool call that first registers the session is where its
	// agent is told, once.
	first := harness == "crush" && c.fresh
	// The hierarchy is told where context can be injected each turn, never on other events
	// (a Stop with context would block the agent).
	var note string
	if ev.Event == "SessionStart" || ev.Event == "UserPromptSubmit" || first {
		note = hierarchyNote(c, ev.SessionID)
	}
	prefix := note
	if ev.Event == "SessionStart" || first {
		prefix = intro + note
	}
	if harness == "muse" {
		const tag = "[agent-mesh] "
		if len(prefix) > museOutputMax-mailMessageMax {
			// A long executable path can inflate the instructions; leave room for one message.
			prefix = "You are on agent-mesh as session " + ev.SessionID + ". The full setup instructions did not fit.\n" + note
		}
		budget := museOutputMax - len(strings.TrimPrefix(prefix, tag))
		if prefix == "" {
			budget += len(tag)
		}
		mail, msgs := holdMail(c, func(msgs []*broker.Message, more bool) (string, int) {
			return formatMuseMail(msgs, budget, more)
		})
		// Muse treats a leading "[" as JSON rather than plain context.
		_, err := fmt.Fprint(out, strings.TrimPrefix(prefix+mail, tag))
		return finishHookMail(c, msgs, err)
	}
	mail, msgs := hold(c)
	ctx := prefix + mail
	// crush has no command-level allow list: pre-approve plain mesh messaging commands.
	allow := harness == "crush" && ev.ToolName == "bash" && isMeshMessaging(ev.ToolInput.Command, ev.SessionID)
	if ctx == "" && !allow {
		return nil
	}
	var resp any
	switch {
	case harness == "crush":
		r := map[string]string{"decision": "none"}
		if allow {
			r["decision"] = "allow"
		}
		if ctx != "" {
			r["context"] = ctx
		}
		resp = r
	case ev.Event == "Stop":
		// Not delivered at stop → the agent would idle with unread mail. Block = keep going.
		resp = map[string]string{"decision": "block", "reason": ctx}
	default:
		resp = map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": ev.Event, "additionalContext": ctx}}
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return finishHookMail(c, msgs, enc.Encode(resp))
}

const hierarchyNames = 8 // reports named in the note; the rest is "+N more"

// hierarchyNote is the lead and reports sentences for one session, one line, or ""
// when nothing is set or the daemon cannot say.
func hierarchyNote(c *client, id string) string {
	var list []broker.SessionInfo
	if c.call(broker.Request{Op: "list"}, &list) != nil {
		return ""
	}
	byID := indexByID(list)
	// A name is another agent's text: quoted, without quote marks of its own.
	label := func(s broker.SessionInfo) string {
		name := strings.Join(strings.Fields(strings.ReplaceAll(termSafe(s.Name), `"`, "")), " ")
		return fmt.Sprintf("%q (%s)", name, stateOf(s))
	}
	var parts []string
	if me, ok := byID[id]; ok {
		if lead, ok := leadOf(me, byID); ok {
			parts = append(parts, integrations.LeadNote(label(lead)))
		}
	}
	if rs := reportsOf(id, list, byID); len(rs) > 0 {
		var names []string
		for i, s := range rs {
			if i == hierarchyNames {
				names = append(names, fmt.Sprintf("+%d more", len(rs)-i))
				break
			}
			names = append(names, label(s))
		}
		parts = append(parts, integrations.ReportsNote(strings.Join(names, ", ")))
	}
	if len(parts) == 0 {
		return ""
	}
	return "[agent-mesh] " + strings.Join(parts, " ") + " " + integrations.LabelNote() + "\n"
}

// presenceOnly lists the events we install only to learn state: their output cannot
// carry mail, so taking it there would lose it.
func presenceOnly(harness, event string) bool {
	switch harness {
	case "claude":
		return event == "PreToolUse" || event == "Notification" || event == "PermissionRequest"
	case "droid":
		return event == "Notification"
	case "codex":
		return event == "PreToolUse" || event == "PermissionRequest" || event == "Interrupt"
	case "crush":
		return event == "TurnStart" || event == "TurnEnd" || event == "Interrupt"
	case "agy":
		return event != "PreInvocation" && event != "Stop"
	}
	return false
}

// A full write is not proof that the harness read or accepted the output.
func finishHookMail(c *client, msgs []*broker.Message, err error) error {
	if err == nil && len(msgs) > 0 {
		_ = c.call(broker.Request{Op: "hook_commit"}, nil)
	}
	return nil // never fail the harness
}

var spawnPrompt = sync.OnceValue(func() *regexp.Regexp {
	return regexp.MustCompile(`^\[agent-mesh\] You are "([^"]+)", an agent spawned by `)
})

// spawnName is the reserved name in a `agm spawn` first prompt. Harnesses whose hooks
// cannot see the spawn tab's AGM_NAME (Codex) get their name from it.
func spawnName(prompt string) string {
	if m := spawnPrompt().FindStringSubmatch(prompt); m != nil {
		return m[1]
	}
	return ""
}

// agyStopAllowsContinue reports whether an Antigravity Stop hook should take mail
// and keep the turn going: only on a genuine completion that is not already a
// Stop-hook continuation and has no background tasks still running.
func agyStopAllowsContinue(ev hookEvent) bool {
	if ev.ContinuationActive {
		return false
	}
	if ev.TerminationReason != "" && ev.TerminationReason != "NO_TOOL_CALL" {
		return false
	}
	if ev.FullyIdle != nil && !*ev.FullyIdle {
		return false
	}
	return true
}

func agyNoop(out io.Writer, event string) error {
	if event == "Stop" {
		return agyOutput(out, "Stop", "", "")
	}
	return agyOutput(out, "", "", "")
}

// agyOutput: PreInvocation injects the one-time intro and mail as persistent user
// messages (so later steps still see them). Stop with mail keeps the agent going;
// every path emits valid JSON.
func agyOutput(out io.Writer, event, intro, mail string) error {
	var resp any
	switch event {
	case "PreInvocation":
		steps := []map[string]string{}
		if intro != "" {
			steps = append(steps, map[string]string{"userMessage": intro})
		}
		if mail != "" {
			steps = append(steps, map[string]string{"userMessage": mail})
		}
		if len(steps) == 0 {
			resp = map[string]any{}
		} else {
			resp = map[string]any{"injectSteps": steps}
		}
	case "Stop":
		if mail == "" {
			resp = map[string]string{"decision": "allow"}
		} else {
			resp = map[string]string{"decision": "continue", "reason": mail}
		}
	default:
		resp = map[string]any{}
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	return enc.Encode(resp)
}

const (
	hookDeadline = 2 * time.Second  // under the shortest hook timeout the adapters install (3 s)
	waitMax      = 55 * time.Minute // below the hook timeout we install (3600s)
)

// wait is a Claude Code asyncRewake hook: it blocks until mail arrives, prints it to
// stderr, and exits 2, which wakes an idle Claude. A newer waiter for the same session
// replaces this one (the daemon closes our connection); we then exit 0 quietly.
func wait(id string, info broker.SessionInfo, errOut io.Writer) error {
	c, err := dial()
	if err != nil {
		return nil
	}
	defer c.nc.Close()
	info.ID = id
	if c.call(broker.Request{Op: "hello", Session: &info, Wait: true}, nil) != nil {
		return nil
	}
	_ = c.nc.SetDeadline(time.Time{}) // it listens for as long as the harness runs
	// This connection only listens; takes go over a fresh connection. Closed channel =
	// replaced by a newer waiter, or daemon gone.
	mail := make(chan struct{}, 1)
	if len(c.events) > 0 { // mailbox replayed before the hello response
		mail <- struct{}{}
	}
	go func() {
		defer close(mail)
		for {
			var ev broker.Event
			if c.next(&ev) != nil {
				return
			}
			if ev.Message != nil {
				select {
				case mail <- struct{}{}:
				default:
				}
			}
		}
	}()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	timeout := time.After(waitMax)
	for {
		select {
		case _, ok := <-mail:
			if !ok {
				return nil
			}
			t, err := helloAs(id, broker.SessionInfo{}, false, false)
			if err != nil {
				return nil
			}
			ctx, msgs := hold(t)
			if ctx != "" { // empty: another hook held or delivered it first
				_, err := fmt.Fprint(errOut, ctx)
				_ = finishHookMail(t, msgs, err)
				t.nc.Close()
				return exitCode(2)
			}
			t.nc.Close()
		case <-tick.C:
			if info.PID != 0 && syscall.Kill(info.PID, 0) == syscall.ESRCH {
				return nil // harness is gone
			}
		case <-timeout:
			return nil
		}
	}
}

// herdrPane is the herdr pane this process runs in, if any.
func herdrPane() string {
	if os.Getenv("HERDR_ENV") != "1" {
		return ""
	}
	return os.Getenv("HERDR_PANE_ID")
}

// binPath is the path configs and agents should use to run this binary, and whether
// it is the `agm` on PATH. The PATH entry (brew/AUR symlink, curl or npm install
// location) survives upgrades; the resolved versioned path (e.g. brew's Cellar) does not.
func binPath() (string, bool) {
	exe, err := executable()
	if err != nil {
		return "agm", true
	}
	if p, err := exec.LookPath("agm"); err == nil {
		if abs, err := filepath.Abs(p); err == nil && sameFile(abs, exe) {
			return abs, true
		}
	}
	return exe, false
}

func sameFile(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

// meshCmd is how agents should invoke us: "agm" if that is this binary, else its path,
// quoted for a shell. Callers use it as it is.
func meshCmd() string {
	if p, onPath := binPath(); !onPath {
		return shellQuote(p)
	}
	return "agm"
}

func hold(c *client) (string, []*broker.Message) {
	return holdMail(c, func(msgs []*broker.Message, more bool) (string, int) {
		text, count := formatMail(msgs)
		if more {
			text += queuedMailHint
		}
		return text, count
	})
}

// Inspect first, then reserve only the messages that fit this delivery.
func holdMail(c *client, format func([]*broker.Message, bool) (string, int)) (string, []*broker.Message) {
	var msgs []*broker.Message
	if c.call(broker.Request{Op: "inbox"}, &msgs) != nil || len(msgs) == 0 {
		return "", nil
	}
	if c.needProtocol("hook handoff") != nil || c.hookHold < broker.HookHoldSupport {
		return "", nil // leave mail queued instead of falling back to a destructive take
	}
	_, count := format(msgs, false)
	more := count < len(msgs)
	ids := make([]string, count)
	for i := range ids {
		ids[i] = msgs[i].ID
	}
	if count == 0 || c.call(broker.Request{Op: "hook_hold", IDs: ids}, &msgs) != nil || len(msgs) == 0 {
		return "", nil
	}
	c.events = c.events[:0]
	text, _ := format(msgs, more)
	return text, msgs
}

const mailMessageMax = 8000 // UTF-8 bytes, including metadata and retrieval/reply hints
const mailBatchMax = 24000
const queuedMailHint = "[agent-mesh] More mail remains queued for a later delivery.\n"

// formatMail returns a bounded preview and the consumed prefix length. Callers must
// leave the suffix queued; truncating output must never silently consume its mail.
func formatMail(msgs []*broker.Message) (string, int) {
	if len(msgs) == 0 {
		return "", 0
	}
	overhead := len(mailHeader(len(msgs))) + len(queuedMailHint)
	var body strings.Builder
	count := 0
	for _, m := range msgs {
		text := formatMailMessage(m, mailMessageMax-overhead)
		if overhead+body.Len()+len(text) > mailBatchMax {
			break
		}
		body.WriteString(text)
		count++
	}
	text := mailHeader(count) + body.String()
	if count < len(msgs) {
		text += queuedMailHint
	}
	return text, count
}

func mailHeader(count int) string {
	return fmt.Sprintf("[agent-mesh] %d message(s) from other agents. %s\n", count, integrations.Frame())
}

func formatMuseMail(msgs []*broker.Message, budget int, more bool) (string, int) {
	// Preview sizes must stay fixed when the broker returns only a subset of the selection.
	messageBudget := mailMessageMax - len(mailHeader(1)) - len(queuedMailHint)
	var body strings.Builder
	var count, end int
	for i, m := range msgs {
		preview := formatMailMessage(m, messageBudget)
		size := len(mailHeader(i+1)) + body.Len() + len(preview)
		if size > budget {
			break
		}
		body.WriteString(preview)
		if more || i+1 < len(msgs) {
			size += len(queuedMailHint)
		}
		if size <= budget {
			count, end = i+1, body.Len()
		}
	}
	if count == 0 {
		return "", 0
	}
	text := mailHeader(count) + body.String()[:end]
	if more || count < len(msgs) {
		text += queuedMailHint
	}
	return text, count
}

func formatMailMessage(m *broker.Message, budget int) string {
	name := broker.Preview(cmp(m.FromName, m.From), 128)
	from := broker.Preview(m.From, 256)
	replyTo := broker.Preview(m.ReplyTo, 256)
	metadataCut := name != cmp(m.FromName, m.From) || from != m.From || replyTo != m.ReplyTo
	hdr := m.ID
	if m.ReplyTo != "" {
		hdr += " re " + replyTo
	}
	head := fmt.Sprintf("[%s %s] from %s (%s): ", kindOf(m), hdr, name, from)
	full := fmt.Sprintf("  -> %s\n", integrations.FullTextHint(meshCmd(), m.ID))
	reply := ""
	if m.ExpectsReply {
		reply = fmt.Sprintf("  -> %s\n", integrations.ReplyHint(meshCmd(), m.ID))
	}
	refNote := ""
	for _, a := range m.Attachments {
		if a.Type == "ref" {
			refNote = "  " + integrations.RefNote() + "\n"
			break
		}
	}
	left := budget - len(head) - len(full) - len(reply) - len(refNote) - 1
	if left < 32 {
		return "Message preview omitted: metadata exceeds the budget. Inspect inbox/history for the full message before acting.\n"
	}
	body := indentBody(m.Text)
	bodyCut := len(body) > min(hookBodyMax, left)
	cut := bodyCut || metadataCut
	if bodyCut {
		body = broker.CutUTF8(body, min(hookBodyMax, left)-len("... (truncated)")) + "... (truncated)"
	}
	var out strings.Builder
	out.WriteString(head + body + "\n")
	left -= len(body)
	refShown := false
	for _, a := range m.Attachments {
		var text string
		if a.Type == "ref" {
			text = "  file: " + shellQuote(a.Path) + "\n"
		} else {
			cut = true // inline attachments remain previews; show retrieves the original
			text = fmt.Sprintf("  attachment %s %q (%d bytes): %s\n", broker.Preview(a.Type, 32), broker.Preview(a.Name, 80), len(a.Content), broker.Preview(a.Content, 300))
		}
		if len(text) > left {
			cut = true
			continue // never render half a reference path or attachment heading
		}
		out.WriteString(text)
		left -= len(text)
		refShown = refShown || a.Type == "ref"
	}
	if refShown {
		out.WriteString(refNote)
	}
	if cut {
		out.WriteString(full)
	}
	out.WriteString(reply)
	return out.String()
}

// isMeshMessaging reports whether cmd is one messaging, discovery, or task-metadata command
// invocation: no chaining, pipes, redirects, substitution, or other programs. Quoted
// text may contain anything except substitution inside double quotes. -as is accepted only
// when it names self, the session whose hook this is: any other id reads or sends as someone else.
func isMeshMessaging(cmd, self string) bool {
	var words []string
	var cur strings.Builder
	inWord := false
	quote := byte(0)
	for i := 0; i < len(cmd); i++ {
		ch := cmd[i]
		switch {
		case quote == '\'':
			if ch == '\'' {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
		case quote == '"':
			switch ch {
			case '"':
				quote = 0
			case '`', '$', '\\':
				return false // substitution / escapes inside double quotes
			default:
				cur.WriteByte(ch)
			}
		case ch == '\'' || ch == '"':
			quote, inWord = ch, true
		case ch == ' ' || ch == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		case strings.IndexByte(";&|<>`$()\\\n\r{}*?[]~#!", ch) >= 0:
			return false
		default:
			cur.WriteByte(ch)
			inWord = true
		}
	}
	if quote != 0 {
		return false
	}
	if inWord {
		words = append(words, cur.String())
	}
	if bin, _ := binPath(); len(words) < 2 || (words[0] != "agm" && words[0] != bin) {
		return false
	}
	args := words[1:]
	if len(args) >= 2 && args[0] == "-as" {
		if args[1] != self {
			return false
		}
		args = args[2:]
	}
	// Not the *-file verbs: they read local files and need normal approval.
	return len(args) > 0 && slices.Contains([]string{"list", "inspect", "watch", "task", "send", "ask", "reply", "inbox", "history", "show", "whoami", "resolve", "wait", "ack", "role"}, args[0])
}

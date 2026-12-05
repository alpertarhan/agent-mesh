package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alpertarhan/agent-mesh/internal/broker"
	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

// stdoutTerm/stderrTerm: whether plain output goes to a terminal. Peer-controlled
// strings in plain output are then control-stripped (termSafe): escape sequences in
// peer text could otherwise write the clipboard (OSC 52), retitle or clear the
// terminal. Piped output (what agents read through their shell tool) and -json are
// byte-identical and never sanitized. Tests flip the flags directly.
var (
	stdoutTerm = isTTY(os.Stdout)
	stderrTerm = isTTY(os.Stderr)
)

func peer(s string) string {
	if !stdoutTerm {
		return s
	}
	return termSafe(s)
}

func peerErr(s string) string {
	if !stderrTerm {
		return s
	}
	return termSafe(s)
}

// termSafe replaces terminal-dangerous runes in s with U+FFFD: C0 controls except
// \n and \t, DEL, C1 controls (CSI at U+009B), the bidi controls and the other format characters (category Cf),
// except the two zero-width joiners, which scripts and emoji sequences need. With ESC gone,
// what remains of a sequence is harmless text, and the markers show what was removed.
func termSafe(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r < 0x20 || r == 0x7f, r >= 0x80 && r <= 0x9f, r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, unicode.Is(unicode.Cf, r) && r != 0x200c && r != 0x200d:
			return utf8.RuneError
		}
		return r
	}, s)
}

// indentBody indents the lines after the first, so a message cannot start a line that reads as a header.
func indentBody(s string) string { return strings.ReplaceAll(s, "\n", "\n  ") }

func kindOf(m *broker.Message) string {
	switch {
	case m.ExpectsReply:
		return "ASK"
	case m.ReplyTo != "":
		return "REPLY"
	}
	return "MSG"
}

// refLines describes file references for an agent: absolute, shell-quoted paths.
// safe is the caller's terminal sanitizer (stdout or stderr).
func refLines(atts []broker.Attachment, indent string, safe func(string) string) string {
	var sb strings.Builder
	for _, a := range atts {
		if a.Type == "ref" {
			fmt.Fprintf(&sb, "%sfile: %s\n", indent, safe(shellQuote(a.Path)))
		}
	}
	if sb.Len() > 0 {
		sb.WriteString(indent + integrations.RefNote() + "\n")
	}
	return sb.String()
}

func printSendReceipt(m broker.Message, key string, asJSON bool) error {
	if asJSON {
		return encodeOut(struct {
			ID         string    `json:"id"`
			To         string    `json:"to"`
			Status     string    `json:"status"`
			RequestKey string    `json:"request_key,omitempty"`
			At         time.Time `json:"at"`
		}{ID: m.ID, To: m.To, Status: "broker_accepted", RequestKey: key, At: m.At})
	}
	text := fmt.Sprintf("accepted by broker: %s -> %s", peer(m.ID), peer(m.To))
	if key != "" {
		text += " (key " + peer(key) + ")"
	}
	return printlnOut(text)
}

// printMessage prints one full message for `agm show`.
func printMessage(w io.Writer, m *broker.Message) {
	fmt.Fprintf(w, "%s %s  from %s (%s) to %s  %s\n", kindOf(m), peer(m.ID), peer(cmp(m.FromName, m.From)), peer(m.From), peer(m.To), m.At.Local().Format(time.DateTime))
	if m.ReplyTo != "" {
		fmt.Fprintf(w, "reply to %s\n", peer(m.ReplyTo))
	}
	fmt.Fprintf(w, "\n%s\n", indentBody(peer(m.Text)))
	for _, a := range m.Attachments {
		if a.Type != "ref" {
			fmt.Fprintf(w, "\n--- %s: %s ---\n%s\n", peer(a.Type), peer(a.Name), indentBody(peer(a.Content)))
		}
	}
	if refs := refLines(m.Attachments, "", peer); refs != "" {
		fmt.Fprintf(w, "\n%s", refs)
	}
}

// printHistory prints history summaries, newest last.
func printHistory(w, errOut io.Writer, h []broker.Summary) {
	if len(h) == 0 {
		fmt.Fprintln(errOut, "no messages in history")
		return
	}
	for _, s := range h {
		name := cmp(s.ToName, s.To)
		arrow := "->"
		if s.Dir == "in" {
			name, arrow = cmp(s.FromName, s.From), "<-"
		}
		kind := "MSG"
		if s.ExpectsReply {
			kind = "ASK"
		} else if s.ReplyTo != "" {
			kind = "REPLY"
		}
		fmt.Fprintf(w, "%s %s %-5s %s %s: %s", s.At.Local().Format("01-02 15:04"), peer(s.ID), kind, arrow, peer(name), peer(s.Preview))
		if len(s.Refs) > 0 {
			refs := make([]string, len(s.Refs))
			for i, r := range s.Refs {
				refs[i] = peer(r)
			}
			fmt.Fprintf(w, " [files: %s]", strings.Join(refs, ", "))
		}
		fmt.Fprintln(w)
	}
	fmt.Fprintln(errOut, "full text: agm show <id>")
}

// printList prints sessions for humans: live first, then by name.
func printList(w, errOut io.Writer, list []broker.SessionInfo, metrics bool) {
	if len(list) == 0 {
		fmt.Fprintln(errOut, "no sessions yet: start a harness with an installed adapter (agm status)")
		return
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].Live != list[j].Live {
			return list[i].Live
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	ids := make([]string, len(list))
	for i, s := range list {
		ids[i] = s.ID
	}
	short := shortIDs(ids)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	header := "NAME\tROLE\tHARNESS\tLINK\tACTIVITY\tMODEL\tQUEUED\tID\tCWD\tTASK"
	if metrics {
		header += "\tLAST_TPS\tLAST_TTFT\tCONTEXT\tMETRIC_AGE"
	}
	fmt.Fprintln(tw, header)
	for _, s := range list {
		link := "offline"
		if s.Connected {
			link = "connected"
		} else if s.Live {
			link = "live" // older daemons cannot distinguish PID liveness from a connection
		}
		model, task, role := "unknown", "-", "-"
		if s.Role != nil {
			role = s.Role.Name
		}
		if p := s.Presence; p != nil && !p.Stale {
			model = cmp(p.Model, "unknown")
		}
		if s.Task != nil {
			task = broker.Preview(s.Task.Summary, 48)
			if s.Task.State != "" {
				task = s.Task.State + ": " + task
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s", peer(s.Name), peer(role), peer(cmp(s.Harness, "-")), link, peer(cmp(s.Activity, "unknown")), peer(model), s.Queued, peer(short[s.ID]), peer(tildePath(s.Cwd)), peer(task))
		if metrics {
			tps, ttft, context, age := metricColumns(s.Presence)
			fmt.Fprintf(tw, "\t%s\t%s\t%s\t%s", tps, ttft, context, age)
		}
		fmt.Fprintln(tw)
	}
	_ = tw.Flush() // the columns are printed; a closed pipe is the reader's choice
}

// printInbox prints queued messages in full (inbox is where they are read).
func printInbox(w, errOut io.Writer, msgs []*broker.Message) {
	if len(msgs) == 0 {
		fmt.Fprintln(errOut, "inbox empty")
		return
	}
	fmt.Fprintf(w, "[agent-mesh] %d message(s) from other agents. %s\n", len(msgs), integrations.Frame())
	for i, m := range msgs {
		if i > 0 {
			fmt.Fprintln(w)
		}
		hdr := m.ID
		if m.ReplyTo != "" {
			hdr += " re " + m.ReplyTo
		}
		fmt.Fprintf(w, "[%s %s] from %s (%s) at %s\n%s\n", kindOf(m), peer(hdr), peer(cmp(m.FromName, m.From)), peer(m.From), m.At.Local().Format("15:04"), indentBody(peer(m.Text)))
		for _, a := range m.Attachments {
			if a.Type != "ref" {
				fmt.Fprintf(w, "--- %s: %s ---\n%s\n", peer(a.Type), peer(a.Name), indentBody(peer(a.Content)))
			}
		}
		fmt.Fprint(w, refLines(m.Attachments, "", peer))
		if m.ExpectsReply {
			fmt.Fprintf(w, "-> %s\n", integrations.ReplyHint(meshCmd(), m.ID))
		}
	}
}

// shortIDs maps each id longer than 12 characters to its shortest prefix of at least 8 characters that no other
// id starts with (a unique prefix is a valid target); the full id if there is none.
func shortIDs(ids []string) map[string]string {
	out := make(map[string]string, len(ids))
	for _, id := range ids {
		r := []rune(id)
		out[id] = id
		if len(r) <= 12 { // short enough to show in full
			continue
		}
		for n := 8; n < len(r); n++ {
			p := string(r[:n])
			unique := true
			for _, o := range ids {
				if o != id && strings.HasPrefix(o, p) {
					unique = false
					break
				}
			}
			if unique {
				out[id] = p
				break
			}
		}
	}
	return out
}

func tildePath(p string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && (p == home || strings.HasPrefix(p, home+"/")) {
		return "~" + p[len(home):]
	}
	return cmp(p, "-")
}

// isTTY reports whether f is a terminal (human progress goes there only).
func isTTY(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// replyExtras writes what a blocking ask cannot put on stdout: file references and
// attachments of the reply (always, not only on a terminal: it is message content).
func replyExtras(w io.Writer, m *broker.Message) {
	if len(m.Attachments) == 0 {
		return
	}
	fmt.Fprintf(w, "reply %s has attachments:\n", peerErr(m.ID))
	fmt.Fprint(w, refLines(m.Attachments, "  ", peerErr))
	for _, a := range m.Attachments {
		if a.Type != "ref" {
			fmt.Fprintf(w, "  attachment %s %q (%d bytes): full text with %s show %s\n", peerErr(a.Type), peerErr(broker.Preview(a.Name, 80)), len(a.Content), meshCmd(), peerErr(m.ID))
		}
	}
}

// whoami is the output of `agm whoami`.
type whoami struct {
	ID         string              `json:"id"`
	Source     string              `json:"source"`
	Registered bool                `json:"registered"`
	Session    *broker.SessionInfo `json:"session,omitempty"`
}

func printWhoami(w io.Writer, who whoami, list []broker.SessionInfo) {
	fmt.Fprintf(w, "session  %s\nsource   %s\n", peer(who.ID), who.Source)
	if !who.Registered {
		fmt.Fprintln(w, "state    not registered with the daemon")
		return
	}
	// Identity and declarations only: presence and metrics are inspect's.
	fmt.Fprintf(w, "name     %s\n", peer(who.Session.Name))
	if who.Session.Harness != "" {
		fmt.Fprintf(w, "harness  %s\n", peer(who.Session.Harness))
	}
	printDeclarations(w, *who.Session)
	byID := indexByID(list)
	if lead, ok := leadOf(*who.Session, byID); ok {
		fmt.Fprintf(w, "reports to %s (%s)\n", peer(lead.Name), peer(lead.ID))
	}
	if rs := reportsOf(who.ID, list, byID); len(rs) > 0 {
		names := make([]string, len(rs))
		for i, s := range rs {
			names[i] = peer(s.Name)
		}
		fmt.Fprintf(w, "reports  %s\n", strings.Join(names, ", "))
	}
}

// reportsOf lists the sessions whose lead is id, ordered by name then id.
func reportsOf(id string, list []broker.SessionInfo, byID map[string]broker.SessionInfo) []broker.SessionInfo {
	var out []broker.SessionInfo
	for _, s := range list {
		if l, ok := leadOf(s, byID); ok && l.ID == id {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		return a < b || a == b && out[i].ID < out[j].ID
	})
	return out
}

// stateOf is one word for the list's link and activity columns: offline when nothing is
// attached to the session, else what it is doing.
func stateOf(s broker.SessionInfo) string {
	if !s.Live && !s.Connected {
		return "offline"
	}
	return cmp(s.Activity, "unknown")
}

func indexByID(list []broker.SessionInfo) map[string]broker.SessionInfo {
	byID := make(map[string]broker.SessionInfo, len(list))
	for _, s := range list {
		byID[s.ID] = s
	}
	return byID
}

// leadOf is the one rule for who leads a session: reports_to when it names a known
// session, else the spawning parent when that is known, else nobody.
func leadOf(s broker.SessionInfo, byID map[string]broker.SessionInfo) (broker.SessionInfo, bool) {
	for _, id := range []string{s.ReportsTo, s.Parent} {
		if l, ok := byID[id]; ok && id != "" && id != s.ID {
			return l, true
		}
	}
	return broker.SessionInfo{}, false
}

// printTree prints the reporting tree: roots have no lead; siblings are ordered by
// name (case-insensitive), then id, so the output is deterministic.
func printTree(w, errOut io.Writer, list []broker.SessionInfo) {
	if len(list) == 0 {
		fmt.Fprintln(errOut, "no sessions yet: start a harness with an installed adapter (agm status)")
		return
	}
	byID := indexByID(list)
	sorted := slices.Clone(list)
	sort.Slice(sorted, func(i, j int) bool {
		a, b := strings.ToLower(sorted[i].Name), strings.ToLower(sorted[j].Name)
		return a < b || a == b && sorted[i].ID < sorted[j].ID
	})
	kids := map[string][]broker.SessionInfo{}
	var roots []broker.SessionInfo
	for _, s := range sorted {
		if l, ok := leadOf(s, byID); ok {
			kids[l.ID] = append(kids[l.ID], s)
		} else {
			roots = append(roots, s)
		}
	}
	seen := map[string]bool{}
	var walk func(s broker.SessionInfo, prefix string)
	walk = func(s broker.SessionInfo, prefix string) {
		seen[s.ID] = true
		fmt.Fprintf(w, "%s  %s  %s\n", peer(s.Name), peer(stateOf(s)), peer(cmp(s.Harness, "-")))
		var open []broker.SessionInfo
		for _, k := range kids[s.ID] {
			if !seen[k.ID] {
				open = append(open, k)
			}
		}
		for i, k := range open {
			last := i == len(open)-1
			fmt.Fprint(w, prefix)
			if last {
				fmt.Fprint(w, "└─ ")
				walk(k, prefix+"   ")
			} else {
				fmt.Fprint(w, "├─ ")
				walk(k, prefix+"│  ")
			}
		}
	}
	for _, r := range roots {
		walk(r, "")
	}
	// A cycle in the parent chain has no root: its first member by name becomes one.
	for _, s := range sorted {
		if !seen[s.ID] {
			walk(s, "")
		}
	}
}

// printSession prints one session in full (`agm resolve`): the full id, never a prefix.
func printSession(w io.Writer, s broker.SessionInfo) {
	fmt.Fprintf(w, "session  %s\n", peer(s.ID))
	printSessionFields(w, s)
}

func printSessionFields(w io.Writer, s broker.SessionInfo) {
	state := "offline"
	if s.Live {
		state = "live"
	}
	fmt.Fprintf(w, "name     %s\nstate    %s\nqueued   %d\n", peer(s.Name), state, s.Queued)
	if s.Harness != "" {
		fmt.Fprintf(w, "harness  %s\n", peer(s.Harness))
	}
	if s.Cwd != "" {
		fmt.Fprintf(w, "cwd      %s\n", peer(tildePath(s.Cwd)))
	}
	printDeclarations(w, s)
	printPresence(w, s)
}

// ackResult is the output of `agm ack -json`.
type ackResult struct {
	Acked     []string `json:"acked"`
	NotQueued []string `json:"not_queued"`
}

// isMsgID reports whether s is a full message id (16 lowercase hex digits):
// ack is destructive, so it takes no prefixes.
func isMsgID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, r := range s {
		if !('0' <= r && r <= '9' || 'a' <= r && r <= 'f') {
			return false
		}
	}
	return true
}

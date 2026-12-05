// Command agm is the agent-mesh daemon and CLI.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

const usage = `usage: agm [-as SESSION] <command> [args]

  daemon [-auto]                  run the broker (auto-started by other commands)
                                  -auto: exit after two idle minutes; the next
                                  client starts it again
  hello [-name N] [-harness H]    register/rename this session
  list [-state STATE] [-role NAME] [-harness H] [-metrics] [-tree] [-json]
                                  discover sessions and current work
                                  -tree: the reporting tree (lead, else spawner) instead of the table
  inspect [-json] <target>         identity, presence, task and metrics of <target>:
                                  the session a message to <target> would reach
  watch [-json]                   changed snapshots every second until Ctrl+C (for people;
                                  not pre-approved: use wait in a harness)
  task set [-request MSG] [-state STATE] [-scope PATH]... [-waiting-for TEXT] <summary...>
  task clear                      publish/clear this session's current task
  role set [-json] NAME DESCRIPTION | role clear [-json]
                                  publish/clear this session's ongoing responsibility
  report-to [-of SESSION] [-json] <lead> | report-to -of SESSION -clear [-json] | report-to -clear [-json]
                                  declare who this session reports to (id, name or prefix);
                                  a display label: routes no mail, grants nothing
                                  (-of SESSION sets it for another session by id, name or prefix;
                                  so does agm -as SESSION report-to ...)
  whoami [-json]                  the session this command acts as, and why
  send [-ref PATH]... <to> <text...>   fire-and-forget message (prints its id)
  ask [-timeout 120s] [-no-wait] [-ref PATH]... <to> <text...>
                                  send and wait for the reply (prints the reply);
                                  -no-wait prints the question id instead
  wait [-timeout 120s] -reply-to <question-id>
                                  the reply to your question (now, or when it arrives)
  wait [-timeout 120s] -until idle|busy|waiting|unknown|offline|done <target>
                                  block until that session reports the state, or its task is done;
                                  what its harness reported, not proof the work is finished
  reply [-ref PATH]... <msg-id> <text...>  answer a message
  send-file|ask-file|reply-file [-timeout D] [-ref PATH]... <to|msg-id> <path|->
                                  same, text read from a file or stdin (-)
  ack <msg-id>...                 remove these messages from your queue (full ids)
  inbox [-ack] [-json]            show queued messages
  history [-n 20] [-with PEER] [-thread MSG-ID] [-json]
                                  recent messages you sent or received
  show [-json] <msg-id>           one full message from history (does not mark it seen)
  track [-json] <msg-id>          check queue, delivery evidence, explicit seen and reply
  seen [-json] <msg-id>           confirm you saw a message; does not remove it or reply
  install [harness...]            install adapters (default: every detected harness)
  refresh                         update previously installed adapters and skills only
  uninstall <harness...>          remove adapters
  status                          adapter status per harness
  restart                         restart the daemon
  version                         print the version
  spawn [-harness pi] [-name N] [-cwd D] [-focus] <task...>
                                  start an agent in a new herdr tab with a task
                                  (max 8 spawned at once, 2 levels deep)
  hook <harness> [--wait]         hook entry point: crush | claude | codex | agy | grok | droid | muse
                                  (--wait: Claude asyncRewake waiter, exits 2 on mail)
  link [-name NAME] [-remote-socket PATH] DEST
                                  serve DEST's remote socket from this daemon
                                  over ssh, restricted to NAME/ sessions (runs until interrupted)
  studio [-no-open]             launch the localhost Studio host (agm-studio)
                                  ephemeral port; opens the browser unless -no-open

Common workflows:
  Find who is available:  agm list -metrics → agm inspect TARGET
  Hand off work:          agm ask -no-wait -receipt TARGET 'goal and scope'
  Check one message:      agm track MESSAGE_ID    (not agm status, which lists adapters)
  Confirm or answer:      agm seen MESSAGE_ID  |  agm reply MESSAGE_ID 'result'
  Send multiline text:    agm send-file TARGET - < report.txt
  Inspect this host:      agm whoami -json  |  agm status -json

Name: harness session name, $AGM_NAME, or a generated one (swift-otter).
Targets: id, id prefix, name, or name@harness (case-insensitive).
-ref sends a file's absolute path, not its content; the receiver reads the current file.
Sending verbs also accept -key TOKEN (safe identical retries) and -receipt (compact broker receipt).
With ask/ask-file, -key and -receipt require -no-wait; use wait separately.
Session id: -as, $AGM_SESSION, or the registered harness process this command runs under.
Flags (-json, -ref, -timeout) go before <to>/<msg-id>: a word after it matching one of
the command's flags (e.g. agm send bob -json) is a usage error, not text. Put --
before <to> to send such a word literally. With -json, errors are {"error":{"code":"...","message":"..."}} on stderr.
Socket: $AGM_SOCKET (default ~/.agent-mesh/mesh.sock).
`

func main() {
	as := flag.String("as", os.Getenv("AGM_SESSION"), "session id")
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flag.Parse()
	if flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	explicit := false
	flag.Visit(func(f *flag.Flag) { explicit = explicit || f.Name == "as" })
	if !explicit {
		asSource = "env AGM_SESSION"
	}
	if err := run(*as, flag.Arg(0), flag.Args()[1:]); err != nil {
		var code exitCode
		if errors.As(err, &code) {
			os.Exit(int(code))
		}
		os.Exit(reportError(err, os.Stderr))
	}
}

func run(as, cmd string, args []string) error {
	jsonOut = nil // set by the command's -json flag
	rpcDeadline = time.Time{}
	switch cmd {
	case "help":
		return cmdHelp(args)
	case "daemon":
		return cmdDaemon(args)
	case "install", "refresh", "uninstall", "status":
		return manage(cmd, args)

	case "restart":
		return restart()

	case "studio":
		return studioCommand(args)

	case "version":
		return printlnOut(buildVersion())

	case "spawn":
		return spawn(as, args)

	case "role":
		return roleCommand(as, args)
	case "task":
		return taskCommand(as, args)
	case "report-to":
		return reportToCommand(as, args)

	case "watch":
		return watchCommand(args)

	case "hook":
		return cmdHook(args)
	case "link":
		return cmdLink(args)
	case "list":
		return cmdList(cmd, args)
	case "whoami":
		return cmdWhoami(as, args)
	case "inspect":
		return cmdInspect(args)
	case "hello":
		return cmdHello(cmd, as, args)
	case "send", "ask", "reply", "send-file", "ask-file", "reply-file":
		return cmdSend(cmd, as, args)
	case "wait":
		return cmdWait(as, args)
	case "history":
		return cmdHistory(cmd, as, args)
	case "track", "seen":
		return cmdTrack(cmd, as, args)
	case "show":
		return cmdShow(as, args)
	case "ack":
		return cmdAck(as, args)
	case "inbox":
		return cmdInbox(cmd, as, args)
	}
	flag.Usage()
	return usageErr("unknown command %q", cmd)
}

func cmdHelp(args []string) error {
	if len(args) != 0 {
		return usageErr("agm help takes no arguments; run agm help for commands and workflows")
	}
	return writeOut(func(w io.Writer) error { _, err := io.WriteString(w, usage); return err })
}

func cmdDaemon(args []string) error {
	auto := len(args) == 1 && args[0] == "-auto"
	if len(args) > 0 && !auto {
		return usageErr("daemon [-auto]")
	}
	return daemonMode(auto)
}

func cmdHook(args []string) error {
	if len(args) < 1 {
		return usageErr("hook <harness> [--wait]")
	}
	return hook(args[0], args[1:], os.Stdin, os.Stdout, os.Stderr)
}

func cmdLink(args []string) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	name := fs.String("name", "", "session prefix for the linked host (default DEST when it fits)")
	remoteSocket := fs.String("remote-socket", linkRemoteSock, "remote socket path (relative to the remote home)")
	bridge := fs.Bool("bridge", false, "also mirror sessions between the two daemons")
	localName := fs.String("local-name", "", "prefix for this host's sessions on DEST (default: the short hostname)")
	remoteAgm := fs.String("remote-agm", "agm", "the agm binary on DEST (with -bridge)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErr("link [-name NAME] [-remote-socket PATH] [-bridge [-local-name LOCAL] [-remote-agm PATH]] DEST")
	}
	return link(fs.Arg(0), *name, *remoteSocket, linkOpts{bridge: *bridge, localName: *localName, remoteAgm: *remoteAgm})
}

func cmdList(cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	asJSON := jsonFlag(fs)
	activity := fs.String("state", "", "activity: idle, busy, waiting, error, unknown")
	metrics := fs.Bool("metrics", false, "show last-request TPS, TTFT, context usage and metric age")
	tree := fs.Bool("tree", false, "print the reporting tree (reports_to, else the spawning parent) instead of the table")
	role := fs.String("role", "", "only sessions whose role name is this (case-insensitive)")
	byHarness := fs.String("harness", "", "only sessions of this harness (case-insensitive)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usageErr("%s takes no arguments, got %q (flags go before arguments)", cmd, fs.Args())
	}
	if *tree && *metrics {
		return usageErr("list -tree cannot be combined with -metrics")
	}
	if *activity != "" && !broker.ValidActivity(*activity) {
		return usageErr("invalid -state %q: idle, busy, waiting, error, unknown", *activity)
	}
	rpcDeadline = time.Now().Add(10 * time.Second)
	c, err := dial()
	if err != nil {
		return err
	}
	defer c.nc.Close()
	if *activity != "" || *metrics {
		if err := c.needCoordination(); err != nil {
			return err
		}
	}
	var list []broker.SessionInfo
	if err := c.call(broker.Request{Op: "list"}, &list); err != nil {
		return err
	}
	if *activity != "" {
		list = slices.DeleteFunc(list, func(s broker.SessionInfo) bool { return cmp(s.Activity, "unknown") != *activity })
	}
	if *role != "" || *byHarness != "" {
		list = slices.DeleteFunc(list, func(s broker.SessionInfo) bool {
			return (*role != "" && (s.Role == nil || !strings.EqualFold(s.Role.Name, *role))) || (*byHarness != "" && !strings.EqualFold(s.Harness, *byHarness))
		})
	}
	if len(list) == 0 && (*activity != "" || *role != "" || *byHarness != "") {
		return writeOut(func(w io.Writer) error {
			_, err := fmt.Fprintln(w, "no sessions match the filter")
			return err
		})
	}
	if *asJSON {
		return encodeOut(list)
	}
	if *tree {
		return writeOut(func(w io.Writer) error { printTree(w, os.Stderr, list); return nil })
	}
	return writeOut(func(w io.Writer) error { printList(w, os.Stderr, list, *metrics); return nil })
}

func cmdWhoami(as string, args []string) error {
	fs := flag.NewFlagSet("whoami", flag.ContinueOnError)
	// Read-only: no hello, so nothing is registered or refreshed.
	asJSON := jsonFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usageErr("whoami [-json]")
	}
	c, err := dial()
	if err != nil {
		return err
	}
	defer c.nc.Close()
	id, source, _, err := c.identify(as)
	if err != nil {
		return err
	}
	var list []broker.SessionInfo
	if err := c.call(broker.Request{Op: "list"}, &list); err != nil {
		return err
	}
	who := whoami{ID: id, Source: source}
	for i := range list {
		if list[i].ID == id {
			who.Registered, who.Session = true, &list[i]
		}
	}
	if *asJSON {
		return encodeOut(who)
	}
	return writeOut(func(w io.Writer) error { printWhoami(w, who, list); return nil })
}

// cmdInspect is inspect: the session a message to the target would reach, in full.
func cmdInspect(args []string) error {
	const cmd = "inspect"
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	asJSON := jsonFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErr("%s [-json] <target>", cmd)
	}
	rpcDeadline = time.Now().Add(10 * time.Second)
	c, err := dial()
	if err != nil {
		return err
	}
	defer c.nc.Close()
	if err := c.needProtocol(cmd); err != nil {
		return err
	}
	if err := c.needCoordination(); err != nil {
		return err
	}
	var info broker.SessionInfo
	if err := c.call(broker.Request{Op: "resolve", SendReq: broker.SendReq{To: fs.Arg(0)}}, &info); err != nil {
		return err
	}
	mode := delivery[info.Harness]
	if strings.Contains(info.ID, "/") {
		mode = "linked identity; final host delivery is not observed here"
	}
	if *asJSON {
		return encodeOut(struct {
			broker.SessionInfo
			DeliveryHint string `json:"delivery_hint,omitempty"`
		}{info, mode})
	}
	return writeOut(func(w io.Writer) error {
		printSession(w, info)
		if mode != "" {
			fmt.Fprintf(w, "delivery %s (harness behavior, not a receipt)\n", mode)
		}
		return nil
	})
}

func cmdHello(cmd, as string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	name := fs.String("name", os.Getenv("AGM_NAME"), "display name (default $AGM_NAME)")
	harness := fs.String("harness", "", "harness (pi, omp, opencode, claude, ...)")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usageErr("%s takes no arguments, got %q (flags go before arguments)", cmd, fs.Args())
	}
	cwd, _ := os.Getwd()
	c, err := session(as, broker.SessionInfo{Name: *name, Harness: *harness, Cwd: cwd})
	if err == nil {
		c.nc.Close()
	}
	return err
}

// cmdSend is send, ask and reply, each also as -file.
func cmdSend(cmd, as string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	// *-file verbs read a file (or stdin) into the body: separate verbs so harness
	// allowlists can pre-approve plain messaging without granting file reads.
	verb, fromFile := strings.CutSuffix(cmd, "-file")
	timeout := 120 * time.Second
	noWait := new(bool)
	if verb == "ask" {
		fs.DurationVar(&timeout, "timeout", timeout, "ask timeout")
		noWait = fs.Bool("no-wait", false, "print the question id and return; get the answer later with `wait -reply-to ID`")
	}
	refs := refFlag(fs)
	receipt := fs.Bool("receipt", false, "compact broker acceptance receipt, not a read/completion receipt")
	var requestKey string
	fs.Func("key", "sender-scoped retry key; reuse only for the identical message", func(value string) error {
		if value == "" {
			return errors.New("must not be empty")
		}
		requestKey = value
		return nil
	})
	asJSON := jsonFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if timeout <= 0 {
		return usageErr("-timeout must be positive, got %s", timeout)
	}
	if verb == "ask" && !*noWait && (requestKey != "" || *receipt) {
		return usageErr("-key and -receipt require -no-wait for asks; use wait -reply-to ID separately")
	}
	target := "<to>"
	if verb == "reply" {
		target = "<msg-id>"
	}
	var text string
	var atts []broker.Attachment
	var err error
	if fromFile {
		if fs.NArg() != 2 {
			return usageErr("%s [-json] [-ref PATH]... %s <path|-> (flags go before %s)", cmd, target, target)
		}
		text, atts, err = messageBody(nil, fs.Arg(1), *refs, os.Stdin)
	} else {
		if fs.NArg() < 1 {
			return usageErr("%s [-json] [-ref PATH]... %s [text...]", cmd, target)
		}
		if err := trailingFlag(cmd, fs, args); err != nil {
			return err
		}
		text, atts, err = messageBody(fs.Args()[1:], "", *refs, os.Stdin)
	}
	if err != nil {
		return coded(codeInput, err)
	}
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	req := broker.SendReq{Text: text, Attachments: atts, ExpectsReply: verb == "ask", NoWait: *noWait, RequestKey: requestKey}
	if verb == "reply" {
		req.ReplyTo = fs.Arg(0)
	} else {
		req.To = fs.Arg(0)
	}
	if len(atts) > 0 || req.NoWait {
		if err := c.needProtocol("-ref / -no-wait"); err != nil {
			return err
		}
	}
	if requestKey != "" {
		if err := c.needIdempotency(); err != nil {
			return err
		}
	}
	var m broker.Message
	if verb != "reply" {
		noteMail(c, fs.Arg(0))
	}
	if err := c.call(broker.Request{Op: "send", SendReq: req}, &m); err != nil {
		return err
	}
	if verb != "ask" || *noWait {
		var err error
		switch {
		case *receipt:
			err = printSendReceipt(m, requestKey, *asJSON)
		case *asJSON:
			err = encodeOut(m)
		default:
			err = printlnOut(m.ID)
		}
		if err != nil { // the message is queued: do not resend
			return coded(codeOutput, fmt.Errorf("message %s was sent, but printing the result failed: %w", m.ID, err))
		}
		return nil
	}
	if isTTY(os.Stderr) && !*asJSON {
		fmt.Fprintf(os.Stderr, "asked %s (message %s); waiting up to %s for the reply...\n", fs.Arg(0), m.ID, timeout)
	}
	reply, err := c.waitReply(m.ID, timeout)
	if err != nil {
		return err
	}
	return printReply(reply, *asJSON)
}

func cmdWait(as string, args []string) error {
	fs := flag.NewFlagSet("wait", flag.ContinueOnError)
	qid := fs.String("reply-to", "", "id of a question you sent (ask -no-wait)")
	until := fs.String("until", "", "block until TARGET reports this state: idle, busy, waiting, unknown, offline, or done (its linked task)")
	timeout := fs.Duration("timeout", 120*time.Second, "how long to wait")
	asJSON := jsonFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if *until != "" {
		if *qid != "" || fs.NArg() != 1 {
			return usageErr("wait [-json] [-timeout 120s] -until idle|busy|waiting|unknown|offline|done <target>")
		}
		return waitUntil(*until, fs.Arg(0), *timeout, *asJSON)
	}
	if *qid == "" || fs.NArg() != 0 {
		return usageErr("wait [-json] [-timeout 120s] -reply-to <question-id>")
	}
	if *timeout <= 0 {
		return usageErr("-timeout must be positive, got %s", *timeout)
	}
	deadline := time.Now().Add(*timeout) // one budget: identity, hello, lookup and the wait
	rpcDeadline = deadline
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	// The daemon returns an existing reply, or registers this connection and pushes
	// the reply when it arrives. Nothing is acked or removed from the mailbox.
	if err := c.needProtocol("wait"); err != nil {
		return err
	}
	var reply *broker.Message
	if err := c.call(broker.Request{Op: "wait", IDs: []string{*qid}}, &reply); err != nil {
		return err
	}
	if reply == nil {
		if isTTY(os.Stderr) && !*asJSON {
			fmt.Fprintf(os.Stderr, "waiting up to %s for a reply to %s...\n", *timeout, *qid)
		}
		if reply, err = c.waitReplyUntil(*qid, deadline, *timeout); err != nil {
			return err
		}
	}
	return printReply(reply, *asJSON)
}

func cmdHistory(cmd, as string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	n := fs.Int("n", 20, "number of messages (max 200)")
	with := fs.String("with", "", "only messages between you and this peer")
	thread := fs.String("thread", "", "only the reply thread of this message")
	asJSON := jsonFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usageErr("%s takes no arguments, got %q (flags go before arguments)", cmd, fs.Args())
	}
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	if err := c.needProtocol("history"); err != nil {
		return err
	}
	var h []broker.Summary
	if err := c.call(broker.Request{Op: "history", Limit: *n, With: *with, Thread: *thread}, &h); err != nil {
		return err
	}
	if *asJSON {
		if h == nil {
			h = []broker.Summary{}
		}
		return encodeOut(h)
	}
	return writeOut(func(w io.Writer) error { printHistory(w, os.Stderr, h); return nil })
}

// cmdTrack is track and seen, which differ only in the operation sent.
func cmdTrack(cmd, as string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	asJSON := jsonFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 || !isMsgID(fs.Arg(0)) {
		return usageErr("%s [-json] <full-message-id>; find the id with agm history", cmd)
	}
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	if err := c.needProtocol(cmd); err != nil {
		return err
	}
	if c.deliveryTracking < 1 {
		return coded(codeOutdated, errors.New("the daemon lacks delivery tracking; upgrade and restart it"))
	}
	var r broker.MessageStatus
	if err := c.call(broker.Request{Op: cmd, IDs: []string{fs.Arg(0)}}, &r); err != nil {
		return err
	}
	if *asJSON {
		return encodeOut(r)
	}
	return writeOut(func(w io.Writer) error {
		seen := "not confirmed"
		if r.SeenAt != nil {
			seen = r.SeenAt.Format(time.RFC3339)
		}
		fmt.Fprintf(w, "%s  %s → %s\nqueued: %t   delivery: %s\nseen: %s   reply: %s\n", peer(r.ID), peer(r.From), peer(r.To), r.Queued, peer(r.Delivery), seen, cmp(peer(r.ReplyID), "none retained"))
		return nil
	})
}

func cmdShow(as string, args []string) error {
	fs := flag.NewFlagSet("show", flag.ContinueOnError)
	asJSON := jsonFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usageErr("show [-json] <msg-id>")
	}
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	if err := c.needProtocol("show"); err != nil {
		return err
	}
	var m broker.Message
	if err := c.call(broker.Request{Op: "show", IDs: []string{fs.Arg(0)}}, &m); err != nil {
		return err
	}
	if *asJSON {
		return encodeOut(m)
	}
	return writeOut(func(w io.Writer) error { printMessage(w, &m); return nil })
}

func cmdAck(as string, args []string) error {
	fs := flag.NewFlagSet("ack", flag.ContinueOnError)
	asJSON := jsonFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		return usageErr("ack [-json] <msg-id>...")
	}
	var ids []string
	for _, id := range fs.Args() {
		if !isMsgID(id) {
			return usageErr("ack needs full 16-character message ids, got %q", id)
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	if err := c.needProtocol("ack receipts"); err != nil {
		return err
	}
	acked := []string{}
	if err := c.call(broker.Request{Op: "ack", IDs: ids}, &acked); err != nil {
		return err
	}
	res := ackResult{Acked: acked, NotQueued: []string{}}
	for _, id := range ids {
		if !slices.Contains(acked, id) {
			res.NotQueued = append(res.NotQueued, id)
		}
	}
	if *asJSON {
		return encodeOut(res)
	}
	for _, id := range res.NotQueued {
		fmt.Fprintf(os.Stderr, "not queued: %s\n", id)
	}
	return writeOut(func(w io.Writer) error {
		for _, id := range res.Acked {
			if _, err := fmt.Fprintln(w, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func cmdInbox(cmd, as string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	ack := fs.Bool("ack", false, "acknowledge (remove) shown messages")
	asJSON := jsonFlag(fs)
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usageErr("%s takes no arguments, got %q (flags go before arguments)", cmd, fs.Args())
	}
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	var msgs []*broker.Message
	if err := c.call(broker.Request{Op: "inbox"}, &msgs); err != nil {
		return err
	}
	if *asJSON {
		if msgs == nil {
			msgs = []*broker.Message{}
		}
		err = encodeOut(msgs)
	} else {
		err = writeOut(func(w io.Writer) error { printInbox(w, os.Stderr, msgs); return nil })
	}
	if err != nil || !*ack || len(msgs) == 0 {
		return err // not acked unless the messages were really written
	}
	ids := make([]string, len(msgs))
	for i, m := range msgs {
		ids[i] = m.ID
	}
	return c.call(broker.Request{Op: "ack", IDs: ids}, nil)
}

// printReply prints a reply like `ask`: the text on stdout and attachments on stderr,
// or the complete message with -json.
func printReply(reply *broker.Message, asJSON bool) error {
	if asJSON {
		return encodeOut(reply) // complete message, refs included
	}
	if err := printlnOut(peer(reply.Text)); err != nil { // stdout: the reply text only (script contract)
		return err
	}
	replyExtras(os.Stderr, reply)
	return nil
}

// version is set by release builds (-ldflags "-X main.version=...").
var version = "dev"

func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && version == "dev" && bi.Main.Version != "(devel)" && bi.Main.Version != "" {
		return bi.Main.Version // go install ...@vX.Y.Z
	}
	return version
}

func cmp(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func stateDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		log.Fatal(err)
	}
	return filepath.Join(home, ".agent-mesh")
}

func socketPath() string {
	if p := os.Getenv("AGM_SOCKET"); p != "" {
		return p
	}
	return filepath.Join(stateDir(), "mesh.sock")
}

// An automatic daemon (agm daemon -auto) exits once the mesh has been idle for
// idleGrace, checked every sweepEvery. The manual daemon never exits on its own.
// Experimental.
var (
	idleGrace  = 2 * time.Minute
	sweepEvery = 30 * time.Second
)

func daemon() error { return daemonMode(false) }

func daemonMode(auto bool) error {
	grace, every := idleGrace, sweepEvery
	sock := socketPath()
	spool := filepath.Join(filepath.Dir(sock), "spool.json")
	ln, err := broker.ListenDaemon(sock, spool)
	if err != nil {
		return err
	}
	// Close, not os.Remove: the listener unlinks its socket while the socket lock is still
	// held (a raw remove here would run after the locks are free, on a successor's socket),
	// and it frees the listener and both locks when the spool does not load.
	defer ln.Close()
	b, err := broker.New(broker.DefaultLimits(), spool)
	if err != nil {
		return fmt.Errorf("load spool: %w", err)
	}
	if gone := b.Sweep(); len(gone) > 0 { // apply elapsed TTLs before the first client can rebind
		log.Printf("gc at startup: removed %v", gone)
	}
	w := &waker{b: b, inflight: map[string]bool{}, nudged: map[string]string{}}
	b.Waker = w.schedule
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	exe, _ := binPath()
	self, _ := os.Stat(exe)
	// A private/test mesh must never update the user's shared harness configuration.
	if home, err := os.UserHomeDir(); err == nil && sock == filepath.Join(home, ".agent-mesh", "mesh.sock") {
		if err := manage("refresh", nil); err != nil {
			log.Printf("adapter refresh: %v", err)
		}
	}
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				// Upgraded (file replaced) or uninstalled: exit; the next client starts the
				// new binary. Queued mail is in the spool.
				if now, err := os.Stat(exe); self != nil && (err != nil || !os.SameFile(self, now) || !now.ModTime().Equal(self.ModTime())) {
					log.Printf("binary %s changed, exiting", exe)
					stop()
					return
				}
				if gone := b.Sweep(); len(gone) > 0 {
					log.Printf("gc: removed %v", gone)
				}
				b.StudioPing() // liveness and queue changes no request reported
				w.prune()
				if auto {
					// The broker checks under its own lock that the grace is over since
					// the last handler or delivery ended, and that no wake is in flight.
					drained, err := b.DrainIfIdle(time.Now(), grace, w)
					if err != nil {
						log.Printf("idle exit: state not saved, staying up: %v", err)
					} else if drained {
						log.Print("idle, exiting")
						stop()
						return
					}
				}
				for _, info := range b.Pending() {
					w.schedule(info) // counted before its goroutine exists
				}
			}
		}
	}()
	log.Printf("agm daemon listening on %s", sock)
	go func() {
		select {
		case <-b.Quit():
			log.Printf("shutdown requested")
			stop()
		case <-ctx.Done():
		}
	}()
	return broker.Serve(ctx, ln, b)
}

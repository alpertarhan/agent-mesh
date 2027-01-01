package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

var version = "dev"

const usage = `agm [-as session] command
  install [harness...] | uninstall [harness...]
  send name text | ask [--async] name text | reply id text
  inbox [--wait] | list [--all] [--pending] [--cwd] | whoami | rename (name|--auto)
  daemon | version
`

func main() {
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	as := flag.String("as", "", "session id")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()
	if *showVersion {
		if _, err := fmt.Fprintln(os.Stdout, version); err != nil {
			os.Exit(1)
		}
		return
	}
	args := flag.Args()
	if len(args) > 0 && args[0] == "hook" {
		signal.Ignore(syscall.SIGPIPE)
		os.Exit(runHook(args[1:]))
	}
	if err := runCLI(*as, args, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "agm:", err)
		os.Exit(1)
	}
}

func runCLI(as string, args []string, out io.Writer) error {
	if len(args) == 0 {
		_, err := io.WriteString(out, usage)
		return err
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "install", "uninstall":
		return manage(args, cmd == "install", out)
	case "version":
		return writeText(out, version+"\n")
	case "daemon":
		if len(args) != 0 {
			return errors.New("usage: agm daemon")
		}
		d, err := mesh.Start(socketPath(), filepath.Dir(socketPath()))
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		defer context.AfterFunc(ctx, func() { _ = d.Close() })()
		return d.Wait()
	}
	var params map[string]any
	var all, pending, async, showCwd bool
	switch cmd {
	case "list":
		for _, arg := range args {
			switch {
			case arg == "--all" && !all:
				all = true
			case arg == "--pending" && !pending:
				pending = true
			case arg == "--cwd" && !showCwd:
				showCwd = true
			default:
				return errors.New("usage: agm list [--all] [--pending] [--cwd]")
			}
		}
	case "inbox":
		if len(args) > 1 || len(args) == 1 && args[0] != "--wait" {
			return errors.New("usage: agm inbox [--wait]")
		}
	case "whoami":
		if len(args) != 0 {
			return errors.New("usage: agm whoami")
		}
	case "rename":
		if len(args) == 1 && args[0] == "--auto" {
			params = map[string]any{"auto": true}
			break
		}
		if len(args) != 1 || strings.HasPrefix(args[0], "-") || strings.TrimSpace(args[0]) == "" || !utf8.ValidString(args[0]) {
			return errors.New("usage: agm rename (name|--auto)")
		}
		params = map[string]any{"name": args[0]}
	case "send", "ask", "reply":
		if cmd == "ask" && len(args) > 0 && args[0] == "--async" {
			async = true
			args = args[1:]
		}
		n := 1
		if cmd == "reply" && len(args) >= 3 && !mesh.ValidReplyID(args[0]) {
			n = 2 // older adapters include the sender name before the ID
		}
		if slices.ContainsFunc(args[:min(n, len(args))], func(s string) bool { return strings.HasPrefix(s, "-") }) {
			return errors.New("flags go before the command")
		}
		if len(args) <= n || n == 2 && args[1] == "" {
			return errors.New("missing recipient, reply id or message; run agm -help")
		}
		if cmd == "reply" && !mesh.ValidReplyID(args[n-1]) {
			return errors.New("reply IDs must be 32 lowercase hex digits; for older mail, verify the sender's current name and use send")
		}
		body := strings.Join(args[n:], " ")
		if strings.TrimSpace(body) == "" {
			return errors.New("message text must not be blank")
		}
		if !utf8.ValidString(body) {
			return errors.New("message must be valid UTF-8")
		}
		params = map[string]any{"body": body, "ask": cmd == "ask"}
		if cmd == "reply" {
			params["reply_to"] = args[n-1]
		} else {
			params["to"] = args[0]
		}
	default:
		return fmt.Errorf("unknown command %q; run agm -help", cmd)
	}
	c, err := dialMesh(time.Now().Add(2 * time.Second))
	if err != nil {
		return err
	}
	defer c.Close()
	if cmd == "list" {
		var r struct {
			Agents []struct {
				Name, Harness, State, Cwd string
				Pending                   *int
			}
		}
		if err := c.call("list", nil, &r); err != nil {
			return err
		}
		offline := 0
		for _, a := range r.Agents {
			if a.State == "offline" && !all {
				offline++
				continue
			}
			cols := []any{a.Name, a.Harness, a.State}
			if pending {
				if a.Pending == nil {
					return errors.New("the running daemon does not report pending counts")
				}
				cols = append(cols, *a.Pending)
			}
			if showCwd && a.Cwd != "" {
				cols = append(cols, listCwd(a.Cwd))
			}
			_, err = fmt.Fprintln(out, cols...)
			if err != nil {
				return err
			}
		}
		if offline > 0 {
			return writeText(out, fmt.Sprintf("%d offline (agm list --all)\n", offline))
		}
		return nil
	}
	var me identity
	if err := c.call("hello", login(as), &me); err != nil {
		return err
	}
	if cmd == "rename" {
		if err := c.call("rename", params, &me); err != nil {
			return err
		}
	}
	if cmd == "whoami" || cmd == "rename" {
		return writeText(out, me.Name+"\n")
	}
	if cmd == "inbox" && len(args) == 1 {
		lock, err := waitLock(me.Session)
		if err != nil {
			return err
		}
		defer lock.Close()
		c.session = me.Session
		return waitCLI(c, time.Hour, out)
	}
	if cmd == "inbox" {
		return readCLI(c, inboxParams{}, out)
	}
	var sent struct{ ID string }
	if err := c.call("send", params, &sent); err != nil {
		return err
	}
	if cmd != "ask" || async {
		return writeText(out, sent.ID+"\n")
	}
	// Claude Bash can kill the command at 120 s; leave time to print the result.
	return readCLI(c, inboxParams{ReplyTo: sent.ID, WaitMS: 97_500}, out)
}

func readCLI(c *meshClient, params inboxParams, out io.Writer) (err error) {
	var waitUntil time.Time
	if params.ReplyTo != "" {
		defer func() {
			if err != nil {
				err = fmt.Errorf("question %s was sent; do not send it again: %w", params.ReplyTo, err)
			}
		}()
		waitUntil = time.Now().Add(time.Duration(params.WaitMS) * time.Millisecond)
		if err := c.SetDeadline(waitUntil.Add(500 * time.Millisecond)); err != nil {
			return err
		}
	}
	var r inboxResult
	err = c.call("inbox", params, &r)
	if params.ReplyTo != "" && len(r.Messages) == 0 {
		if !time.Now().Before(waitUntil) && (err == nil || errors.Is(err, os.ErrDeadlineExceeded)) {
			return writeText(out, "The reply to "+params.ReplyTo+" will arrive as a message.\n")
		}
		if err == nil {
			return errors.New("reply wait ended before its deadline")
		}
	}
	if err != nil {
		return err
	}
	return printBatch(c, r, out, false)
}

var (
	waitBackoff         = 50 * time.Millisecond
	waitBackoffMax      = 2 * time.Second
	waitMaxRetries      = 6
	waitHealthyDuration = time.Second
)

const waitOfflineNotice = "agm: stopped waiting: this session is offline; do not start inbox --wait again.\n"

// waitCLI returns only with mail or once the session is offline: the harnesses that run it
// in the background wake the agent whenever it exits.
func waitCLI(c *meshClient, wait time.Duration, out io.Writer) error {
	var earlyEmpty, reconnectAttempts int
	earlyBackoff, reconnectBackoff := waitBackoff, waitBackoff
	reconnect := func(cause error) (done bool, err error) {
		if c.session == "" {
			return true, cause
		}
		if err := reconnectWait(c, &reconnectAttempts, &reconnectBackoff, cause); err != nil {
			if isRPCError(err, 2) {
				return true, writeText(out, waitOfflineNotice)
			}
			return true, err
		}
		earlyEmpty, earlyBackoff = 0, waitBackoff
		return false, nil
	}
	for {
		start := time.Now()
		until := start.Add(wait)
		if err := c.SetDeadline(until.Add(30 * time.Second)); err != nil {
			if done, err := reconnect(err); done {
				return err
			}
			continue
		}
		var r inboxResult
		if err := c.call("inbox", inboxParams{WaitMS: int(wait.Milliseconds())}, &r); err != nil {
			if isRPCError(err, 2) {
				return writeText(out, waitOfflineNotice)
			}
			var me *meshError
			if errors.As(err, &me) {
				return err
			}
			if time.Since(start) >= waitHealthyDuration {
				reconnectAttempts, reconnectBackoff = 0, waitBackoff
			}
			if done, err := reconnect(err); done {
				return err
			}
			continue
		}
		if len(r.Messages) > 0 {
			return printBatch(c, r, out, true)
		}
		if r.Offline {
			return writeText(out, waitOfflineNotice)
		}
		now := time.Now()
		if !now.Before(until) || now.Sub(start) >= waitHealthyDuration {
			earlyEmpty, earlyBackoff = 0, waitBackoff
			reconnectAttempts, reconnectBackoff = 0, waitBackoff
			if now.Before(until) {
				time.Sleep(min(waitBackoff, wait))
			}
			continue
		}
		earlyEmpty++
		if earlyEmpty >= waitMaxRetries {
			return writeText(out, waitOfflineNotice)
		}
		time.Sleep(min(earlyBackoff, wait))
		earlyBackoff = min(earlyBackoff*2, waitBackoffMax)
	}
}

func reconnectWait(c *meshClient, attempts *int, backoff *time.Duration, cause error) error {
	if cause == nil {
		cause = io.EOF
	}
	if c.session == "" {
		return cause
	}
	lastErr := cause
	for *attempts < waitMaxRetries {
		*attempts++
		time.Sleep(*backoff)
		*backoff = min(*backoff*2, waitBackoffMax)
		n, err := dialMesh(time.Now().Add(2 * time.Second))
		if err == nil {
			err = n.call("hello", helloParams{Protocol: 3, Session: c.session}, new(identity))
			if err == nil {
				_ = c.Close()
				c.Conn, c.input, c.id, c.deadline = n.Conn, n.input, n.id, n.deadline
				return nil
			}
			_ = n.Close()
			var me *meshError
			if errors.As(err, &me) {
				return err
			}
		}
		lastErr = err
	}
	return lastErr
}

func printBatch(c *meshClient, r inboxResult, out io.Writer, wait bool) error {
	bin, _ := os.Executable()
	text, ids := batchText(r, "", 0, bin)
	if wait { // the instruction comes with every wake, after the intro is long compacted away
		text += waitHint(agmCommand(bin))
	}
	if err := writeText(out, text); err != nil {
		return err
	}
	// Small messages can fit in one inbox response but exceed the daemon's 64 KiB request limit.
	for chunk := range slices.Chunk(ids, 1024) {
		if err := c.call("ack", ackParams{IDs: chunk}, nil); err != nil {
			return err
		}
	}
	return nil
}

func listCwd(s string) string {
	if strings.ContainsFunc(s, func(r rune) bool {
		return unicode.Is(unicode.Cf, r) || unicode.In(r, unicode.Zl, unicode.Zp)
	}) {
		return strconv.Quote(s)
	}
	return s
}

func writeText(out io.Writer, s string) error {
	_, err := io.WriteString(out, s)
	return err
}

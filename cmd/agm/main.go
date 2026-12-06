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
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

var version = "dev"

const usage = `agm [-as session] command
  install [harness...] | uninstall [harness...]
  send name text | ask name text | reply name id text
  inbox | list | whoami
  daemon | version
`

func main() {
	flag.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	as := flag.String("as", "", "session id")
	flag.Parse()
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
		return errors.New("run agm -help for usage")
	}
	cmd, args := args[0], args[1:]
	switch cmd {
	case "install", "uninstall":
		return manage(args, cmd == "install")
	case "help":
		return writeText(out, usage)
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
	var send map[string]any
	switch cmd {
	case "inbox", "whoami", "list":
		if len(args) != 0 {
			return fmt.Errorf("usage: agm %s", cmd)
		}
	case "send", "ask", "reply":
		n := 1
		if cmd == "reply" {
			n = 2
		}
		if len(args) <= n {
			return errors.New("missing recipient, reply id or message; run agm -help")
		}
		body := strings.Join(args[n:], " ")
		if !utf8.ValidString(body) {
			return errors.New("message must be valid UTF-8")
		}
		send = map[string]any{"to": args[0], "body": body, "ask": cmd == "ask"}
		if n == 2 {
			send["reply_to"] = args[1]
		}
	default:
		return fmt.Errorf("unknown command %q; run agm -help", cmd)
	}
	deadline := time.Now().Add(2 * time.Second)
	c, err := dialMesh(deadline, startMesh)
	if err != nil {
		return err
	}
	defer c.Close()
	if cmd == "list" {
		var r struct {
			Agents []struct{ Name, Harness, State string }
		}
		if err := c.call("list", nil, &r); err != nil {
			return err
		}
		for _, a := range r.Agents {
			if _, err := fmt.Fprintln(out, a.Name, a.Harness, a.State); err != nil {
				return err
			}
		}
		return nil
	}
	var me identity
	if err := c.call("hello", login(as), &me); err != nil {
		return err
	}
	switch cmd {
	case "whoami":
		return writeText(out, me.Name+"\n")
	case "inbox":
		return readCLI(c, inboxParams{}, out)
	}
	var sent struct{ ID string }
	if err := c.call("send", send, &sent); err != nil {
		return err
	}
	if cmd != "ask" {
		return writeText(out, sent.ID+"\n")
	}
	// Claude Bash can kill the command at 120 s; leave time to print the result.
	return readCLI(c, inboxParams{ReplyTo: sent.ID, WaitMS: 97_500}, out)
}

func readCLI(c *meshClient, params inboxParams, out io.Writer) error {
	if params.WaitMS > 0 {
		if err := c.SetDeadline(time.Now().Add(time.Duration(params.WaitMS+500) * time.Millisecond)); err != nil {
			return err
		}
	}
	var r inboxResult
	err := c.call("inbox", params, &r)
	if params.ReplyTo != "" && (err != nil || len(r.Messages) == 0) {
		return writeText(out, "The reply to "+params.ReplyTo+" will arrive as a message.\n")
	}
	if err != nil {
		return err
	}
	text, ids := batchText(r, "", 0)
	if err := writeText(out, text); err != nil {
		return err
	}
	if len(ids) > 0 {
		return c.call("ack", ackParams{IDs: ids}, nil)
	}
	return nil
}

func startMesh() error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	return detach(bin, "daemon")
}

func writeText(out io.Writer, s string) error {
	n, err := io.WriteString(out, s)
	if err == nil && n != len(s) {
		return io.ErrShortWrite
	}
	return err
}

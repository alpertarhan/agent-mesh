package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// mailArrival is when a harness that nothing wakes takes in its mail. Which harnesses those are is
// broker.MailMode's, so the two cannot disagree.
var mailArrival = map[string]string{
	"grok":  "only when it runs `agm inbox`",
	"droid": "at its next user prompt",
	"muse":  "at its next user prompt",
	"crush": "at its next tool call",
	"agy":   "before its next model call",
}

// mailNote is the line a sender gets after sending to a session that nothing will wake, or nothing. It is
// the harness's documented behaviour, not a receipt; crush and agy are nudged when they run in herdr.
func mailNote(s broker.SessionInfo) string {
	h := strings.ToLower(s.Harness)
	if strings.Contains(s.ID, "/") || broker.MailMode(h, s.Pane != "") != "prompt" && broker.MailMode(h, s.Pane != "") != "inbox" {
		return "" // woken by the daemon, unknown, or a linked identity this host does not deliver to
	}
	when, ok := mailArrival[h]
	if !ok {
		return ""
	}
	return fmt.Sprintf("note: %s (%s) takes in mail %s; nothing wakes it when idle", peerErr(name(s)), h, when)
}

// noteMail looks the recipient up before a message is sent and says on stderr when nothing will wake it, so a
// sender learns at once that its answer may wait for a person. Best effort: a lookup that fails is silent, and the
// send that follows reports the same problem in its own words.
func noteMail(c *client, to string) {
	var info broker.SessionInfo
	if err := c.call(broker.Request{Op: "resolve", SendReq: broker.SendReq{To: to}}, &info); err != nil {
		return
	}
	if note := mailNote(info); note != "" {
		fmt.Fprintln(os.Stderr, note)
	}
}

package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

func (c *client) needCoordination() error {
	if err := c.needProtocol("coordination"); err != nil {
		return err
	}
	if c.coordination < broker.CoordinationSupport {
		exe, _ := os.Executable()
		return coded(codeOutdated, fmt.Errorf("the running daemon lacks coordination support; restart it with this binary: %s restart", shellQuote(cmp(exe, "agm"))))
	}
	return nil
}

func (c *client) needTaskLifecycle() error {
	if err := c.needCoordination(); err != nil {
		return err
	}
	if c.taskLifecycle < broker.TaskLifecycleSupport {
		exe, _ := os.Executable()
		return coded(codeOutdated, fmt.Errorf("the running daemon lacks linked task states; restart it with this binary: %s restart", shellQuote(cmp(exe, "agm"))))
	}
	return nil
}

func (c *client) needRole() error {
	if err := c.needProtocol("session roles"); err != nil {
		return err
	}
	if c.roleSupport < broker.RoleSupport {
		exe, _ := os.Executable()
		return coded(codeOutdated, fmt.Errorf("the running daemon lacks session roles; restart it with this binary: %s restart", shellQuote(cmp(exe, "agm"))))
	}
	return nil
}

func (c *client) needReportTo() error {
	if err := c.needProtocol("agm report-to"); err != nil {
		return err
	}
	if c.reportTo < broker.ReportToSupport {
		exe, _ := os.Executable()
		return coded(codeOutdated, fmt.Errorf("the running daemon lacks agm report-to; restart it with this binary: %s restart", shellQuote(cmp(exe, "agm"))))
	}
	return nil
}

func roleCommand(as string, args []string) error {
	const usage = "role set [-json] NAME DESCRIPTION | role clear [-json]"
	if len(args) == 0 || (args[0] != "set" && args[0] != "clear") {
		return usageErr(usage)
	}
	fs := flag.NewFlagSet("role "+args[0], flag.ContinueOnError)
	asJSON := jsonFlag(fs)
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	role := &broker.RoleInfo{}
	clear := args[0] == "clear"
	if clear && fs.NArg() != 0 || !clear && fs.NArg() != 2 {
		return usageErr(usage)
	}
	if !clear {
		role.Name, role.Description = fs.Arg(0), fs.Arg(1)
		if strings.TrimSpace(role.Name) == "" || strings.TrimSpace(role.Description) == "" {
			return usageErr("role set requires a name and description")
		}
		if err := trailingFlag("role set", fs, args[1:]); err != nil {
			return err
		}
	}
	rpcDeadline = time.Now().Add(10 * time.Second)
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	if err := c.needRole(); err != nil {
		return err
	}
	if err := c.call(broker.Request{Op: "role", Role: role}, nil); err != nil {
		return err
	}
	if *asJSON {
		return encodeOut(map[string]any{"session": c.id, "updated": true, "cleared": clear})
	}
	if clear {
		return printlnOut("role cleared")
	}
	return printlnOut("role updated")
}

func reportToCommand(as string, args []string) error {
	const usage = "report-to [-of SESSION] [-json] <lead> | report-to [-of SESSION] -clear [-json]"
	fs := flag.NewFlagSet("report-to", flag.ContinueOnError)
	asJSON := jsonFlag(fs)
	clear := fs.Bool("clear", false, "report to no one")
	of := fs.String("of", "", "set it for this session (id, name or unique prefix) instead of the caller")
	if err := parse(fs, args); err != nil {
		return err
	}
	if *clear && fs.NArg() != 0 || !*clear && fs.NArg() != 1 {
		return usageErr(usage)
	}
	rpcDeadline = time.Now().Add(10 * time.Second)
	if *of != "" {
		// The subject resolves like the lead, so an agent can say who reports to whom by name.
		u, err := dial()
		if err != nil {
			return err
		}
		var who broker.SessionInfo
		err = u.call(broker.Request{Op: "resolve", SendReq: broker.SendReq{To: *of}}, &who)
		u.nc.Close()
		if err != nil {
			return err
		}
		as = who.ID
	}
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	if err := c.needReportTo(); err != nil {
		return err
	}
	// The lead resolves exactly as a send recipient does: id, name or unique prefix.
	var lead broker.SessionInfo
	if !*clear {
		if err := c.call(broker.Request{Op: "resolve", SendReq: broker.SendReq{To: fs.Arg(0)}}, &lead); err != nil {
			return err
		}
	}
	if err := c.call(broker.Request{Op: "report_to", Lead: lead.ID}, nil); err != nil {
		return err
	}
	var self broker.SessionInfo
	if err := c.call(broker.Request{Op: "resolve", SendReq: broker.SendReq{To: c.id}}, &self); err != nil {
		return err
	}
	if *asJSON {
		return encodeOut(map[string]any{"session": c.id, "reports_to": lead.ID, "cleared": *clear})
	}
	if *clear {
		return printlnOut(peer(self.Name) + " reports to no one")
	}
	return printlnOut(peer(self.Name) + " reports to " + peer(lead.Name))
}

func taskCommand(as string, args []string) error {
	if len(args) == 0 || (args[0] != "set" && args[0] != "clear") {
		return usageErr("task set [-json] [-request MSG] [-state STATE] [-scope PATH]... [-waiting-for TEXT] <summary...> | task clear [-json]")
	}
	fs := flag.NewFlagSet("task "+args[0], flag.ContinueOnError)
	asJSON := jsonFlag(fs)
	var scope refList
	var waiting, state, requestID string
	if args[0] == "set" {
		fs.Var(&scope, "scope", "declared working path (repeatable; does not read or lock files)")
		fs.StringVar(&waiting, "waiting-for", "", "blocker or peer/reply being awaited")
		fs.StringVar(&state, "state", "", "explicit task state: accepted, working, blocked, or done")
		fs.StringVar(&requestID, "request", "", "original received message id (retained on subsequent updates)")
	}
	if err := parse(fs, args[1:]); err != nil {
		return err
	}
	if state != "" && !broker.ValidTaskState(state) {
		return usageErr("task -state must be accepted, working, blocked, or done")
	}
	task := &broker.TaskInfo{State: state, RequestID: requestID}
	if args[0] == "clear" {
		if fs.NArg() != 0 {
			return usageErr("task clear [-json] takes no positional arguments")
		}
	} else {
		task.Summary, task.WaitingFor = strings.Join(fs.Args(), " "), waiting
		if strings.TrimSpace(task.Summary) == "" {
			return usageErr("task set needs a summary")
		}
		if err := trailingFlag("task set", fs, args[1:]); err != nil {
			return err
		}
		for _, p := range scope {
			abs, err := filepath.Abs(p)
			if err != nil {
				return coded(codeInput, fmt.Errorf("task scope: %w", err))
			}
			task.Scope = append(task.Scope, abs)
		}
	}
	rpcDeadline = time.Now().Add(10 * time.Second)
	c, err := session(as, broker.SessionInfo{})
	if err != nil {
		return err
	}
	defer c.nc.Close()
	if task.State != "" || task.RequestID != "" {
		if err := c.needTaskLifecycle(); err != nil {
			return err
		}
	} else if err := c.needCoordination(); err != nil {
		return err
	}
	if err := c.call(broker.Request{Op: "task", Task: task}, nil); err != nil {
		return err
	}
	if *asJSON {
		return encodeOut(map[string]any{"session": c.id, "updated": true, "cleared": args[0] == "clear"})
	}
	return printlnOut("task " + map[string]string{"set": "updated", "clear": "cleared"}[args[0]])
}

func metricColumns(p *broker.Presence) (tps, ttft, context, age string) {
	tps, ttft, context, age = "unknown", "unknown", "unknown", "-"
	if p == nil {
		return
	}
	if c := p.Context; c != nil && !p.Stale && c.Window > 0 {
		context = fmt.Sprintf("%.1f%%", 100*float64(c.Tokens)/float64(c.Window))
	}
	if m := p.Metrics; m != nil {
		approx := ""
		if m.TTFTSource == "observed" {
			approx = "~"
		}
		if m.TPS != nil {
			tps = fmt.Sprintf("%s%.1f", approx, *m.TPS)
		}
		if m.TTFTMS != nil {
			ttft = fmt.Sprintf("%s%.0fms", approx, *m.TTFTMS)
		}
		if elapsed := time.Since(m.ObservedAt); elapsed < 0 {
			age = "clock-skew"
		} else {
			age = elapsed.Round(time.Second).String()
		}
	}
	if p.Stale {
		age += " (stale)"
	}
	return
}

// printCoordination prints what a session declared and what its harness reported.
func printCoordination(w io.Writer, s broker.SessionInfo) {
	printDeclarations(w, s)
	printPresence(w, s)
}

// printDeclarations prints the role and the task a session set for itself.
func printDeclarations(w io.Writer, s broker.SessionInfo) {
	if r := s.Role; r != nil {
		fmt.Fprintf(w, "role     %s (self-declared)\n         %s\n", peer(r.Name), peer(r.Description))
	}
	if task := s.Task; task != nil {
		fmt.Fprintf(w, "task     %s\nupdated  %s\n", peer(task.Summary), task.UpdatedAt.Format(time.RFC3339))
		if task.State != "" {
			fmt.Fprintf(w, "task state %s (owner-declared)\nrequest  %s\n", peer(task.State), peer(task.RequestID))
		}
		for _, p := range task.Scope {
			fmt.Fprintf(w, "scope    %s\n", peer(p))
		}
		if task.WaitingFor != "" {
			fmt.Fprintf(w, "waiting  %s\n", peer(task.WaitingFor))
		}
	}
}

// printPresence prints what the harness reported. What it did not report is left out
// rather than printed as unknown: a reader should not pay for empty lines.
func printPresence(w io.Writer, s broker.SessionInfo) {
	if s.Activity != "" && s.Activity != "unknown" {
		fmt.Fprintf(w, "activity %s\n", peer(s.Activity))
	}
	p := s.Presence
	if p == nil {
		fmt.Fprintln(w, "presence unknown (adapter has not reported)")
		return
	}
	stale := ""
	if p.Stale {
		stale = " (stale)"
	}
	switch {
	case p.Provider != "" && p.Model != "":
		fmt.Fprintf(w, "model    %s / %s%s\n", peer(p.Provider), peer(p.Model), stale)
	case p.Model != "":
		fmt.Fprintf(w, "model    %s%s\n", peer(p.Model), stale)
	case p.Provider != "":
		fmt.Fprintf(w, "model    provider %s (model unknown)%s\n", peer(p.Provider), stale)
	}
	fmt.Fprintf(w, "observed %s\nsince    %s\nprogress %s\n", p.UpdatedAt.Format(time.RFC3339), p.StateSince.Format(time.RFC3339), p.ProgressAt.Format(time.RFC3339))
	if len(p.ActiveTools) > 0 {
		fmt.Fprintf(w, "tools    %s%s\n", peer(strings.Join(p.ActiveTools, ", ")), stale)
	}
	tps, ttft, context, age := metricColumns(p)
	if m := p.Metrics; m != nil {
		if m.TPS != nil {
			fmt.Fprintf(w, "last TPS %s tokens/s\n", tps)
		}
		if m.TTFTMS != nil {
			fmt.Fprintf(w, "last TTFT %s\n", ttft)
		}
		fmt.Fprintf(w, "metric age %s\n", age)
		if m.Provider != "" || m.Model != "" {
			by := ""
			if m.Provider != "" {
				by = peer(m.Provider) + " / "
			}
			fmt.Fprintf(w, "response %s%s (%s model)\n", by, peer(cmp(m.Model, "unknown")), peer(cmp(m.ModelSource, "unknown")))
		}
		fmt.Fprintf(w, "timing   %s TTFT; %.0fms request; %d output tokens\n", peer(m.TTFTSource), m.DurationMS, m.OutputTokens)
	}
	if context != "unknown" {
		fmt.Fprintf(w, "context  %s\n", context)
		if c := p.Context; c != nil {
			fmt.Fprintf(w, "tokens   %d / %d (context estimate)%s\n", c.Tokens, c.Window, stale)
		}
	}
}

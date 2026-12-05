package main

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

func manage(cmd string, args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if cmd == "refresh" && len(args) != 0 {
		return usageErr("refresh takes no arguments")
	}
	var asJSON *bool
	if cmd == "status" {
		fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
		asJSON = jsonFlag(fs)
		if err := parse(fs, args); err != nil {
			return err
		}
		args = fs.Args()
	}
	var targets []*integrations.Target
	for _, n := range args {
		t, err := integrations.Find(n)
		if err != nil {
			return coded(codeUsage, err)
		}
		targets = append(targets, t)
	}
	if len(targets) == 0 {
		if cmd == "uninstall" {
			return usageErr("uninstall <harness...>")
		}
		for i := range integrations.Targets {
			if t := &integrations.Targets[i]; cmd == "status" || cmd == "refresh" || t.Installed(home) {
				targets = append(targets, t)
			}
		}
	}
	bin, _ := binPath()

	if cmd == "status" {
		st := statusOf(home, bin, targets)
		if *asJSON {
			return encodeOut(st)
		}
		printStatus(st)
		return nil
	}
	var errs []error
	for _, t := range targets {
		switch cmd {
		case "uninstall":
			err = t.Uninstall(home)
		case "refresh":
			if t.Status(home, bin) != "outdated" {
				continue
			}
			if t.Path != "" {
				path := filepath.Join(home, t.Path)
				if st, e := os.Lstat(path); e == nil && st.Mode()&os.ModeSymlink != 0 {
					err = fmt.Errorf("refusing to replace symlink %s", path)
					break
				}
			}
			fallthrough
		case "install":
			err = t.Install(home, bin)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", t.Name, err))
			continue
		}
		if cmd == "refresh" {
			fmt.Printf("%-10s refreshed\n", t.Name)
		} else {
			fmt.Printf("%-10s %sed\n", t.Name, cmd)
		}
	}
	if cmd == "install" && daemonRunning() {
		if err := restart(); err != nil {
			errs = append(errs, fmt.Errorf("daemon restart: %w", err))
		} else {
			fmt.Println("daemon     restarted")
		}
	}
	return errors.Join(errs...)
}

func daemonRunning() bool {
	c, err := net.Dial("unix", socketPath())
	if err == nil {
		c.Close()
	}
	return err == nil
}

// Where each harness receives mail and learns that the mesh is installed.
var harnessStatus = map[string]struct{ delivery, told string }{
	"pi":           {"push while running (card, /mesh, quiet mode)", "system prompt note, every turn"},
	"omp":          {"push while running (card, /mesh, quiet mode)", "system prompt note, every turn"},
	"opencode":     {"push to the selected session via its server", "session instruction, set when the session opens"},
	"claude":       {"hooks: each turn; idle wake via Stop --wait hook", "SessionStart hook; skill in ~/.claude/skills"},
	"codex":        {"hooks: each turn; idle wake via app-server", "SessionStart hook, once its hooks are trusted in /hooks; skill in ~/.agents/skills"},
	"crush":        {"hooks: each tool call; no idle wake", "first tool call of the session; skill in ~/.agents/skills"},
	"agy":          {"hooks: each model call; no idle wake", "first model call, as a persistent user message"},
	"grok":         {"hooks only register the session; the agent reads mail with agm inbox; no idle wake", "a block in ~/.grok/AGENTS.md, read every session; skill in ~/.agents/skills"},
	"droid":        {"hooks: at session start and user prompt; no idle wake", "SessionStart hook"},
	"muse":         {"hooks: at session start and each prompt; no idle wake", "SessionStart hook, as plain text"},
	"skill":        {"instructions only", "the skill itself, for harnesses that read ~/.agents/skills"},
	"claude-skill": {"instructions only", "the skill itself, for Claude Code"},
}

type statusJSON struct {
	Daemon struct {
		Running bool   `json:"running"`
		Socket  string `json:"socket"`
	} `json:"daemon"`
	Targets []targetStatus `json:"targets"`
}

type targetStatus struct {
	Name         string `json:"name"`
	Adapter      string `json:"adapter"` // current | outdated | not installed | ...
	HarnessFound bool   `json:"harness_found"`
	Delivery     string `json:"delivery"`
	Told         string `json:"told"` // where the agent meets the intro that says agent-mesh is installed
}

func statusOf(home, bin string, targets []*integrations.Target) statusJSON {
	var st statusJSON
	st.Daemon.Running, st.Daemon.Socket = daemonRunning(), socketPath()
	st.Targets = []targetStatus{}
	for _, t := range targets {
		desc := harnessStatus[t.Name]
		st.Targets = append(st.Targets, targetStatus{t.Name, t.Status(home, bin), t.Installed(home), desc.delivery, desc.told})
	}
	return st
}

func printStatus(st statusJSON) {
	d := "not running (starts on the first agm command or adapter)"
	if st.Daemon.Running {
		d = "running on " + st.Daemon.Socket
	}
	fmt.Printf("daemon       %s\n%-12s %-34s %s\n", d, "HARNESS", "ADAPTER", "DELIVERY WHEN INSTALLED")
	for _, t := range st.Targets {
		state := t.Adapter
		if !t.HarnessFound {
			state += " (harness not found)"
		}
		fmt.Printf("%-12s %-34s %s\n", t.Name, state, t.Delivery)
	}
	fmt.Printf("\n%-12s %s\n", "TOLD", "HOW THE AGENT LEARNS THAT AGENT-MESH IS INSTALLED")
	for _, t := range st.Targets {
		fmt.Printf("%-12s %s\n", t.Name, t.Told)
	}
}

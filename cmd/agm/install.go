package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/alpertarhan/agent-mesh/internal/broker"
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

	if cmd == "status" && *asJSON {
		return encodeOut(statusOf(home, bin, targets))
	}
	if cmd == "status" {
		// Installed config ≠ connected: status never starts the daemon.
		d := "not running (starts on the first agm command or adapter)"
		if daemonRunning() {
			d = "running on " + socketPath()
		}
		fmt.Printf("daemon       %s\n", d)
		fmt.Printf("%-12s %-34s %s\n", "HARNESS", "ADAPTER", "DELIVERY WHEN INSTALLED")
	}
	var errs []error
	var toldLines []string
	for _, t := range targets {
		switch cmd {
		case "status":
			state := t.Status(home, bin)
			if !t.Installed(home) {
				state += " (harness not found)"
			}
			fmt.Printf("%-12s %-34s %s\n", t.Name, state, delivery[t.Name])
			toldLines = append(toldLines, fmt.Sprintf("%-12s %s", t.Name, told[t.Name]))
			continue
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
	if cmd == "status" {
		fmt.Printf("\n%-12s %s\n", "TOLD", "HOW THE AGENT LEARNS THAT AGENT-MESH IS INSTALLED")
		for _, line := range toldLines {
			fmt.Println(line)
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
	c, err := broker.DialMesh(socketPath())
	if err == nil {
		c.Close()
	}
	return err == nil
}

// delivery explains how mail reaches each harness; see `agm list` for live sessions.
var delivery = map[string]string{
	"pi":           "push while running (card, /mesh, quiet mode)",
	"omp":          "push while running (card, /mesh, quiet mode)",
	"opencode":     "push to the selected session via its server",
	"claude":       "hooks: each turn; idle wake via Stop --wait hook",
	"codex":        "hooks: each turn; idle wake via app-server",
	"crush":        "hooks: each tool call; idle wake needs herdr",
	"agy":          "hooks: each model call; idle wake needs herdr",
	"grok":         "hooks only register the session; the agent reads mail with agm inbox; no idle wake",
	"droid":        "hooks: at session start and user prompt; no idle wake",
	"muse":         "hooks: at session start and each prompt; no idle wake",
	"skill":        "instructions only",
	"claude-skill": "instructions only",
}

// told says where each harness's agent meets the intro: the standing text that says agent-mesh is
// installed and how to use it.
var told = map[string]string{
	"pi":           "system prompt note, every turn",
	"omp":          "system prompt note, every turn",
	"opencode":     "session instruction, set when the session opens",
	"claude":       "SessionStart hook; skill in ~/.claude/skills",
	"codex":        "SessionStart hook, once its hooks are trusted in /hooks; skill in ~/.agents/skills",
	"crush":        "first tool call of the session; skill in ~/.agents/skills",
	"agy":          "before every model call",
	"grok":         "a block in ~/.grok/AGENTS.md, read every session; skill in ~/.agents/skills",
	"droid":        "SessionStart hook",
	"muse":         "SessionStart hook, as plain text",
	"skill":        "the skill itself, for harnesses that read ~/.agents/skills",
	"claude-skill": "the skill itself, for Claude Code",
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

// statusOf is `status -json`: install state per target and whether the daemon
// answers (it is never started). Installed does not mean connected: see `agm list`.
func statusOf(home, bin string, targets []*integrations.Target) statusJSON {
	var st statusJSON
	st.Daemon.Running, st.Daemon.Socket = daemonRunning(), socketPath()
	st.Targets = []targetStatus{}
	for _, t := range targets {
		st.Targets = append(st.Targets, targetStatus{t.Name, t.Status(home, bin), t.Installed(home), delivery[t.Name], told[t.Name]})
	}
	return st
}

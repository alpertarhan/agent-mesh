package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

type installer struct{ changed bool }

func (i *installer) record(err error) error {
	i.changed = i.changed || err == nil
	return err
}

func (i *installer) remove(path string) error { return i.record(os.Remove(path)) }

func manage(names []string, add bool, out io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	if add {
		if err := checkBin(bin); err != nil {
			return err
		}
		if runtime.GOOS == "windows" {
			if err := checkPath(bin); err != nil {
				return err
			}
		}
	}
	i := new(installer)
	edit := map[string]func(string, string, bool) error{
		"opencode": i.opencodeInstall, "claude": i.claudeInstall, "codex": i.codexInstall,
		"crush": i.crushInstall, "grok": i.grokInstall, "droid": i.droidInstall,
		"agy": i.agyInstall, "muse": i.museInstall, "zcode": i.zcodeInstall,
	}
	all := len(names) == 0
	if all {
		for _, target := range integrations.Targets {
			if target.Detect == "" {
				continue
			}
			dir := filepath.Join(home, target.Detect)
			if target.Name == "codex" {
				dir = codexDir(home)
			}
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				names = append(names, target.Name)
			}
		}
		names = append(names, "skill")
	}
	var result error
	for _, name := range names {
		t := integrations.Find(name)
		if t.Detect == "" && (!all || name != "skill") {
			result = errors.Join(result, fmt.Errorf("unknown harness %q", name))
			continue
		}
		if runtime.GOOS == "windows" {
			if err := windowsSupport(name); err != nil {
				result = errors.Join(result, fmt.Errorf("%s: %w", name, err))
				continue
			}
		}
		i.changed = false
		if f := edit[name]; f != nil {
			err = f(home, bin, add)
		} else {
			err = i.installExtension(home, bin, name, add)
		}
		if err == nil && (t.Skill == "claude-skill" || add && !all && t.Skill == "skill") {
			err = i.installExtension(home, bin, t.Skill, add)
		}
		if err != nil {
			result = errors.Join(result, fmt.Errorf("%s: %w", name, err))
			continue
		}
		status := "unchanged"
		if i.changed && add {
			status = "installed"
		} else if i.changed {
			status = "removed"
		}
		_, err = fmt.Fprintf(out, "%s: %s\n", name, status)
		if err == nil && add && runtime.GOOS == "windows" && (name == "opencode" || name == "claude") {
			if _, missing := exec.LookPath("pwsh"); missing != nil { // both fall back to Windows PowerShell 5.1
				_, err = fmt.Fprintf(out, "%s: install PowerShell 7 (pwsh): Windows PowerShell 5.1 drops double quotes from agm's arguments\n", name)
			}
		}
		result = errors.Join(result, err)
	}
	return result
}

// windowsSupport refuses a harness agm cannot serve on Windows yet.
func windowsSupport(name string) error {
	switch name {
	case "omp", "opencode", "claude", "skill":
		return nil
	case "pi":
		return errors.New("not on Windows: pi runs on Node, which cannot connect to a Unix socket there")
	}
	return errors.New("not supported on Windows yet")
}

// checkPath makes sure the agm on PATH is this one: on Windows the skill and the adapters'
// hints run agm by name, since bash and PowerShell quote a path differently.
func checkPath(bin string) error {
	found, err := exec.LookPath("agm")
	if err != nil {
		return fmt.Errorf("agm is not on PATH, and on Windows the harnesses run it by name: add %s to PATH", filepath.Dir(bin))
	}
	if a, err := os.Stat(found); err == nil {
		if b, err := os.Stat(bin); err == nil && os.SameFile(a, b) {
			return nil
		}
	}
	out, err := exec.Command(found, "version").Output() // npm's agm.cmd runs this binary through a wrapper
	if got := strings.TrimSpace(string(out)); err != nil || got != version {
		return fmt.Errorf("the agm on PATH is %s, version %q, not this one, %s, version %q: put this one first on PATH", found, got, bin, version)
	}
	return nil
}

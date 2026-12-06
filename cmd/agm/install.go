package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

type installer struct{ changed bool }

func (i *installer) record(err error) error {
	i.changed = i.changed || err == nil
	return err
}

func (i *installer) remove(path string) error { return i.record(os.Remove(path)) }

func manage(names []string, add bool, out io.Writer) error {
	if runtime.GOOS == "windows" {
		return errors.New("agm install and uninstall do not support Windows yet")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	i := new(installer)
	edit := map[string]func(string, string, bool) error{
		"opencode": i.opencodeInstall, "claude": i.claudeInstall, "codex": i.codexInstall,
		"crush": i.crushInstall, "grok": i.grokInstall, "droid": i.droidInstall, "agy": i.agyInstall, "muse": i.museInstall,
	}
	all := len(names) == 0
	if all {
		for _, target := range integrations.Targets {
			if st, err := os.Stat(filepath.Join(home, target.Detect)); target.Detect != "" && err == nil && st.IsDir() {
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
		result = errors.Join(result, err)
	}
	return result
}

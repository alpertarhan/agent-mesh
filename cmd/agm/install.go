package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

func manage(names []string, add bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	edit := map[string]func(string, string, bool) error{
		"opencode": opencodeInstall, "claude": claudeInstall, "codex": codexInstall,
		"crush": crushInstall, "grok": grokInstall, "droid": droidInstall, "agy": agyInstall, "muse": museInstall,
	}
	all := len(names) == 0
	if all {
		for _, target := range integrations.Targets {
			if target.Detect != "" {
				if st, err := os.Stat(filepath.Join(home, target.Detect)); err == nil && st.IsDir() {
					names = append(names, target.Name)
				}
			}
		}
	}
	var result error
	for _, name := range names {
		t, err := integrations.Find(name)
		if err != nil || t.Detect == "" {
			result = errors.Join(result, fmt.Errorf("unknown harness %q", name))
			continue
		}
		if f := edit[name]; f != nil {
			err = f(home, bin, add)
		} else {
			err = installExtension(home, bin, name, add)
		}
		if err == nil && (add && t.Skill != "" || !add && t.Skill == "claude-skill") {
			err = installExtension(home, bin, t.Skill, add)
		}
		if err != nil {
			result = errors.Join(result, fmt.Errorf("%s: %w", name, err))
		}
	}
	if all && !add {
		result = errors.Join(result, installExtension(home, bin, "skill", false))
	}
	return result
}

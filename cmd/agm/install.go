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
	targets := []struct {
		name, dir, skill string
		edit             func(string, string, bool) error
	}{
		{name: "pi", dir: ".pi/agent", skill: "skill"},
		{name: "omp", dir: ".omp/agent", skill: "skill"},
		{name: "opencode", dir: ".config/opencode", skill: "skill", edit: opencodeInstall},
		{name: "claude", dir: ".claude", skill: "claude-skill", edit: claudeInstall},
		{name: "codex", dir: ".codex", skill: "skill", edit: codexInstall},
		{name: "crush", dir: ".config/crush", skill: "skill", edit: crushInstall},
		{name: "grok", dir: ".grok", skill: "skill", edit: grokInstall},
		{name: "droid", dir: ".factory", edit: droidInstall},
		{name: "agy", dir: ".gemini/antigravity-cli", edit: agyInstall},
		{name: "muse", dir: ".config/muse", edit: museInstall},
	}
	all := len(names) == 0
	if all {
		for _, t := range targets {
			if st, err := os.Stat(filepath.Join(home, t.dir)); err == nil && st.IsDir() {
				names = append(names, t.name)
			}
		}
	}
	var result error
	for _, name := range names {
		found := false
		for _, t := range targets {
			if t.name != name {
				continue
			}
			found = true
			if t.edit == nil {
				err = installExtension(home, bin, name, add)
			} else {
				err = t.edit(home, bin, add)
			}
			if err == nil && (add && t.skill != "" || !add && t.skill == "claude-skill") {
				err = installSkill(home, bin, t.skill, add)
			}
			if err != nil {
				result = errors.Join(result, fmt.Errorf("%s: %w", name, err))
			}
		}
		if !found {
			result = errors.Join(result, fmt.Errorf("unknown harness %q", name))
		}
	}
	if all && !add {
		result = errors.Join(result, installSkill(home, bin, "skill", false))
	}
	return result
}

func installSkill(home, bin, target string, add bool) error {
	root := ".agents"
	if target == "claude-skill" {
		root = ".claude"
	}
	path := filepath.Join(home, root, "skills", "agent-mesh", "SKILL.md")
	var data []byte
	if add {
		rendered, _ := integrations.Find(target)
		data = []byte(rendered.Render(bin))
	}
	return ownedFile(path, target+";", data)
}

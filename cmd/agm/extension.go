package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

func (i *installer) installExtension(home, bin, name string, add bool) error {
	t := integrations.Find(name)
	if add {
		if err := checkBin(bin); err != nil {
			return err
		}
	}
	path := filepath.Join(home, t.Path)
	var data []byte
	if add {
		data = []byte(t.Render(bin))
	}
	suffix := "\n"
	if strings.HasSuffix(name, "skill") {
		suffix = ";"
	}
	if err := i.ownedFile(path, name+suffix, data); err != nil {
		return err
	}
	if !add && (name == "opencode" || suffix == ";") {
		dir := filepath.Dir(path)
		if err := i.remove(dir); err == nil && suffix == ";" {
			parent := filepath.Dir(dir)
			if st, err := os.Lstat(parent); err == nil && st.IsDir() {
				_ = i.remove(parent)
			}
		}
	}
	return nil
}

func (i *installer) opencodeInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".config", "opencode", "cli.json")
	write, err := i.planSettings(path, add, true, func(doc jsonConfig) (bool, error) {
		return editList(doc, "", "plugins", add, func(entry string) bool { return entry == "./agent-mesh" }, "./agent-mesh")
	})
	if err != nil {
		return err
	}
	if !add { // cli.json must stop listing the plugin before the file goes
		if err := write(); err != nil {
			return err
		}
	}
	if err := i.installExtension(home, bin, "opencode", add); err != nil || !add {
		return err
	}
	return write()
}

package main

import (
	"os"
	"path/filepath"

	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

// installExtension installs or removes the file agent-mesh owns for pi, omp or opencode.
func installExtension(home, bin, name string, add bool) error {
	t, err := integrations.Find(name)
	if err != nil {
		return err
	}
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
	if err := ownedFile(path, name+"\n", data); err != nil {
		return err
	}
	if !add && name == "opencode" {
		_ = os.Remove(filepath.Dir(path))
	}
	return nil
}

func opencodeInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".config", "opencode", "cli.json")
	write, err := planSettings(path, add, true, func(doc jsonConfig) (bool, error) {
		return editList(doc, "", "plugins", add, func(entry string) bool { return entry == "./agent-mesh" }, "./agent-mesh")
	})
	if err != nil {
		return err
	}
	if err := installExtension(home, bin, "opencode", add); err != nil {
		return err
	}
	return write()
}

package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"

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
		ours := func(raw json.RawMessage) bool {
			var s string
			return json.Unmarshal(raw, &s) == nil && s == "./agent-mesh"
		}
		var list []json.RawMessage
		if err := readField(doc, "plugins", &list); err != nil {
			return false, fmt.Errorf("cli.json plugins: %w", err)
		}
		n := len(list)
		if add && !slices.ContainsFunc(list, ours) {
			list = append(list, json.RawMessage(`"./agent-mesh"`))
		} else if !add {
			list = slices.DeleteFunc(list, ours)
		}
		if len(list) == n {
			return false, nil
		}
		setField(doc, "plugins", list, len(list) == 0)
		return true, nil
	})
	if err != nil {
		return err
	}
	if err := installExtension(home, bin, "opencode", add); err != nil || write == nil {
		return err
	}
	return write()
}

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/alpertarhan/agent-mesh/internal/integrations"
)

// v1Extension installs or removes the file agent-mesh owns for pi, omp or opencode.
func v1Extension(home, bin, name string, add bool) error {
	t, err := integrations.Find(name)
	if err != nil {
		return err
	}
	if add {
		if err := v1CheckBin(bin); err != nil {
			return err
		}
	}
	path := filepath.Join(home, t.Path)
	var prev []byte
	mode := os.FileMode(0o644)
	switch st, lerr := os.Lstat(path); {
	case errors.Is(lerr, os.ErrNotExist):
		if !add {
			return nil
		}
	case lerr != nil:
		return lerr
	case !st.Mode().IsRegular():
		return fmt.Errorf("refusing to replace non-regular file %s", path)
	default:
		mode = st.Mode().Perm()
		prev, err = os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(prev, []byte("MESH_INTEGRATION_ID="+name+"\n")) {
			return fmt.Errorf("%s is not managed by agent-mesh", path)
		}
	}
	if !add {
		if err := os.Remove(path); err != nil {
			return err
		}
		if filepath.Base(filepath.Dir(path)) == "agent-mesh" {
			_ = os.Remove(filepath.Dir(path)) // ours; only succeeds when empty
		}
		return nil
	}
	if data := []byte(t.Render(bin)); !bytes.Equal(prev, data) {
		return v1WriteFile(path, mode, data)
	}
	return nil
}

func opencodeInstall(home, bin string, add bool) error {
	path := filepath.Join(home, ".config", "opencode", "cli.json")
	write, err := v1PlanSettings(path, add, true, func(doc v1JSON) (bool, error) {
		ours := func(raw json.RawMessage) bool {
			var s string
			return json.Unmarshal(raw, &s) == nil && s == "./agent-mesh"
		}
		var list []json.RawMessage
		if raw := doc["plugins"]; raw != nil {
			if err := json.Unmarshal(raw, &list); err != nil {
				return false, fmt.Errorf("cli.json plugins: %w", err)
			}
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
		if len(list) == 0 {
			delete(doc, "plugins")
		} else {
			doc["plugins"], _ = json.Marshal(list)
		}
		return true, nil
	})
	if err != nil {
		return err
	}
	if err := v1Extension(home, bin, "opencode", add); err != nil || write == nil {
		return err
	}
	return write()
}

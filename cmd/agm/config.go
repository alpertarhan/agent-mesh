package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

type jsonConfig map[string]json.RawMessage

func readField(doc jsonConfig, key string, value any) error {
	if raw := doc[key]; raw != nil {
		return json.Unmarshal(raw, value)
	}
	return nil
}

func objectField(doc jsonConfig, key string) (jsonConfig, error) {
	var obj jsonConfig
	err := readField(doc, key, &obj)
	if obj == nil {
		obj = jsonConfig{}
	}
	return obj, err
}

func setField(doc jsonConfig, key string, value any, empty bool) {
	if empty {
		delete(doc, key)
	} else {
		doc[key], _ = json.Marshal(value)
	}
}

var errDropConfig = errors.New("remove empty config")

func editSettings(path string, add, create bool, edit func(jsonConfig) (bool, error)) error {
	write, err := planSettings(path, add, create, edit)
	if err != nil || write == nil {
		return err
	}
	return write()
}

func planSettings(path string, add, create bool, edit func(jsonConfig) (bool, error)) (func() error, error) {
	prev, mode, err := readConfig(path)
	if err != nil {
		return nil, err
	}
	doc := jsonConfig{}
	if prev == nil {
		if !add {
			return nil, nil
		}
		if !create {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
		}
	} else if len(bytes.TrimSpace(prev)) > 0 && (json.Unmarshal(prev, &doc) != nil || doc == nil) {
		return nil, fmt.Errorf("%s: expected a JSON object", path)
	}
	changed, err := edit(doc)
	if err == errDropConfig {
		return func() error { return os.Remove(path) }, nil
	}
	if err != nil || !changed {
		return nil, err
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	data = append(data, '\n')
	if err != nil || bytes.Equal(prev, data) {
		return nil, err
	}
	return func() error { return writeFile(path, mode, data) }, nil
}

func readConfig(path string) ([]byte, os.FileMode, error) {
	st, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, 0o600, nil
	case err != nil:
		return nil, 0, err
	case !st.Mode().IsRegular():
		return nil, 0, fmt.Errorf("refusing to replace non-regular file %s", path)
	}
	data, err := os.ReadFile(path)
	return data, st.Mode().Perm(), err
}

func ownedFile(path, marker string, data []byte) error {
	prev, mode, err := readConfig(path)
	if err != nil {
		return err
	}
	if prev != nil && !bytes.Contains(prev, []byte("MESH_INTEGRATION_ID="+marker)) {
		return fmt.Errorf("%s is not managed by agent-mesh", path)
	}
	switch {
	case bytes.Equal(prev, data):
		return nil
	case data == nil:
		return os.Remove(path)
	default:
		return writeFile(path, mode, data)
	}
}

func writeFile(path string, mode os.FileMode, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".agm-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	if err := f.Chmod(mode); err != nil {
		return errors.Join(err, f.Close())
	}
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func checkBin(bin string) error {
	if bin == "" || strings.ContainsFunc(bin, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("\\`$\"';&|<>()*?[]{}!#", r)
	}) {
		return fmt.Errorf("install the executable at a path without shell metacharacters or whitespace: %q", bin)
	}
	return nil
}

func editCommandHooks(doc jsonConfig, host, bin string, add, stopWait bool, events []string) (bool, error) {
	hooks, err := objectField(doc, "hooks")
	if err != nil {
		return false, err
	}
	changed, err := editEvents(hooks, host, bin, add, stopWait, events)
	if changed {
		setField(doc, "hooks", hooks, len(hooks) == 0)
	}
	return changed, err
}

// editEvents edits the event map itself: doc["hooks"] for most hosts, the document root for Droid.
func editEvents(hooks jsonConfig, host, bin string, add, stopWait bool, events []string) (bool, error) {
	if add {
		if err := checkBin(bin); err != nil {
			return false, err
		}
	}
	changed := false
	for _, event := range events {
		var groups []jsonConfig
		if err := readField(hooks, event, &groups); err != nil {
			return false, fmt.Errorf("%s: %w", event, err)
		}
		kept := groups[:0]
		had := false
		for _, g := range groups {
			var list []json.RawMessage
			if err := json.Unmarshal(g["hooks"], &list); err != nil {
				return false, fmt.Errorf("%s: %w", event, err)
			}
			n := len(list)
			list = slices.DeleteFunc(list, func(raw json.RawMessage) bool {
				var h struct{ Type, Command string }
				_ = json.Unmarshal(raw, &h)
				f := strings.Fields(h.Command)
				ours := len(f) == 3 || (stopWait && len(f) == 4 && f[3] == "--wait")
				return h.Type == "command" && ours && ourBinary(f[0], bin) && f[1] == "hook" && f[2] == host
			})
			if n != len(list) {
				had = true
				if len(list) == 0 {
					continue
				}
				g["hooks"], _ = json.Marshal(list)
			}
			kept = append(kept, g)
		}
		if add {
			timeout := 30
			if event == "SessionEnd" {
				timeout = 3
			}
			cmd := bin + " hook " + host
			handlers := []map[string]any{{"type": "command", "command": cmd, "timeout": timeout}}
			if stopWait && event == "Stop" {
				handlers = append(handlers, map[string]any{
					"type": "command", "command": cmd + " --wait", "timeout": 3600, "asyncRewake": true,
				})
			}
			list, _ := json.Marshal(handlers)
			kept = append(kept, jsonConfig{"hooks": list})
		}
		if add || had {
			changed = true
			setField(hooks, event, kept, len(kept) == 0)
		}
	}
	return changed, nil
}

func ourBinary(path, bin string) bool {
	if path == bin {
		return true
	}
	switch filepath.Base(path) {
	case "agm", "agm.js", "agm-linux-x64", "agm-linux-arm64", "agm-darwin-x64", "agm-darwin-arm64":
		return true
	}
	return false
}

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

type v1JSON map[string]json.RawMessage

var errDropConfig = errors.New("remove empty config")

func v1EditSettings(path string, add, create bool, edit func(v1JSON) (bool, error)) error {
	st, err := os.Lstat(path)
	mode := os.FileMode(0o600)
	doc := v1JSON{}
	var prev []byte
	if errors.Is(err, os.ErrNotExist) {
		if !add {
			return nil
		}
		if !create {
			return err
		}
	} else {
		if err != nil {
			return err
		}
		if !st.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace non-regular file %s", path)
		}
		mode = st.Mode().Perm()
		if prev, err = os.ReadFile(path); err != nil {
			return err
		}
		if err := json.Unmarshal(prev, &doc); err != nil {
			return err
		}
		if doc == nil {
			return fmt.Errorf("%s: expected a JSON object", path)
		}
	}
	changed, err := edit(doc)
	if err == errDropConfig {
		return os.Remove(path)
	}
	if err != nil || !changed {
		return err
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	data = append(data, '\n')
	if err != nil || bytes.Equal(prev, data) {
		return err
	}
	return v1WriteFile(path, mode, data)
}

func v1WriteFile(path string, mode os.FileMode, data []byte) error {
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

func v1CheckBin(bin string) error {
	if bin == "" || strings.ContainsFunc(bin, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("\\`$\"';&|<>()*?[]{}!#", r)
	}) {
		return fmt.Errorf("install the executable at a path without shell metacharacters or whitespace: %q", bin)
	}
	return nil
}

func v1EditCommandHooks(doc v1JSON, host, bin string, add, stopWait bool, events []string) (bool, error) {
	hooks := v1JSON{}
	if raw := doc["hooks"]; raw != nil {
		if err := json.Unmarshal(raw, &hooks); err != nil {
			return false, err
		}
		if hooks == nil {
			hooks = v1JSON{}
		}
	}
	changed, err := v1EditEvents(hooks, host, bin, add, stopWait, events)
	if changed {
		if len(hooks) == 0 {
			delete(doc, "hooks")
		} else {
			doc["hooks"], _ = json.Marshal(hooks)
		}
	}
	return changed, err
}

// v1EditEvents edits the event map itself: doc["hooks"] for most hosts, the document root for Droid.
func v1EditEvents(hooks v1JSON, host, bin string, add, stopWait bool, events []string) (bool, error) {
	if add {
		if err := v1CheckBin(bin); err != nil {
			return false, err
		}
	}
	changed := false
	for _, event := range events {
		var groups []v1JSON
		if raw := hooks[event]; raw != nil {
			if err := json.Unmarshal(raw, &groups); err != nil {
				return false, fmt.Errorf("%s: %w", event, err)
			}
		}
		kept := groups[:0]
		had := false
		// In Droid an empty root event deliberately clears the sibling settings event.
		const emptyRoot = "agent-mesh-empty-event"
		wasEmpty := host == "droid" && hooks[event] != nil && len(groups) == 0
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
				return h.Type == "command" && ours && v1OurBinary(f[0], bin) && f[1] == "hook" && f[2] == host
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
			if wasEmpty {
				kept = append(kept, v1JSON{"matcher": json.RawMessage(`"` + emptyRoot + `"`), "hooks": json.RawMessage("[]")})
			}
			kept = append(kept, v1JSON{"hooks": list})
		}
		if host == "droid" && had && !add && len(kept) == 1 && len(kept[0]) == 2 &&
			string(kept[0]["matcher"]) == `"`+emptyRoot+`"` && string(kept[0]["hooks"]) == "[]" {
			kept = kept[:0]
			wasEmpty = true
		}
		if add || had {
			changed = true
			if len(kept) == 0 && !wasEmpty {
				delete(hooks, event)
			} else {
				hooks[event], _ = json.Marshal(kept)
			}
		}
	}
	return changed, nil
}

func v1OurBinary(path, bin string) bool {
	if path == bin {
		return true
	}
	switch filepath.Base(path) {
	case "agm", "agm.js", "agm-linux-x64", "agm-linux-arm64", "agm-darwin-x64", "agm-darwin-arm64":
		return true
	}
	return false
}

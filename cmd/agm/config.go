package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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
	if key == "" {
		return doc, nil
	}
	var obj jsonConfig
	err := readField(doc, key, &obj)
	if obj == nil {
		obj = jsonConfig{}
	}
	return obj, err
}

func encodeJSON(w io.Writer, v any, indent string) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", indent)
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func setField(doc jsonConfig, key string, value any, empty bool) {
	if empty {
		delete(doc, key)
	} else {
		var buf bytes.Buffer
		_ = encodeJSON(&buf, value, "")
		doc[key] = bytes.TrimSpace(buf.Bytes())
	}
}

var errDropConfig = errors.New("remove empty config")

func (i *installer) editSettings(path string, add, create bool, edit func(jsonConfig) (bool, error)) error {
	write, err := i.planSettings(path, add, create, edit)
	if err != nil {
		return err
	}
	return write()
}

func noConfigWrite() error { return nil }

func (i *installer) planSettings(path string, add, create bool, edit func(jsonConfig) (bool, error)) (func() error, error) {
	prev, mode, err := readConfig(path)
	if err != nil {
		return nil, err
	}
	doc := jsonConfig{}
	if prev == nil {
		if !add {
			return noConfigWrite, nil
		}
		if !create {
			return nil, &os.PathError{Op: "open", Path: path, Err: os.ErrNotExist}
		}
	} else if len(bytes.TrimSpace(prev)) > 0 && (json.Unmarshal(prev, &doc) != nil || doc == nil) {
		return nil, fmt.Errorf("%s is not a plain JSON object (no comments or trailing commas); agm left it unchanged", path)
	}
	changed, err := edit(doc)
	if err == errDropConfig {
		return func() error { return i.remove(path) }, nil
	}
	if !changed || err != nil {
		return noConfigWrite, err
	}
	var data bytes.Buffer
	if err := encodeJSON(&data, doc, "  "); err != nil || bytes.Equal(prev, data.Bytes()) {
		return noConfigWrite, err
	}
	return func() error { return i.writeFile(path, mode, data.Bytes()) }, nil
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

func (i *installer) ownedFile(path, marker string, data []byte) error {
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
		return i.remove(path)
	default:
		return i.writeFile(path, mode, data)
	}
}

func (i *installer) writeFile(path string, mode os.FileMode, data []byte) error {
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
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return i.record(os.Rename(f.Name(), path))
}

func checkBin(bin string) error {
	if runtime.GOOS == "windows" { // the path only goes into the adapters, quoted; shells run agm by name
		if !filepath.IsAbs(bin) {
			return fmt.Errorf("install the executable at an absolute path: %q", bin)
		}
		return nil
	}
	if !filepath.IsAbs(bin) || strings.ContainsFunc(bin, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || strings.ContainsRune("\\`$\"';&|<>()*?[]{}!#", r)
	}) {
		return fmt.Errorf("install the executable at an absolute path without shell metacharacters or whitespace: %q", bin)
	}
	return nil
}

func editEvents(doc jsonConfig, key, host, bin string, add, stopWait bool, events eventSpecs) (bool, error) {
	hooks, err := objectField(doc, key)
	if err != nil {
		return false, err
	}
	if add {
		if err := checkBin(bin); err != nil {
			return false, err
		}
	}
	changed := false
	for _, event := range events.names() {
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
				setField(g, "hooks", list, false)
			}
			kept = append(kept, g)
		}
		if add {
			timeout := 30
			if event == "SessionEnd" {
				timeout = 3
			}
			cmd := hookBin(bin) + " hook " + host
			handlers := []map[string]any{{"type": "command", "command": cmd, "timeout": timeout}}
			if stopWait && event == "Stop" {
				handlers = append(handlers, map[string]any{
					"type": "command", "command": cmd + " --wait", "timeout": 3600, "asyncRewake": true,
				})
			}
			list, _ := json.Marshal(handlers)
			group := jsonConfig{"hooks": list}
			setField(group, "matcher", events[event].matcher, events[event].matcher == "")
			kept = append(kept, group)
		}
		if add || had {
			changed = true
			setField(hooks, event, kept, len(kept) == 0)
		}
	}
	if changed && key != "" {
		setField(doc, key, hooks, len(hooks) == 0)
	}
	return changed, nil
}

// hookBin is what a hook command runs: on Windows agm by name, one string for Git Bash and
// PowerShell, which quote a path differently.
func hookBin(bin string) string {
	if runtime.GOOS == "windows" {
		return "agm"
	}
	return bin
}

func ourBinary(path, bin string) bool {
	return path == bin || slices.Contains([]string{"agm", "agm.js", "agm-linux-x64", "agm-linux-arm64", "agm-darwin-x64", "agm-darwin-arm64"}, filepath.Base(path))
}

func editList(doc jsonConfig, parent, key string, add bool, ours func(string) bool, rule string) (bool, error) {
	obj, err := objectField(doc, parent)
	if err != nil {
		return false, err
	}
	var list []json.RawMessage
	if err := readField(obj, key, &list); err != nil {
		return false, fmt.Errorf("%s: %w", key, err)
	}
	kept := make([]json.RawMessage, 0, len(list))
	first := -1
	for _, raw := range list {
		var rule string
		if json.Unmarshal(raw, &rule) != nil || !ours(rule) {
			kept = append(kept, raw)
		} else if first == -1 {
			first = len(kept)
		}
	}
	if add {
		if first == -1 {
			first = len(kept)
		}
		raw, _ := json.Marshal(rule)
		kept = slices.Insert(kept, first, raw)
	}
	if slices.EqualFunc(list, kept, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
		return false, nil
	}
	setField(obj, key, kept, len(kept) == 0)
	if parent != "" {
		setField(doc, parent, obj, len(obj) == 0)
	}
	return true, nil
}

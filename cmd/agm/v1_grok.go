package main

import (
	stdcmp "cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func grokHook(h v1Hook, in io.Reader) {
	var ev struct {
		Session string `json:"sessionId"`
		Event   string `json:"hookEventName"`
	}
	if err := json.NewDecoder(in).Decode(&ev); err != nil && err != io.EOF {
		return
	}
	p := v1Hello{Protocol: 3, Session: stdcmp.Or(ev.Session, os.Getenv("GROK_SESSION_ID"))}
	if p.Session == "" {
		return
	}
	switch strings.ToLower(strings.ReplaceAll(stdcmp.Or(ev.Event, os.Getenv("GROK_HOOK_EVENT")), "_", "")) {
	case "sessionend":
		if h.call("hello", p, new(v1Identity)) == nil {
			_ = h.call("bye", nil, nil)
		}
		return
	case "sessionstart", "stop":
		p.State = "idle"
	case "userpromptsubmit", "beforesubmitprompt", "pretooluse":
		p.State = "busy"
	default:
		return
	}
	// Grok drops hook stdout, so this connection must never lease mail.
	p.Harness, p.Name, p.PID = "grok", os.Getenv("AGM_NAME"), h.pid
	_ = h.call("hello", p, new(v1Identity))
}

func grokInstall(home, bin string, add bool) error {
	dir := filepath.Join(home, ".grok")
	note := filepath.Join(dir, "AGENTS.md")
	mode := os.FileMode(0o600)
	var prev []byte
	st, err := os.Lstat(note)
	if err == nil {
		if !st.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace non-regular file %s", note)
		}
		mode = st.Mode().Perm()
		if prev, err = os.ReadFile(note); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	events := []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"}
	path := filepath.Join(dir, "hooks", "agent-mesh.json")
	err = v1EditSettings(path, add, true, func(doc v1JSON) (bool, error) {
		changed, err := v1EditCommandHooks(doc, "grok", bin, add, false, events)
		if err == nil && changed && !add && len(doc) == 0 {
			return false, errDropConfig
		}
		return changed, err
	})
	if err != nil {
		return err
	}
	const mark = "<!-- MESH_INTEGRATION_ID=grok;"
	const end = "<!-- end agent-mesh -->"
	text := string(prev)
	if i := strings.Index(text, mark); i == 0 || i > 0 && text[i-1] == '\n' {
		tail := ""
		if _, rest, ok := strings.Cut(text[i:], end); ok {
			tail = strings.TrimPrefix(rest, "\n")
		} else {
			_, tail, _ = strings.Cut(text[i:], "\n")
		}
		text = text[:i] + tail
	}
	if add {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += mark + " installed by agent-mesh -->\nRun `" + bin + " inbox` at the start of a task and before reporting it done.\n" +
			"See the agent-mesh skill for sending.\n" + end + "\n"
	}
	if text == string(prev) {
		return nil
	}
	if text == "" {
		return os.Remove(note)
	}
	return v1WriteFile(note, mode, []byte(text))
}

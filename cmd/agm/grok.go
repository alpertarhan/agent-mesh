package main

import (
	stdcmp "cmp"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func grokHook(h hookClient, in io.Reader) {
	var ev struct {
		Session string `json:"sessionId"`
		Event   string `json:"hookEventName"`
	}
	if err := json.NewDecoder(in).Decode(&ev); err != nil && err != io.EOF {
		return
	}
	p := helloParams{Protocol: 3, Session: stdcmp.Or(ev.Session, os.Getenv("GROK_SESSION_ID"))}
	if p.Session == "" {
		return
	}
	switch strings.ToLower(strings.ReplaceAll(stdcmp.Or(ev.Event, os.Getenv("GROK_HOOK_EVENT")), "_", "")) {
	case "sessionend":
		h.bye(p)
		return
	case "sessionstart", "stop":
		p.State = "idle"
	case "userpromptsubmit":
		p.State = "busy"
	default:
		return
	}
	// Grok drops hook stdout, so this connection must never lease mail.
	p.Harness, p.Name, p.PID = "grok", os.Getenv("AGM_NAME"), h.pid
	_ = h.call("hello", p, new(identity))
}

func grokInstall(home, bin string, add bool) error {
	dir := filepath.Join(home, ".grok")
	note := filepath.Join(dir, "AGENTS.md")
	prev, mode, err := readConfig(note)
	if err != nil {
		return err
	}
	events := []string{"SessionStart", "UserPromptSubmit", "Stop", "SessionEnd"}
	path := filepath.Join(dir, "hooks", "agent-mesh.json")
	err = editSettings(path, add, true, func(doc jsonConfig) (bool, error) {
		changed, err := editCommandHooks(doc, "grok", bin, add, false, events)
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
	return writeFile(note, mode, []byte(text))
}

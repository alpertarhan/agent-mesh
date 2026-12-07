package main

import (
	"cmp"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var grokEvents = eventSpecs{
	"SessionStart": {state: "idle"}, "UserPromptSubmit": {state: "busy"}, "Stop": {state: "idle"}, "SessionEnd": {},
}

func grokHook(h hookClient, in io.Reader) {
	var ev struct {
		Session string `json:"sessionId"`
		Event   string `json:"hookEventName"`
		Child   string `json:"subagentType"`
	}
	if err := json.NewDecoder(in).Decode(&ev); err != nil && err != io.EOF {
		return
	}
	if ev.Child != "" {
		return // a subagent: not an agent of its own
	}
	normalized := strings.ReplaceAll(cmp.Or(ev.Event, os.Getenv("GROK_HOOK_EVENT")), "_", "")
	for name := range grokEvents {
		if strings.EqualFold(name, normalized) {
			h.register(hookEvent{Session: cmp.Or(ev.Session, os.Getenv("GROK_SESSION_ID")), Event: name}, "grok", grokEvents)
			break
		}
	}
}

func (i *installer) grokInstall(home, bin string, add bool) error {
	dir := filepath.Join(home, ".grok")
	note := filepath.Join(dir, "AGENTS.md")
	prev, mode, err := readConfig(note)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "hooks", "agent-mesh.json")
	err = i.editSettings(path, add, func(doc jsonConfig) (bool, error) {
		changed, err := editEvents(doc, "hooks", "grok", bin, add, false, grokEvents)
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
	if at := strings.Index(text, mark); at == 0 || at > 0 && text[at-1] == '\n' {
		tail := ""
		if _, rest, ok := strings.Cut(text[at:], end); ok {
			tail = strings.TrimPrefix(rest, "\n")
		} else {
			_, tail, _ = strings.Cut(text[at:], "\n")
		}
		text = text[:at] + tail
	}
	if add {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += mark + " installed by agent-mesh -->\nRun `" + bin + " inbox` at the start of a task and before reporting it done.\n" + waitHint(bin) +
			"See the agent-mesh skill for sending.\n" + end + "\n"
	}
	if text == string(prev) {
		return nil
	}
	if text == "" {
		return i.remove(note)
	}
	return i.writeFile(note, mode, []byte(text))
}

package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	grokNoteMark = "<!-- MESH_INTEGRATION_ID=grok;"
	grokNoteEnd  = "<!-- end agent-mesh -->"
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
	text, err := cleanGrokNote(string(prev))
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
	if add {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += grokNoteMark + " installed by agent-mesh -->\nRun `" + bin + " inbox` at the start of a task and before reporting it done.\n" + waitHint(bin) +
			"See the agent-mesh skill for sending.\n" + grokNoteEnd + "\n"
	}
	if text == string(prev) {
		return nil
	}
	if text == "" {
		return i.remove(note)
	}
	return i.writeFile(note, mode, []byte(text))
}

func cleanGrokNote(original string) (string, error) {
	var cleaned strings.Builder
	for from := 0; ; {
		at := lineMarker(original, grokNoteMark, from)
		if at < 0 {
			cleaned.WriteString(original[from:])
			return cleaned.String(), nil
		}
		cleaned.WriteString(original[from:at])
		endAt := lineMarker(original, grokNoteEnd, at+len(grokNoteMark))
		nextAt := lineMarker(original, grokNoteMark, at+len(grokNoteMark))
		if endAt >= 0 && (nextAt < 0 || endAt < nextAt) {
			from = endAt + len(grokNoteEnd)
			if from < len(original) {
				switch {
				case original[from] == '\n':
					from++
				case original[from] == '\r' && from+1 < len(original) && original[from+1] == '\n':
					from += 2
				default:
					return "", errors.New("grok AGENTS.md: text follows an end marker; leaving it unchanged")
				}
			}
		} else if newline := strings.IndexByte(original[at:], '\n'); newline >= 0 {
			from = at + newline + 1
		} else {
			from = len(original)
		}
	}
}

// lineMarker ignores examples in prose; only a line-start marker owns a block.
func lineMarker(text, marker string, from int) int {
	for from < len(text) {
		at := strings.Index(text[from:], marker)
		if at < 0 {
			return -1
		}
		at += from
		if at == 0 || text[at-1] == '\n' {
			return at
		}
		from = at + len(marker)
	}
	return -1
}

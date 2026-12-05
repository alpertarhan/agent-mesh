package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

func crushV1Hook(h v1Hook, in io.Reader) {
	var ev struct {
		Session string                            `json:"session_id"`
		Event   string                            `json:"hook_event_name"`
		Tool    string                            `json:"tool_name"`
		Input   struct{ Command json.RawMessage } `json:"tool_input"`
	}
	if json.NewDecoder(in).Decode(&ev) != nil || ev.Session == "" {
		return
	}
	p := v1Hello{Protocol: 3, Session: ev.Session, Harness: "crush", PID: h.pid, Name: os.Getenv("AGM_NAME")}
	switch ev.Event {
	case "PreToolUse":
		p.State, p.Intro = "busy", true
	case "TurnStart":
		p.State = "busy"
	case "TurnEnd", "Interrupt":
		p.State = "idle"
	default:
		return
	}
	var me v1Identity
	if h.call("hello", p, &me) != nil || !p.Intro {
		return
	}
	var intro string
	if me.Intro {
		intro = v1Intro(me.Name, h.bin)
	}
	text, ids := h.mail(intro, 16_000, 0)
	var command string
	_ = json.Unmarshal(ev.Input.Command, &command) // an MCP command object must not invalidate the event
	r := map[string]string{"decision": "none"}
	if ev.Tool == "bash" && v1MeshCommand(command, ev.Session, h.bin) {
		r["decision"] = "allow"
	} else if text == "" {
		return
	}
	if text != "" {
		r["context"] = text
	}
	if err := json.NewEncoder(h.out).Encode(r); err == nil && len(ids) != 0 {
		_ = h.call("ack", v1Ack{IDs: ids}, nil)
	}
}

const (
	meshGap    = `[ \t]+`
	meshBare   = `[-A-Za-z0-9_./:=,+@%^~]`
	meshQuoted = `|'[^']*'|"[^"$` + "`" + `\\]*"`
	meshArgs   = "(" + meshGap + "(" + meshBare + meshQuoted + `)+)*[ \t]*$`
)

func meshCommandPattern(bin, self string) string {
	prefix := ""
	if self != "" {
		id := regexp.QuoteMeta("'" + strings.ReplaceAll(self, "'", `'"'"'`) + "'")
		if bare, _ := regexp.MatchString("^"+meshBare+"+$", self); bare {
			q := regexp.QuoteMeta(self)
			id += "|" + q + `|"` + q + `"`
		}
		prefix = "(-as" + meshGap + "(" + id + ")" + meshGap + ")?"
	}
	return "^(agm|" + regexp.QuoteMeta(bin) + ")" + meshGap + prefix + "(send|ask|reply|inbox|list|whoami)" + meshArgs
}

func v1MeshCommand(cmd, self, bin string) bool {
	ok, _ := regexp.MatchString(meshCommandPattern(bin, self), cmd)
	return ok
}

func crushInstall(home, bin string, add bool) error {
	if add {
		if err := v1CheckBin(bin); err != nil {
			return err
		}
	}
	path := filepath.Join(home, ".config", "crush", "crushrc")
	st, err := os.Lstat(path)
	mode := os.FileMode(0o600)
	var prev []byte
	if err == nil {
		if !st.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace non-regular file %s", path)
		}
		mode = st.Mode().Perm()
		if prev, err = os.ReadFile(path); err != nil {
			return err
		}
	} else if !add && errors.Is(err, os.ErrNotExist) {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	events := []string{"PreToolUse", "TurnStart", "TurnEnd", "Interrupt"}
	var out strings.Builder
	for line := range strings.SplitAfterSeq(string(prev), "\n") {
		f := strings.Fields(line)
		if len(f) == 9 && f[0] == "hook" && f[1] == "add" && slices.Contains(events, f[2]) &&
			f[3] == "--command" && strings.HasPrefix(f[4], "\"") && v1OurBinary(f[4][1:], bin) &&
			f[5] == "hook" && f[6] == "crush\"" && f[7] == "--name" && f[8] == "agm" {
			continue
		}
		out.WriteString(line)
	}
	if add {
		if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
			out.WriteByte('\n')
		}
		for _, ev := range events {
			fmt.Fprintf(&out, "hook add %s --command %q --name agm\n", ev, bin+" hook crush")
		}
	}
	if out.String() == string(prev) {
		return nil
	}
	return v1WriteFile(path, mode, []byte(out.String()))
}

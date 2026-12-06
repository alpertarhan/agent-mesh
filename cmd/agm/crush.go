package main

import (
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var crushEvents = eventSpecs{
	"PreToolUse": {state: "busy", mail: true}, "TurnStart": {state: "busy"},
	"TurnEnd": {state: "idle"}, "Interrupt": {state: "idle"},
}

func crushHook(h hookClient, in io.Reader) {
	ev := readHook(in)
	me, mail, ok := h.register(ev, "crush", crushEvents)
	if !ok || !mail {
		return
	}
	text, ids := h.mail(h.intro(me, ev.Event), 16_000, 0)
	r := map[string]string{"decision": "none"}
	if ev.Tool == "bash" && ev.isMeshCommand(h.bin) {
		r["decision"] = "allow"
	} else if text == "" {
		return
	}
	if text != "" {
		r["context"] = text
	}
	if err := json.NewEncoder(h.out).Encode(r); err == nil && len(ids) != 0 {
		_ = h.call("ack", ackParams{IDs: ids}, nil)
	}
}

const (
	meshOldQuoted = `|'[^']*'|"[^"$` + "`" + `\\]*"`
	meshVerbs     = "(send|ask|reply|inbox|list|whoami)"
	meshGap       = `[ \t]+`
	meshBare      = `[-A-Za-z0-9_./:=,+@%]`
	meshQuoted    = `|'[^'\\]*'|"[^"$` + "`" + `\\]*"`
	meshArgs      = "(" + meshGap + "(" + meshBare + meshQuoted + `)+)*[ \t]*$`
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
	return "^(" + regexp.QuoteMeta(bin) + ")" + meshGap + prefix + meshVerbs + meshArgs
}

func meshCommandAllowed(cmd, self, bin string) bool {
	ok, _ := regexp.MatchString(meshCommandPattern(bin, self), cmd)
	return checkBin(bin) == nil && ok
}

func (i *installer) crushInstall(home, bin string, add bool) error {
	if add {
		if err := checkBin(bin); err != nil {
			return err
		}
	}
	path := filepath.Join(home, ".config", "crush", "crushrc")
	prev, mode, err := readConfig(path)
	if err != nil {
		return err
	}
	events := crushEvents.names()
	var out strings.Builder
	for line := range strings.SplitAfterSeq(string(prev), "\n") {
		f := strings.Fields(line)
		if len(f) == 9 && f[0] == "hook" && f[1] == "add" && slices.Contains(events, f[2]) &&
			f[3] == "--command" && strings.HasPrefix(f[4], "\"") && ourBinary(f[4][1:], bin) &&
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
	return i.writeFile(path, mode, []byte(out.String()))
}

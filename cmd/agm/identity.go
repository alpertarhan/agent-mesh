package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var sessionEnvVars = []string{
	"CODEX_SESSION_ID",
	"CODEX_THREAD_ID",
	"ANTIGRAVITY_ROOT_CONVERSATION_ID",
	"ANTIGRAVITY_CONVERSATION_ID",
	"GROK_SESSION_ID",
	"MUSE_SESSION_ID",
	"ZCODE_SESSION_ID",
	"PI_SESSION_ID",
	"OPENCODE_SESSION_ID",
}

func login(as string) helloParams {
	// CODEX_THREAD_ID can be a subagent not registered by the shared app-server.
	p := helloParams{Protocol: 3}
	if as != "" {
		p.Session, p.source = as, "-as"
	} else {
		for _, env := range sessionEnvVars {
			if v := os.Getenv(env); v != "" {
				p.Session, p.source = v, env
				break
			}
		}
	}
	if p.Session == "" {
		eachAncestor(func(pid int, _ string) bool { p.PIDs = append(p.PIDs, pid); return false })
	}
	return p
}

func eachAncestor(visit func(pid int, name string) bool) {
	parentOf := processTable()
	for pid, depth := os.Getppid(), 0; pid > 1 && depth < 8; depth++ {
		name, parent, ok := parentOf(pid)
		if !ok || visit(pid, name) {
			return
		}
		pid = parent
	}
}

func parseStat(data []byte) (string, int, bool) {
	a, b := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
	if a < 0 || b <= a {
		return "", 0, false
	}
	f := strings.Fields(string(data[b+1:]))
	if len(f) < 2 {
		return "", 0, false
	}
	n, err := strconv.Atoi(f[1])
	return filepath.Base(string(data[a+1 : b])), n, err == nil
}

type unixProc struct {
	name   string
	parent int
}

func parsePS(data []byte) map[int]unixProc {
	procs := map[int]unixProc{}
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		pidStr, rest, ok := cutSpaceField(line)
		if !ok {
			continue
		}
		ppidStr, comm, ok := cutSpaceField(rest)
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(pidStr)
		if err != nil {
			continue
		}
		ppid, err := strconv.Atoi(ppidStr)
		if err != nil {
			continue
		}
		procs[pid] = unixProc{name: filepath.Base(comm), parent: ppid}
	}
	return procs
}

func cutSpaceField(s string) (field, rest string, ok bool) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return "", "", false
	}
	rest = strings.TrimLeft(s[i:], " \t")
	if rest == "" {
		return "", "", false
	}
	return s[:i], rest, true
}

func harnessPID() (pid int) {
	eachAncestor(func(ancestor int, name string) bool {
		switch strings.TrimPrefix(name, "-") {
		case "sh", "bash", "zsh", "dash", "fish", "env", "cmd", "powershell", "pwsh",
			"agm": // Scoop's shim on Windows, which exits once the hook does
			return false
		}
		pid = ancestor
		return true
	})
	return
}

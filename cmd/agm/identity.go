package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func login(as string) helloParams {
	p := helloParams{Protocol: 3, Session: as}
	// CODEX_THREAD_ID can be a subagent not registered by the shared app-server.
	for _, env := range []string{"CODEX_SESSION_ID", "CODEX_THREAD_ID", "ANTIGRAVITY_CONVERSATION_ID", "GROK_SESSION_ID", "MUSE_SESSION_ID", "PI_SESSION_ID"} {
		if p.Session == "" {
			p.Session = os.Getenv(env)
		}
	}
	if p.Session == "" {
		eachAncestor(func(a proc) bool { p.PIDs = append(p.PIDs, a.pid); return false })
	}
	return p
}

type proc struct {
	pid  int
	name string
}

func eachAncestor(visit func(proc) bool) {
	for pid, depth := os.Getppid(), 0; pid > 1 && depth < 8; depth++ {
		name, parent, ok := parentOf(pid)
		if !ok || visit(proc{pid: pid, name: name}) {
			return
		}
		pid = parent
	}
}

func parentOf(pid int) (string, int, bool) {
	s := strconv.Itoa(pid)
	if b, err := os.ReadFile("/proc/" + s + "/stat"); err == nil {
		return parseStat(b)
	}
	b, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", s).Output()
	f := strings.Fields(string(b))
	if err != nil || len(f) < 2 {
		return "", 0, false
	}
	n, err := strconv.Atoi(f[0])
	return filepath.Base(strings.Join(f[1:], " ")), n, err == nil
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

func harnessPID() int {
	pid := 0
	eachAncestor(func(a proc) bool {
		switch strings.TrimPrefix(a.name, "-") {
		case "sh", "bash", "zsh", "dash", "fish", "env":
			return false
		}
		pid = a.pid
		return true
	})
	return pid
}

package main

import (
	"bytes"
	"cmp"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func login(as string) helloParams {
	// CODEX_THREAD_ID can be a subagent not registered by the shared app-server.
	p := helloParams{Protocol: 3, Session: cmp.Or(as, os.Getenv("CODEX_SESSION_ID"), os.Getenv("CODEX_THREAD_ID"),
		os.Getenv("ANTIGRAVITY_CONVERSATION_ID"), os.Getenv("GROK_SESSION_ID"), os.Getenv("MUSE_SESSION_ID"), os.Getenv("PI_SESSION_ID"))}
	if p.Session == "" {
		eachAncestor(func(pid int, _ string) bool { p.PIDs = append(p.PIDs, pid); return false })
	}
	return p
}

func eachAncestor(visit func(pid int, name string) bool) {
	for pid, depth := os.Getppid(), 0; pid > 1 && depth < 8; depth++ {
		name, parent, ok := parentOf(pid)
		if !ok || visit(pid, name) {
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

func harnessPID() (pid int) {
	eachAncestor(func(ancestor int, name string) bool {
		switch strings.TrimPrefix(name, "-") {
		case "sh", "bash", "zsh", "dash", "fish", "env":
			return false
		}
		pid = ancestor
		return true
	})
	return
}

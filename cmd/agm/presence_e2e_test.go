package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// End to end with the real binary, a throwaway HOME and a socket in a mode 700 directory:
// a Claude Code PreToolUse payload piped into "agm hook claude" shows up in inspect.
func TestHookClaudePresenceEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the binary")
	}
	dir, err := os.MkdirTemp("/tmp", "agm-e2e")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o700); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "agm")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "AGM_SOCKET=" + filepath.Join(dir, "s.sock")}
	run := func(stdin string, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Env, cmd.Dir = env, home
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("agm %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	d := exec.Command(bin, "daemon")
	d.Env, d.Dir = env, home
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Process.Kill(); d.Wait() })

	run(`{"hook_event_name":"SessionStart","session_id":"claude-e2e","cwd":"/work","source":"startup","model":"claude-opus-5"}`, "hook", "claude")
	run(`{"hook_event_name":"PreToolUse","session_id":"claude-e2e","cwd":"/work","tool_name":"Bash","tool_input":{"command":"make test"}}`, "hook", "claude")
	// The hook process is gone; its report is applied by the daemon without being read.
	var out string
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if out = run("", "inspect", "claude-e2e"); strings.Contains(out, "busy") || time.Now().After(deadline) {
			break
		}
	}
	if !strings.Contains(out, "busy") || !strings.Contains(out, "Bash") || !strings.Contains(out, "claude-opus-5") || strings.Contains(out, "stale") {
		t.Fatalf("inspect after PreToolUse:\n%s", out)
	}
	if list := run("", "list"); !strings.Contains(list, "busy") {
		t.Fatalf("list after PreToolUse:\n%s", list)
	}
	run(`{"hook_event_name":"Stop","session_id":"claude-e2e","cwd":"/work"}`, "hook", "claude")
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if out = run("", "inspect", "claude-e2e"); strings.Contains(out, "idle") || time.Now().After(deadline) {
			break
		}
	}
	if !strings.Contains(out, "idle") {
		t.Fatalf("inspect after Stop:\n%s", out)
	}
}

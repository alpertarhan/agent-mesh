package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

func codexHook(h v1Hook, in io.Reader, start func(string) error) {
	var ev struct {
		Session string `json:"session_id"`
		Event   string `json:"hook_event_name"`
		Source  string `json:"source"`
	}
	if json.NewDecoder(in).Decode(&ev) != nil || ev.Session == "" {
		return
	}
	p := v1Hello{Protocol: 3, Session: ev.Session}
	var me v1Identity
	if ev.Event == "SessionEnd" {
		if h.call("hello", p, &me) == nil {
			_ = h.call("bye", nil, nil)
		}
		return
	}
	switch ev.Event {
	case "SessionStart":
		p.Intro = true
		if ev.Source != "compact" {
			p.State = "idle"
		}
	case "UserPromptSubmit", "PostToolUse":
		p.Intro, p.State = true, "busy"
	case "PreToolUse":
		p.State = "busy"
	case "PermissionRequest":
		p.State = "waiting"
	case "Stop", "Interrupt":
		p.State = "idle"
	default:
		return
	}
	p.Harness, p.Name, p.PID = "codex", os.Getenv("AGM_NAME"), h.pid
	if h.call("hello", p, &me) != nil {
		return
	}
	if ev.Event == "Stop" {
		_ = start(ev.Session)
		return
	}
	if !p.Intro {
		return
	}
	var intro string
	if me.Intro || ev.Event == "SessionStart" {
		intro = v1Intro(me.Name, h.bin)
	}
	text, ids := h.mail(intro, 8000, 0)
	h.hookContext(ev.Event, text, ids)
}

func startCodexWait(bin, id string) error {
	cmd := exec.Command(bin, "hook", "codex", "--wait", id)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func codexWait(h v1Hook, id string, deliver func(string, string) error) {
	if h.call("hello", v1Hello{Protocol: 3, Session: id}, new(v1Identity)) != nil {
		return
	}
	text, ids := h.mail("", 16_000, int(v1Wait.Milliseconds()))
	if len(ids) > 0 && deliver(id, text) == nil {
		_ = h.call("ack", v1Ack{IDs: ids}, nil)
	}
}

func codexInstall(home, bin string, add bool) error {
	dir := filepath.Join(home, ".codex")
	path := filepath.Join(dir, "rules", "agent-mesh.rules")
	const marker = "# MESH_INTEGRATION_ID=codex"
	st, err := os.Lstat(path)
	if err == nil {
		if !st.Mode().IsRegular() {
			return fmt.Errorf("refusing to replace non-regular file %s", path)
		}
		rule, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(rule, []byte(marker+"\n")) {
			return fmt.Errorf("%s is not managed by agent-mesh", path)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	events := []string{
		"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop", "Interrupt", "SessionEnd",
	}
	err = v1EditSettings(filepath.Join(dir, "hooks.json"), add, true, func(doc v1JSON) (bool, error) {
		return v1EditCommandHooks(doc, "codex", bin, add, false, events)
	})
	if err != nil {
		return err
	}
	if !add {
		if st != nil {
			return os.Remove(path)
		}
		return nil
	}
	rule := fmt.Sprintf(`# installed by agent-mesh
%s
prefix_rule(
    pattern = [[%q, "agm"], ["send", "ask", "reply", "inbox", "list", "whoami"]],
    decision = "allow",
    justification = "agent-mesh uses a local socket outside the sandbox",
)
`, marker, bin)
	return v1WriteFile(path, 0o600, []byte(rule))
}

package mesh

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func clientProbeMode(t *testing.T, mode string) {
	t.Helper()
	if os.Getenv("AGM_CLIENT_PROBE") != mode {
		t.Skip("opt-in hosted Windows client probe")
	}
}

func TestClientProbeOwner(t *testing.T) {
	clientProbeMode(t, "owner")
	path := os.Getenv("AGM_SOCKET")
	require(t, filepath.IsAbs(path) && filepath.IsAbs(os.Getenv("AGM_OWNER_READY")), "no isolated owner paths")
	dir := filepath.Dir(path)
	old := compactAt
	compactAt = 1
	t.Cleanup(func() { compactAt = old })
	d, err := Start(path, dir)
	must(t, err)
	t.Cleanup(func() { _ = d.Close() })
	owner := peer(t, path, "owner")
	owner.mail("owner", "owner-only fixture")
	require(t, len(owner.list()) == 1, "owner socket did not answer")
	for _, state := range []string{"state.log", "state.json"} {
		_, err := os.ReadFile(filepath.Join(dir, state))
		must(t, err)
	}
	must(t, os.WriteFile(os.Getenv("AGM_OWNER_READY"), []byte("ready\n"), 0o600))
	time.Sleep(90 * time.Second) // the orchestrator stops this process after the guest exits
}

func TestClientProbeGuest(t *testing.T) {
	clientProbeMode(t, "guest")
	dir := os.Getenv("AGM_FOREIGN_DIR")
	require(t, dir != "" && os.Getenv("AGM_SOCKET") != "", "no isolated paths")
	foreign := []struct {
		op string
		fn func() error
	}{
		{"connect", func() error {
			c, err := net.DialTimeout("unix", filepath.Join(dir, "agm.sock"), 2*time.Second)
			if err == nil {
				_ = c.Close()
			}
			return err
		}},
		{"read_state.log", func() error { _, err := os.ReadFile(filepath.Join(dir, "state.log")); return err }},
		{"read_state.json", func() error { _, err := os.ReadFile(filepath.Join(dir, "state.json")); return err }},
		{"create_file", func() error {
			path := filepath.Join(dir, "guest-canary")
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if err == nil {
				_ = f.Close()
				_ = os.Remove(path)
			}
			return err
		}},
	}
	for _, tc := range foreign {
		err := tc.fn()
		t.Logf("FOREIGN op=%s success=%t err=%v", tc.op, err == nil, err)
		if err == nil {
			t.Errorf("foreign %s succeeded", tc.op)
		}
	}

	path := os.Getenv("AGM_SOCKET")
	d, err := Start(path, filepath.Dir(path))
	must(t, err)
	t.Cleanup(func() { _ = d.Close() })
	t.Log("OWN start=true")
	peer(t, path, "guest-sender")
	receiver := peer(t, path, "guest-reader")
	t.Log("OWN register=true")
	run := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		bin := os.Getenv("AGM_PROBE_EXE")
		require(t, filepath.IsAbs(bin), "no absolute fixture executable")
		out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput() // #nosec G204 -- Runner-built CLI in the fixture.
		require(t, err == nil, "%v: %v: %s", args, err, out)
		return string(out)
	}
	run("-as", "guest-sender", "send", "guest-reader", "from a standard account")
	require(t, bodies(receiver.inbox(nil)) == "from a standard account", "guest mail was not delivered")
	t.Log("OWN send=true")
	agents := run("list")
	require(t, strings.Contains(agents, "guest-sender") && strings.Contains(agents, "guest-reader"), "guest list: %q", agents)
	t.Log("OWN list=true")
}

func TestClientProbeCompaction(t *testing.T) {
	clientProbeMode(t, "defender")
	m := boot(t)
	d := m.d
	d.mu.Lock()
	defer d.mu.Unlock()
	old := compactAt
	compactAt = 1
	defer func() { compactAt = old }()
	a := &agent{Session: "fixture", Name: "fixture", Harness: "pi", State: "idle", Since: now(), LastHello: now()}
	for i := range 16 {
		a.Mail = append(a.Mail, &msg{ID: fmt.Sprintf("%016x", i), From: "fixture", At: now().UTC(), Body: strings.Repeat("x", 3000)})
	}
	d.agents[a.Session] = a
	const attempts = 2000
	failures := 0
	start := time.Now()
	for range attempts {
		seq := d.seq
		must(t, d.saveLocked(record{Agent: a}))
		d.snapSize = 0 // force each attempt through write, replace and truncate
		d.compactLocked(seq)
		if d.logSize != 0 {
			failures++
		}
	}
	t.Logf("DEFENDER mode=%s attempts=%d failed_compactions=%d elapsed=%s",
		os.Getenv("AGM_DEFENDER_MODE"), attempts, failures, time.Since(start).Round(time.Millisecond))
}

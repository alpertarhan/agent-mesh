package integrations

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

// TestAdapterScripts runs the JS adapter checks in testdata with node (>= 22.18 or 23.6,
// which run TypeScript natively), each against its own daemon.
func TestAdapterScripts(t *testing.T) {
	// CI must not stop running these checks unnoticed.
	unavailable := t.Skipf
	if os.Getenv("CI") != "" {
		unavailable = t.Fatalf
	}
	node, err := exec.LookPath("node")
	if err != nil {
		unavailable("node not found")
	}
	// Short path: unix socket paths are limited (~104 bytes on macOS).
	dir, err := os.MkdirTemp("/tmp", "agm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	probe := filepath.Join(dir, "probe.mts")
	if err := os.WriteFile(probe, []byte("const x: number = 1;\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, probe).CombinedOutput(); err != nil {
		unavailable("node cannot run TypeScript: %s", out)
	}

	for name, tc := range map[string]struct{ harness, file, script, mode string }{
		"pi":             {"pi", "agent-mesh.mts", "pi_check.mjs", ""},
		"omp-compaction": {"omp", "agent-mesh.mts", "pi_check.mjs", "compaction"},
		"opencode":       {"opencode", "tui.js", "opencode_check.mjs", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sock := filepath.Join(dir, name+".sock")
			d, err := mesh.Start(sock, filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { d.Close() })
			tg := Find(tc.harness)
			adapter := filepath.Join(dir, name+"-"+tc.file)
			if err := os.WriteFile(adapter, []byte(tg.Render("/nonexistent/agm")), 0o600); err != nil {
				t.Fatal(err)
			}
			script, _ := filepath.Abs(filepath.Join("testdata", tc.script))
			ctx, stop := context.WithTimeout(context.Background(), 60*time.Second)
			defer stop()
			cmd := exec.CommandContext(ctx, node, script, adapter, tc.mode, tc.harness)
			// Only pi and omp read AGM_BIN; it differs from the rendered path so a check can tell them apart.
			cmd.Env = append(os.Environ(), "AGM_SOCKET="+sock, "AGM_BIN=/override/agm", "AGM_NAME=")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			t.Logf("%s", out)
		})
	}
}

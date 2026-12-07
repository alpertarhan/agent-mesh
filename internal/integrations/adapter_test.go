package integrations

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

// TestAdapterScripts runs the JS adapter checks in testdata with node (>= 22.18 or 23.6,
// which run TypeScript natively), each against its own daemon.
func TestAdapterScripts(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("node cannot connect to a Unix socket on Windows; omp and OpenCode run the adapters on Bun there")
	}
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
	t.Cleanup(func() {
		if err := os.RemoveAll(dir); err != nil {
			t.Errorf("remove %s: %v", dir, err)
		}
	})
	probe := filepath.Join(dir, "probe.mts")
	if err := os.WriteFile(probe, []byte("const x: number = 1;\nconsole.log(process.execPath);\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	probeCmd := exec.Command(node, probe)
	probeCmd.Stdout, probeCmd.Stderr = &stdout, &stderr
	if err := probeCmd.Run(); err != nil {
		unavailable("node cannot run TypeScript: %v %s", err, stderr.String())
	}
	// The binary itself: the checks run with another HOME, which a shim may need to find node.
	node = strings.TrimSpace(stdout.String())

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
			t.Cleanup(func() {
				if err := d.Close(); err != nil {
					t.Errorf("stop the daemon: %v", err)
				}
			})
			tg := Find(tc.harness)
			adapter := filepath.Join(dir, name+"-"+tc.file)
			if err := os.WriteFile(adapter, []byte(tg.Render("/nonexistent/agm")), 0o600); err != nil {
				t.Fatal(err)
			}
			script, err := filepath.Abs(filepath.Join("testdata", tc.script))
			if err != nil {
				t.Fatal(err)
			}
			ctx, stop := context.WithTimeout(context.Background(), 60*time.Second)
			defer stop()
			cmd := exec.CommandContext(ctx, node, script, adapter, tc.mode, tc.harness)
			// A home of its own: an adapter that ignored AGM_SOCKET would reach the live mesh.
			// Only pi and omp read AGM_BIN, which differs from the rendered path so a check can tell them apart.
			home := filepath.Join(dir, name+"-home")
			if err := os.Mkdir(home, 0o700); err != nil {
				t.Fatal(err)
			}
			cmd.Env = append(os.Environ(), "HOME="+home, "AGM_SOCKET="+sock, "AGM_BIN=/override/agm", "AGM_NAME=")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			if !strings.Contains(string(out), "home "+home) {
				t.Fatalf("the check ran outside %s:\n%s", home, out)
			}
			t.Logf("%s", out)
		})
	}
}

// The binary's path goes into the adapters as a quoted string; a shell runs agm by name on Windows.
func TestRenderForTheShell(t *testing.T) {
	if !strings.Contains(skillDoc, windowsQuoteFrom) {
		t.Fatal("the Windows quoting rule no longer matches skill.md")
	}
	bin := `C:\Users\Ali Ağ\bin\agm.exe`
	for _, name := range []string{"omp", "opencode"} {
		if got := Find(name).Render(bin); !strings.Contains(got, strconv.Quote(bin)) {
			t.Fatalf("%s: the binary is not a quoted string", name)
		}
	}
	skill, claude := Find("skill").Render(bin), Find("claude-skill").Render(bin)
	if runtime.GOOS == "windows" {
		for _, doc := range []string{skill, claude} {
			if strings.Contains(doc, bin) || !strings.Contains(doc, "\nagm list ") || !strings.Contains(doc, windowsQuoteTo) {
				t.Fatalf("skill on Windows:\n%s", doc)
			}
		}
	} else if !strings.Contains(skill, "\n"+bin+" list ") || !strings.Contains(claude, "\n"+bin+" list ") || !strings.Contains(claude, windowsQuoteFrom+"\n") {
		t.Fatalf("skill:\n%s", skill)
	}
}

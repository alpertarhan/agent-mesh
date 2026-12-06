package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpencodeListEntry(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode")
	cfg := filepath.Join(dir, "cli.json")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(`{"plugins":["./herdr-opencode"],"theme":"x"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	read := func(p string) string {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	for range 2 {
		if err := opencodeInstall(home, "/opt/agm", true); err != nil {
			t.Fatal(err)
		}
	}
	if got := read(cfg); strings.Count(got, "./agent-mesh") != 1 || !strings.Contains(got, "./herdr-opencode") || !strings.Contains(got, `"theme": "x"`) {
		t.Fatalf("cli.json after install: %s", got)
	}
	if !strings.Contains(read(filepath.Join(dir, "agent-mesh", "tui.js")), "/opt/agm") {
		t.Fatal("plugin not rendered with the binary path")
	}
	if err := opencodeInstall(home, "", false); err != nil {
		t.Fatal(err)
	}
	if got := read(cfg); strings.Contains(got, "agent-mesh") || !strings.Contains(got, "./herdr-opencode") {
		t.Fatalf("cli.json after uninstall: %s", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "agent-mesh")); !os.IsNotExist(err) {
		t.Fatalf("plugin dir left behind: %v", err)
	}
}

func TestOpencodeRefusals(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "opencode")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(home, "real.json")
	if err := os.WriteFile(real, []byte(`{"plugins":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dir, "cli.json")); err != nil {
		t.Fatal(err)
	}
	if err := opencodeInstall(home, "/opt/agm", true); err == nil {
		t.Fatal("replaced a symlinked cli.json")
	}
	if b, _ := os.ReadFile(real); string(b) != `{"plugins":[]}` {
		t.Fatalf("symlink target changed: %s", b)
	}
	foreign := filepath.Join(dir, "agent-mesh", "tui.js")
	if _, err := os.Lstat(foreign); !os.IsNotExist(err) {
		t.Fatalf("refused cli.json left an installed plugin: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "cli.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(foreign), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(foreign, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, add := range []bool{true, false} {
		if err := opencodeInstall(home, "/opt/agm", add); err == nil {
			t.Fatalf("add=%v touched a foreign plugin", add)
		}
	}
	if b, _ := os.ReadFile(foreign); string(b) != "mine" {
		t.Fatalf("foreign plugin changed: %s", b)
	}
}

func TestPiExtensions(t *testing.T) {
	for _, c := range []struct{ name, dir string }{{"pi", ".pi"}, {"omp", ".omp"}} {
		home := t.TempDir()
		path := filepath.Join(home, c.dir, "agent", "extensions", "agent-mesh.ts")
		if err := installExtension(home, "/opt/agm", c.name, true); err != nil {
			t.Fatal(err)
		}
		if b, _ := os.ReadFile(path); !strings.Contains(string(b), "MESH_INTEGRATION_ID="+c.name+"\n") || !strings.Contains(string(b), "/opt/agm") {
			t.Fatalf("%s: unexpected extension", c.name)
		}
		if err := installExtension(home, "", c.name, false); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s: left behind: %v", c.name, err)
		}
		if err := os.WriteFile(path, []byte("// mine"), 0o644); err != nil {
			t.Fatal(err)
		}
		if installExtension(home, "/opt/agm", c.name, true) == nil || installExtension(home, "", c.name, false) == nil {
			t.Fatalf("%s: touched a foreign file", c.name)
		}
	}
}

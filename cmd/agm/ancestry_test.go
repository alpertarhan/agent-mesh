package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseStat(t *testing.T) {
	for _, c := range []struct {
		data string
		comm string
		ppid int
		ok   bool
	}{
		{"4242 (My (cool) app) S 1 4242 4242 0 -1 4194304 12345", "My (cool) app", 1, true},
		{"7 (pi) R 99 7 7 0", "pi", 99, true},
		{"7 (node) S", "", 0, false},
		{"7 no parentheses", "", 0, false},
		{"7 x) S 1", "", 0, false},
	} {
		comm, ppid, ok := parseStat([]byte(c.data))
		if comm != c.comm || ppid != c.ppid || ok != c.ok {
			t.Errorf("parseStat(%q) = %q, %d, %v; want %q, %d, %v", c.data, comm, ppid, ok, c.comm, c.ppid, c.ok)
		}
	}
}

// The real table keeps an ordinary parent, which is older than its child.
func TestProcessTableKeepsTheParent(t *testing.T) {
	if _, parent, ok := processTable()(os.Getpid()); !ok || parent != os.Getppid() {
		t.Fatalf("parent of this test = %d, %v; want %d", parent, ok, os.Getppid())
	}
}

// A hook started through Scoop's shim, which exits at once, registers the harness above it.
func TestHarnessPIDSkipsTheShim(t *testing.T) {
	table := processTable
	t.Cleanup(func() { processTable = table })
	processTable = func() func(int) (string, int, bool) {
		return func(pid int) (string, int, bool) {
			switch pid {
			case os.Getppid():
				return "agm", 4242, true
			case 4242:
				return "claude", 1, true
			}
			return "", 0, false
		}
	}
	if got := harnessPID(); got != 4242 {
		t.Fatalf("harnessPID() = %d, want the harness above the shim", got)
	}
}

func TestProcessTableUsesSystemPS(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS process lookup")
	}
	dir := t.TempDir()
	fake := filepath.Join(dir, "ps")
	writeFixture(t, fake, "#!/bin/sh\nexit 0\n", 0o700)
	t.Setenv("PATH", dir)
	if _, parent, ok := processTable()(os.Getpid()); !ok || parent != os.Getppid() {
		t.Fatalf("system process lookup returned parent %d, %v; want %d", parent, ok, os.Getppid())
	}
}

func TestParsePS(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix ps parser")
	}
	const sample = `
   1     0 /sbin/launchd
 100     1 /Applications/Visual Studio Code.app/Contents/MacOS/Electron
 200   100 -zsh
 300   200 /usr/local/bin/claude
 malformed line
 400 notanumber foo
 500 400
`
	procs := parsePS([]byte(sample))
	for pid, want := range map[int]unixProc{
		1:   {name: "launchd", parent: 0},
		100: {name: "Electron", parent: 1},
		200: {name: "-zsh", parent: 100},
		300: {name: "claude", parent: 200},
	} {
		if got, ok := procs[pid]; !ok || got != want {
			t.Errorf("pid %d: got %+v (ok=%v), want %+v", pid, got, ok, want)
		}
	}
	for _, bad := range []int{400, 500} {
		if _, ok := procs[bad]; ok {
			t.Errorf("unexpected entry for malformed pid %d", bad)
		}
	}
	// Verify real `ps -eo pid=,ppid=,comm=` parses this test process cleanly.
	if b, err := exec.Command("ps", "-eo", "pid=,ppid=,comm=").Output(); err == nil {
		live := parsePS(b)
		if got, ok := live[os.Getpid()]; !ok || got.parent != os.Getppid() {
			t.Fatalf("live ps snapshot for pid %d: got %+v (ok=%v), want ppid %d", os.Getpid(), got, ok, os.Getppid())
		}
	}
}

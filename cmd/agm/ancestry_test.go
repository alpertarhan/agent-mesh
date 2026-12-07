package main

import (
	"os"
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

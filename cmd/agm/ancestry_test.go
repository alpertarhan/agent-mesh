package main

import "testing"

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

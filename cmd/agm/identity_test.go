package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// A -as value (also $AGM_SESSION) may not be the name or the prefix of a listed
// session: saying hello with it would register a second session that then takes that
// session's mail. A new id, which adapters register with their first hello, is still
// accepted, and a hook registers its harness's own id whatever it spells.
func TestGivenNameIsRefused(t *testing.T) {
	b, _ := testBroker(t)
	real := "01a0e8cf-1111-7000-8000-000000000001"
	b.Hello(broker.SessionInfo{ID: real, Name: "bob"}, nil, false, false)
	for _, as := range []string{"bob", "01a0e8cf"} {
		if _, stderr, code := agm(t, as, "inbox"); code == 0 || !strings.Contains(stderr, "pass its id") {
			t.Fatalf("-as %s: code %d, %q", as, code, stderr)
		}
	}
	if list := b.List(); len(list) != 1 {
		t.Fatalf("a second session was registered: %+v", list)
	}

	fresh := "01a0e8cf-2222-7000-8000-000000000002"
	if _, stderr, code := agm(t, fresh, "hello"); code != 0 {
		t.Fatalf("a new id is refused: %d %q", code, stderr)
	}
	if _, stderr, code := agm(t, real, "inbox"); code != 0 {
		t.Fatalf("its own id is refused: %d %q", code, stderr)
	}

	// A hook's hello carries the id its harness chose, not a typed value: no check there,
	// even when it spells another session's name.
	b.Hello(broker.SessionInfo{ID: "x-1", Name: "carol"}, nil, false, false)
	c, err := helloAs("carol", broker.SessionInfo{Harness: "pi"}, false, false, "")
	if err != nil {
		t.Fatalf("hook hello: %v", err)
	}
	c.nc.Close()
	var ids []string
	for _, s := range b.List() {
		ids = append(ids, s.ID)
	}
	if want := []string{"01a0e8cf-1111-7000-8000-000000000001", "01a0e8cf-2222-7000-8000-000000000002", "carol", "x-1"}; !slices.Equal(ids, want) {
		t.Fatalf("sessions %v, want %v", ids, want)
	}
}

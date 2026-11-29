package broker

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReportsToSetClearValidationAndPersistence(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	hello(t, b, "a", "alice")
	hello(t, b, "b", "bob")
	hello(t, b, "c", "carol")
	lead := func(bb *Broker, id string) string {
		t.Helper()
		info, err := bb.Resolve(id)
		if err != nil {
			t.Fatal(err)
		}
		return info.ReportsTo
	}
	if err := b.SetReportsTo("a", "b"); err != nil || lead(b, "a") != "b" {
		t.Fatalf("set: %v %q", err, lead(b, "a"))
	}
	if err := b.SetReportsTo("a", "b"); err != nil {
		t.Fatalf("setting the same lead again: %v", err)
	}
	for _, tc := range []struct{ id, to, code string }{
		{"a", "a", CodeBadRequest},
		{"a", "nobody", CodeNotRegistered},
		{"ghost", "b", CodeNotRegistered},
		{"a", "x\ny", CodeBadRequest},
		{"a", strings.Repeat("x", 257), CodeBadRequest},
	} {
		if err := b.SetReportsTo(tc.id, tc.to); code(err) != tc.code {
			t.Errorf("SetReportsTo(%q, %q) = %v, want %s", tc.id, tc.to, err, tc.code)
		}
	}
	if err := b.SetReportsTo("b", "c"); err != nil {
		t.Fatal(err)
	}
	err = b.SetReportsTo("c", "a") // a -> b -> c -> a
	if code(err) != CodeReportCycle || !strings.Contains(err.Error(), "c -> a -> b -> c") {
		t.Fatalf("cycle: %v", err)
	}
	if lead(b, "c") != "" {
		t.Fatal("a refused cycle was stored")
	}
	restored, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	if lead(restored, "a") != "b" || lead(restored, "b") != "c" {
		t.Fatal("reports_to did not survive a restart")
	}
	if err := b.SetReportsTo("a", ""); err != nil || lead(b, "a") != "" {
		t.Fatalf("clear: %v %q", err, lead(b, "a"))
	}
	if err := b.SetReportsTo("a", ""); err != nil {
		t.Fatalf("clearing an unset lead: %v", err)
	}
}

func TestReportsToClearedWhenLeadIsRemoved(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	hello(t, b, "a", "alice")
	hello(t, b, "b", "bob")
	hello(t, b, "c", "carol")
	for _, id := range []string{"a", "c"} {
		if err := b.SetReportsTo(id, "b"); err != nil {
			t.Fatal(err)
		}
	}
	b.Bye("b")
	for _, id := range []string{"a", "c"} {
		if info, _ := b.Resolve(id); info.ReportsTo != "" {
			t.Fatalf("%s still reports to a removed lead", id)
		}
	}
	restored, _ := New(DefaultLimits(), spool)
	if info, _ := restored.Resolve("a"); info.ReportsTo != "" {
		t.Fatal("the cleared label came back after a restart")
	}
}

func TestReportsToClearedBySweep(t *testing.T) {
	now := time.Now()
	b := newBroker(t, nil)
	b.now = func() time.Time { return now }
	hello(t, b, "d", "dora")
	hello(t, b, "e", "eve")
	if err := b.SetReportsTo("e", "d"); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.sessions["d"].subs = nil
	b.sessions["d"].info.PID = 0
	b.mu.Unlock()
	b.now = func() time.Time { return now.Add(2 * b.lim.MailTTL) }
	b.mu.Lock()
	b.sessions["e"].info.LastSeen = b.now() // eve stays fresh
	b.mu.Unlock()
	if gone := b.Sweep(); len(gone) != 1 || gone[0] != "d" {
		t.Fatalf("sweep removed %v, want [d]", gone)
	}
	if info, _ := b.Resolve("e"); info.ReportsTo != "" {
		t.Fatal("sweep left a label pointing at a removed session")
	}
}

func TestReportToOpAfterHello(t *testing.T) {
	_, sock, _ := served(t)
	c := dialRaw(t, sock)
	if e := c.askErr(t, "{\"id\":1,\"op\":\"report_to\",\"lead\":\"b\"}"); e.Code != CodeNotRegistered {
		t.Fatalf("before hello: %+v", e)
	}
	c.ask(t, rawHelloA)
	b := dialRaw(t, sock)
	b.ask(t, strings.Replace(rawHelloA, "\"a\",\"name\":\"alice\"", "\"b\",\"name\":\"bob\"", 1))
	c.ask(t, "{\"id\":2,\"op\":\"report_to\",\"lead\":\"b\"}")
	line := c.ask(t, "{\"id\":3,\"op\":\"resolve\",\"to\":\"a\"}")
	if !strings.Contains(line, "\"reports_to\":\"b\"") {
		t.Fatalf("resolve: %s", line)
	}
	if e := c.askErr(t, "{\"id\":4,\"op\":\"report_to\",\"lead\":\"a\"}"); e.Code != CodeBadRequest {
		t.Fatalf("self: %+v", e)
	}
}

func TestStudioWatchSeesReportsTo(t *testing.T) {
	b, sock, _ := served(t)
	hello(t, b, "b", "bob")
	w := dialPing(t, sock)
	w.ask(t, protocolLine)
	w.ask(t, "{\"id\":2,\"op\":\"studio_watch\"}")
	pinged := func(want bool, step string) {
		t.Helper()
		if line := w.line(400 * time.Millisecond); (line != "") != want {
			t.Fatalf("after %s: line %q, want ping %v", step, line, want)
		}
	}
	a := dialRaw(t, sock)
	a.ask(t, rawHelloA)
	pinged(true, "hello")
	a.ask(t, "{\"id\":2,\"op\":\"report_to\",\"lead\":\"b\"}")
	pinged(true, "report_to")
	a.ask(t, "{\"id\":3,\"op\":\"report_to\",\"lead\":\"b\"}")
	pinged(false, "the same lead again")
	a.ask(t, "{\"id\":4,\"op\":\"report_to\",\"lead\":\"\"}")
	pinged(true, "a clear")
}

// The lead key must not shadow the embedded SendReq.To: a send still names its target.
func TestSendKeepsToWhileLeadFieldExists(t *testing.T) {
	var req Request
	if err := json.Unmarshal([]byte(`{"id":1,"op":"send","to":"bob","text":"hi","lead":"x"}`), &req); err != nil {
		t.Fatal(err)
	}
	if req.SendReq.To != "bob" || req.Lead != "x" {
		t.Fatalf("to=%q lead=%q", req.SendReq.To, req.Lead)
	}
	b, sock, _ := served(t)
	hello(t, b, "b", "bob")
	a := dialRaw(t, sock)
	a.ask(t, rawHelloA)
	line := a.ask(t, `{"id":2,"op":"send","to":"bob","text":"hi"}`)
	if !strings.Contains(line, `"to":"b"`) {
		t.Fatalf("send over the socket: %s", line)
	}
}

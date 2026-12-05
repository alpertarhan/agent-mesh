package broker

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestReportsToSetClearValidationAndPersistence(t *testing.T) {
	b, spool := threeSessions(t)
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
	err := b.SetReportsTo("c", "a") // a -> b -> c -> a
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

func TestLeadByeKeepsReportingLines(t *testing.T) {
	b, spool := threeSessions(t)
	for _, id := range []string{"a", "c"} {
		if err := b.SetReportsTo(id, "b"); err != nil {
			t.Fatal(err)
		}
	}
	b.Bye("b") // b has no labels of its own, but a and c report to it
	if info, err := b.Resolve("b"); err != nil || info.PID != 0 || info.Live {
		t.Fatalf("a lead that said bye must stay as an offline row: %+v %v", info, err)
	}
	if _, err := b.Send("a", SendReq{To: "b", Text: "for the lead"}, nil); err != nil {
		t.Fatalf("mail to a lead that said bye: %v", err)
	}
	if in, _ := b.Inbox("b"); len(in) != 1 {
		t.Fatalf("mail to a lead that said bye was not queued: %v", in)
	}
	for _, id := range []string{"a", "c"} {
		if info, _ := b.Resolve(id); info.ReportsTo != "b" {
			t.Fatalf("%s lost its reporting line when its lead said bye", id)
		}
	}
	restored, _ := New(DefaultLimits(), spool)
	if info, _ := restored.Resolve("a"); info.ReportsTo != "b" {
		t.Fatal("the reporting line did not survive a restart")
	}
	hello(t, b, "b", "bob")
	if info, _ := b.Resolve("a"); info.ReportsTo != "b" {
		t.Fatal("the tree did not come back when the lead said hello again")
	}
}

func TestLabeledSessionKeepsLabelsAcrossBye(t *testing.T) {
	b, spool := threeSessions(t)
	if err := b.SetReportsTo("a", "b"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetTask("a", &TaskInfo{Summary: "acme-api-fix"}); err != nil {
		t.Fatal(err)
	}
	if err := b.SetRole("a", &RoleInfo{Name: "reviewer", Description: "reviews acme PRs"}); err != nil {
		t.Fatal(err)
	}
	b.Bye("a")
	info, err := b.Resolve("a")
	if err != nil || info.PID != 0 || info.Live {
		t.Fatalf("a labeled session must stay as an offline row: %+v %v", info, err)
	}
	restored, _ := New(DefaultLimits(), spool)
	hello(t, restored, "a", "alice")
	info, _ = restored.Resolve("a")
	if info.ReportsTo != "b" || info.Task == nil || info.Task.Summary != "acme-api-fix" || info.Role == nil || info.Role.Name != "reviewer" {
		t.Fatalf("labels after bye, restart and hello: %+v", info)
	}
}

func TestUnlabeledSessionIsRemovedAtBye(t *testing.T) {
	b, _ := threeSessions(t)
	b.Bye("c")
	if _, err := b.Resolve("c"); code(err) != CodeUnknownTarget {
		t.Fatalf("an unlabeled session without mail stays after bye: %v", err)
	}
}

// After a reboot nobody says bye: the sweep must keep an unlabeled lead (and its lead)
// while a kept session reports to it.
func TestSweepKeepsTheLeadOfAKeptSession(t *testing.T) {
	now := time.Now()
	b := newBroker(t, nil)
	b.now = func() time.Time { return now }
	b.alive = func(int) bool { return false }
	for _, id := range []string{"top", "lead", "worker", "loose"} {
		b.Hello(SessionInfo{ID: id, PID: 200}, nil, false, false)
	}
	if err := b.SetReportsTo("lead", "top"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetReportsTo("worker", "lead"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetTask("worker", &TaskInfo{Summary: "acme"}); err != nil {
		t.Fatal(err)
	}
	if gone := b.Sweep(); !slices.Equal(gone, []string{"loose"}) {
		t.Fatalf("sweep removed %v, want [loose]", gone)
	}
	if info, _ := b.Resolve("worker"); info.ReportsTo != "lead" {
		t.Fatal("the worker lost its reporting line")
	}
	if _, err := b.Resolve("top"); err != nil {
		t.Fatalf("the lead's lead was removed: %v", err)
	}
	now = now.Add(2 * b.lim.MailTTL)
	gone := b.Sweep()
	slices.Sort(gone)
	if !slices.Equal(gone, []string{"lead", "top", "worker"}) {
		t.Fatalf("after MailTTL removed %v, want all three", gone)
	}
}

func TestSweepRemovesLabeledOfflineRowAfterMailTTL(t *testing.T) {
	now := time.Now()
	b := newBroker(t, nil)
	b.now = func() time.Time { return now }
	b.alive = func(int) bool { return false }
	hello(t, b, "lead", "lead")
	hello(t, b, "w", "worker")
	b.Hello(SessionInfo{ID: "dead", PID: 200}, nil, false, false) // process gone, labeled below
	for _, id := range []string{"w", "dead"} {
		if err := b.SetTask(id, &TaskInfo{Summary: "acme"}); err != nil {
			t.Fatal(err)
		}
	}
	b.Bye("w")
	now = now.Add(b.lim.IdleTTL)
	for _, id := range b.Sweep() {
		if id == "w" || id == "dead" {
			t.Fatalf("sweep removed labeled row %s before MailTTL", id)
		}
	}
	now = now.Add(b.lim.MailTTL)
	gone := b.Sweep()
	slices.Sort(gone)
	if !slices.Equal(gone, []string{"dead", "w"}) {
		t.Fatalf("after MailTTL removed %v, want [dead w]", gone)
	}
}

func TestSweepKeepsALeadWhileAWorkerReportsToIt(t *testing.T) {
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
	if gone := b.Sweep(); len(gone) != 0 {
		t.Fatalf("sweep removed %v while eve reports to dora", gone)
	}
	if info, _ := b.Resolve("e"); info.ReportsTo != "d" {
		t.Fatal("sweep cleared eve's reporting line")
	}
	if err := b.SetReportsTo("e", ""); err != nil {
		t.Fatal(err)
	}
	if gone := b.Sweep(); len(gone) != 1 || gone[0] != "d" {
		t.Fatalf("sweep removed %v, want [d] once nobody reports to it", gone)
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
	_, pinged := watched(t, sock)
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
	if req.To != "bob" || req.Lead != "x" {
		t.Fatalf("to=%q lead=%q", req.To, req.Lead)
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

// The lead is reports_to, else the spawner, as agm list -tree reads it: a spawner that then reports to
// what it spawned is in a cycle with it, and is refused.
func TestReportsToRefusesACycleThroughTheSpawner(t *testing.T) {
	b, err := New(DefaultLimits(), filepath.Join(t.TempDir(), "spool.json"))
	if err != nil {
		t.Fatal(err)
	}
	hello(t, b, "lead", "lead")
	if _, _, err := b.Spawn("lead", "worker"); err != nil {
		t.Fatal(err)
	}
	hello(t, b, "worker", "worker")
	if err := b.SetReportsTo("lead", "worker"); code(err) != CodeReportCycle {
		t.Fatalf("lead spawned worker, so lead cannot report to it: %v", err)
	}
	if err := b.SetReportsTo("worker", "lead"); err != nil {
		t.Fatalf("what the spawner leads is no cycle: %v", err)
	}
}

// threeSessions is a broker on a spool file, with alice, bob and carol said hello.
func threeSessions(t *testing.T) (*Broker, string) {
	t.Helper()
	spool := filepath.Join(t.TempDir(), "spool.json")
	b, err := New(DefaultLimits(), spool)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range [][2]string{{"a", "alice"}, {"b", "bob"}, {"c", "carol"}} {
		hello(t, b, s[0], s[1])
	}
	return b, spool
}

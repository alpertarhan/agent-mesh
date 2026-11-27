package broker

import (
	"bufio"
	"encoding/json"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// rawConn is one raw client connection; ask writes a request line and reads whole
// response lines.
type rawConn struct {
	nc net.Conn
	sc *bufio.Scanner
}

func dialRaw(t *testing.T, sock string) *rawConn {
	t.Helper()
	nc, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	sc := bufio.NewScanner(nc)
	sc.Buffer(make([]byte, 64<<10), MaxFrame)
	return &rawConn{nc: nc, sc: sc}
}

func (w *rawConn) ask(t *testing.T, req string) string {
	t.Helper()
	if _, err := w.nc.Write([]byte(req + "\n")); err != nil {
		t.Fatal(err)
	}
	w.nc.SetReadDeadline(time.Now().Add(2 * time.Second))
	if !w.sc.Scan() {
		t.Fatalf("no answer to %s", req)
	}
	return w.sc.Text()
}

func (w *rawConn) askErr(t *testing.T, req string) *Error {
	t.Helper()
	var resp struct {
		Error *Error `json:"error"`
	}
	if err := json.Unmarshal([]byte(w.ask(t, req)), &resp); err != nil || resp.Error == nil {
		t.Fatalf("%s: wanted an error, got a result", req)
	}
	return resp.Error
}

// quoted is s as it appears between JSON quotes, e.g. a key.
func quoted(s string) string { return "\"" + s + "\"" }

// The snapshot is metadata only, also on the wire, and it binds nothing: the caller
// stays anonymous, no session appears, and the spool does not grow.
func TestTrafficIsMetadataOnlyAndBindsNothing(t *testing.T) {
	b, sock, spool := served(t)
	hello(t, b, "a", "secret-name-a")
	hello(t, b, "b", "secret-name-b")
	q, err := b.Send("a", SendReq{To: "b", Text: "secret-body", ExpectsReply: true, Attachments: []Attachment{
		{Type: "ref", Name: "secret-title.md", Path: "/secret/path/secret-title.md"},
		{Type: "snippet", Name: "secret-snippet", Content: "secret-content", Language: "go"},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send("b", SendReq{To: "a", Text: "secret-answer", ReplyTo: q.ID}, nil); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(spool)
	if err != nil {
		t.Fatal(err)
	}

	w := dialRaw(t, sock)
	if line := w.ask(t, protocolLine); !strings.Contains(line, quoted("studio_traffic")+":1") {
		t.Fatalf("protocol result lacks studio_traffic: %s", line)
	}
	line := w.ask(t, "{\"id\":2,\"op\":\"studio_traffic\"}") // this connection never says hello
	for _, leak := range []string{"secret-", "/secret/path/"} {
		if strings.Contains(line, leak) {
			t.Fatalf("traffic leaks %q: %s", leak, line)
		}
	}
	var resp struct {
		ID     int64            `json:"id"`
		Result []map[string]any `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil || resp.ID != 2 || len(resp.Result) != 2 {
		t.Fatalf("traffic: %v %s", err, line)
	}
	want := []string{"at", "expects_reply", "from", "id", "reply_to", "to"}
	for i, e := range resp.Result {
		if keys := slices.Sorted(maps.Keys(e)); !slices.Equal(keys, want) {
			t.Fatalf("entry %d has keys %v, want exactly %v", i, keys, want)
		}
	}
	first, answer := resp.Result[0], resp.Result[1]
	if first["id"] != q.ID || first["from"] != "a" || first["to"] != "b" || first["expects_reply"] != true || first["reply_to"] != "" || first["at"] != q.At.Format(time.RFC3339Nano) {
		t.Fatalf("question: %v", first)
	}
	if answer["from"] != "b" || answer["to"] != "a" || answer["reply_to"] != q.ID || answer["expects_reply"] != false {
		t.Fatalf("answer: %v", answer)
	}

	if e := w.askErr(t, "{\"id\":3,\"op\":\"send\",\"to\":\"b\",\"text\":\"x\"}"); e.Code != CodeNotRegistered {
		t.Fatalf("a connection that read traffic can send: %+v", e)
	}
	if line := w.ask(t, "{\"id\":4,\"op\":\"studio_traffic\",\"session\":{\"id\":\"studio\",\"name\":\"x\"}}"); !strings.Contains(line, quoted("id")+":4") || strings.Contains(line, quoted("error")) {
		t.Fatalf("traffic with a session object: %s", line)
	}
	if e := w.askErr(t, "{\"id\":5,\"op\":\"inbox\"}"); e.Code != CodeNotRegistered {
		t.Fatalf("the session object bound the connection: %+v", e)
	}
	if list := b.List(); len(list) != 2 {
		t.Fatalf("a session appeared: %+v", list)
	}
	if after, _ := os.ReadFile(spool); string(after) != string(before) {
		t.Fatal("reading traffic wrote the spool")
	}
}

func TestTrafficCarriesSeenAtOnlyOnceMarked(t *testing.T) {
	b := newBroker(t, nil)
	hello(t, b, "a", "alice")
	hello(t, b, "b", "bob")
	m, err := b.Send("a", SendReq{To: "b", Text: "x"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := json.Marshal(b.Traffic()); strings.Contains(string(data), "seen_at") {
		t.Fatalf("seen_at before it was marked: %s", data)
	}
	if _, err := b.Track("a", m.ID, true); code(err) != CodeUnknownMsg { // only the recipient may
		t.Fatalf("the sender marked the message seen: %v", err)
	}
	if b.Traffic()[0].SeenAt != nil {
		t.Fatal("the sender's attempt marked the message seen")
	}
	if _, err := b.Track("b", m.ID, true); err != nil {
		t.Fatal(err)
	}
	if seen := b.Traffic()[0].SeenAt; seen == nil || !seen.Equal(*b.evidence[m.ID].SeenAt) {
		t.Fatalf("seen_at %v, evidence %v", seen, b.evidence[m.ID].SeenAt)
	}
}

// The snapshot is the newest TrafficMax of what history retains, oldest first, the
// same after a restart, and never larger than one frame.
func TestTrafficIsTheNewestCappedAndRetained(t *testing.T) {
	spool := filepath.Join(t.TempDir(), "spool.json")
	lim := DefaultLimits()
	lim.SendBurst, lim.MailboxCap = 1000, 1e6
	b, err := New(lim, spool)
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("a", 256) // the longest id hello takes
	hello(t, b, long, "alice")
	hello(t, b, "b", "bob")
	if got := b.Traffic(); len(got) != 0 {
		t.Fatalf("traffic before any mail: %+v", got)
	}
	var ids []string
	for range TrafficMax + 10 {
		m, err := b.Send(long, SendReq{To: "b", Text: "x"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	got := b.Traffic()
	if len(got) != TrafficMax || got[0].ID != ids[10] || got[TrafficMax-1].ID != ids[TrafficMax+9] {
		t.Fatalf("%d entries, first %s, last %s", len(got), got[0].ID, got[TrafficMax-1].ID)
	}
	for i := 1; i < len(got); i++ {
		if got[i].At.Before(got[i-1].At) {
			t.Fatalf("entry %d is older than the one before it", i)
		}
	}
	data, err := json.Marshal(Response{ID: 1, Result: got})
	if err != nil || len(data) >= MaxFrame {
		t.Fatalf("%d bytes: %v", len(data), err)
	}

	restored, err := New(lim, spool)
	if err != nil {
		t.Fatal(err)
	}
	// Compare what a client sees: an instant read from memory and the same instant read
	// from the spool are equal, but not as Go values (monotonic clock reading).
	again, _ := json.Marshal(restored.Traffic())
	want, _ := json.Marshal(got)
	if string(again) != string(want) {
		t.Fatalf("traffic changed over a restart:\n%s\n%s", again, want)
	}
}

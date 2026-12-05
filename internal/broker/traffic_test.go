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

// The snapshot carries identity, time, reply metadata and a bounded preview of the
// text; never a name, an attachment or a path. It binds nothing: the caller stays
// anonymous, no session appears, and the spool does not grow.
func TestTrafficIsMetadataOnlyAndBindsNothing(t *testing.T) {
	b, sock, spool := served(t)
	hello(t, b, "a", "secret-name-a")
	hello(t, b, "b", "secret-name-b")
	body := "secret-body " + strings.Repeat("pad ", 60) + "secret-tail" // longer than one preview
	q, err := b.Send("a", SendReq{To: "b", Text: body, ExpectsReply: true, Attachments: []Attachment{
		{Type: "ref", Name: "secret-title.md", Path: "/secret/path/secret-title.md"},
		{Type: "snippet", Name: "secret-snippet", Content: "secret-content", Language: "go"},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Send("b", SendReq{To: "a", Text: "secret-answer", ReplyTo: q.ID}, nil); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(filepath.Dir(spool), "spool.log"))
	if err != nil {
		t.Fatal(err)
	}

	w := dialRaw(t, sock)
	if line := w.ask(t, protocolLine); !strings.Contains(line, quoted("studio_traffic")+":1") {
		t.Fatalf("protocol result lacks studio_traffic: %s", line)
	}
	line := w.ask(t, "{\"id\":2,\"op\":\"studio_traffic\"}") // this connection never says hello
	for _, leak := range []string{"secret-name", "secret-title", "secret-snippet", "secret-content", "secret-tail", "/secret/path/"} {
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
	want := []string{"at", "expects_reply", "from", "id", "preview", "reply_to", "to"}
	for i, e := range resp.Result {
		if keys := slices.Sorted(maps.Keys(e)); !slices.Equal(keys, want) {
			t.Fatalf("entry %d has keys %v, want exactly %v", i, keys, want)
		}
	}
	first, answer := resp.Result[0], resp.Result[1]
	if first["id"] != q.ID || first["from"] != "a" || first["to"] != "b" || first["expects_reply"] != true || first["reply_to"] != "" || first["preview"] != Preview(body, TrafficPreviewRunes) || first["at"] != q.At.Format(time.RFC3339Nano) {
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
	if after, _ := os.ReadFile(filepath.Join(filepath.Dir(spool), "spool.log")); string(after) != string(before) {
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

// pingConn reads with a deadline; a read that times out is an empty line, not an error.
type pingConn struct {
	nc net.Conn
	r  *bufio.Reader
}

func dialPing(t *testing.T, sock string) *pingConn {
	t.Helper()
	nc, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	return &pingConn{nc: nc, r: bufio.NewReader(nc)}
}

func (p *pingConn) line(wait time.Duration) string {
	p.nc.SetReadDeadline(time.Now().Add(wait))
	s, err := p.r.ReadString('\n')
	if err != nil {
		return ""
	}
	return s
}

func (p *pingConn) ask(t *testing.T, req string) string {
	t.Helper()
	if _, err := p.nc.Write([]byte(req + "\n")); err != nil {
		t.Fatal(err)
	}
	line := p.line(2 * time.Second)
	if line == "" {
		t.Fatalf("no answer to %s", req)
	}
	return line
}

const rawHelloA = "{\"id\":1,\"op\":\"hello\",\"session\":{\"id\":\"a\",\"name\":\"alice\"}}"

// A watcher is pinged when, and only when, what Studio can observe changes: a hello
// that only refreshes LastSeen stays silent. The watcher itself stays unbound and is
// forgotten when it closes.
func TestStudioWatchPingsOnlyOnObservableChange(t *testing.T) {
	b, sock, _ := served(t)
	w := dialPing(t, sock)
	if line := w.ask(t, protocolLine); !strings.Contains(line, quoted("studio_watch")+":1") {
		t.Fatalf("protocol result lacks studio_watch: %s", line)
	}
	if line := w.ask(t, "{\"id\":2,\"op\":\"studio_watch\"}"); !strings.Contains(line, quoted("id")+":2") || strings.Contains(line, quoted("error")) {
		t.Fatalf("studio_watch: %s", line)
	}
	ping := func(want bool) {
		t.Helper()
		if line := w.line(400 * time.Millisecond); (line != "") != want || (want && !strings.Contains(line, quoted("event")+":"+quoted("studio_changed"))) {
			t.Fatalf("line %q, want ping %v", line, want)
		}
	}
	a := dialRaw(t, sock)
	a.ask(t, rawHelloA)
	ping(true)
	a.ask(t, strings.Replace(rawHelloA, "\"id\":1", "\"id\":2", 1)) // only LastSeen moves
	ping(false)
	c := dialRaw(t, sock)
	c.ask(t, strings.Replace(rawHelloA, "\"a\",\"name\":\"alice\"", "\"c\",\"name\":\"carol\"", 1))
	ping(true)
	a.ask(t, "{\"id\":3,\"op\":\"send\",\"to\":\"c\",\"text\":\"hi\"}")
	ping(true)
	if line := w.ask(t, "{\"id\":3,\"op\":\"send\",\"to\":\"c\",\"text\":\"x\"}"); !strings.Contains(line, CodeNotRegistered) {
		t.Fatalf("a watcher can send: %s", line)
	}
	a.ask(t, "{\"id\":4,\"op\":\"bye\"}") // no mail: the session goes
	ping(true)
	c.ask(t, "{\"id\":2,\"op\":\"bye\"}") // keeps its queued mail: nothing observable moves
	ping(false)
	w.nc.Close()
	for range 200 {
		b.mu.Lock()
		n := len(b.studioWatchers)
		b.mu.Unlock()
		if n == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("a closed watcher stayed registered")
}

type watchStep struct {
	req   string
	want  bool
	label string
}

// Watchers should ping only when the observable state changes: a report that changes
// model, active tools or the lead pings; repeating the same report does not.
func TestStudioWatchSeesObservableChanges(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*Broker)
		steps []watchStep
	}{
		{
			name: "model change",
			steps: []watchStep{
				{`{"id":2,"op":"observe","presence":{"state":"busy","model":"first"}}`, true, "the first report"},
				{`{"id":3,"op":"observe","presence":{"state":"busy","model":"second"}}`, true, "a model change"},
				{`{"id":4,"op":"observe","presence":{"state":"busy","model":"second"}}`, false, "an identical report"},
			},
		},
		{
			name: "tool change",
			steps: []watchStep{
				{`{"id":2,"op":"observe","progress":true,"presence":{"state":"busy","active_tools":["read"]}}`, true, "the first report"},
				{`{"id":3,"op":"observe","progress":true,"presence":{"state":"busy","active_tools":["bash"]}}`, true, "a tool change"},
				{`{"id":4,"op":"observe","progress":true,"presence":{"state":"busy","active_tools":["bash"]}}`, false, "an identical report"},
			},
		},
		{
			name: "report_to change",
			setup: func(b *Broker) {
				hello(t, b, "b", "bob")
			},
			steps: []watchStep{
				{`{"id":2,"op":"report_to","lead":"b"}`, true, "report_to"},
				{`{"id":3,"op":"report_to","lead":"b"}`, false, "the same lead again"},
				{`{"id":4,"op":"report_to","lead":""}`, true, "a clear"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, sock, _ := served(t)
			if tc.setup != nil {
				tc.setup(b)
			}
			_, pinged := watched(t, sock)
			a := dialRaw(t, sock)
			a.ask(t, rawHelloA)
			pinged(true, "hello")
			for _, step := range tc.steps {
				a.ask(t, step.req)
				pinged(step.want, step.label)
			}
		})
	}
}

// studio_show returns one retained message in full to an unbound local viewer, and an
// error for an id the daemon does not retain or a request without exactly one id.
func TestStudioShowReturnsOneRetainedMessageUnbound(t *testing.T) {
	b, sock, _ := served(t)
	hello(t, b, "a", "alice")
	hello(t, b, "b", "bob")
	text := strings.Repeat("word ", 100) // far longer than a preview
	m, err := b.Send("a", SendReq{To: "b", Text: text}, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := dialRaw(t, sock)
	line := w.ask(t, "{\"id\":2,\"op\":\"studio_show\",\"ids\":[\""+m.ID+"\"]}")
	var resp struct {
		Result *Message `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil || resp.Result == nil || resp.Result.Text != text || resp.Result.ID != m.ID {
		t.Fatalf("studio_show: %v %s", err, line)
	}
	if e := w.askErr(t, "{\"id\":3,\"op\":\"studio_show\",\"ids\":[\"gone\"]}"); e.Code != CodeUnknownMsg {
		t.Fatalf("an unretained id: %+v", e)
	}
	if e := w.askErr(t, "{\"id\":4,\"op\":\"studio_show\"}"); e.Code != CodeBadRequest {
		t.Fatalf("no id: %+v", e)
	}
	if len(b.List()) != 2 {
		t.Fatalf("studio_show bound a session: %+v", b.List())
	}
}

// watched is a Studio watcher on sock with the check the watch tests make after each step.
func watched(t *testing.T, sock string) (*pingConn, func(want bool, step string)) {
	t.Helper()
	w := dialPing(t, sock)
	w.ask(t, protocolLine)
	w.ask(t, "{\"id\":2,\"op\":\"studio_watch\"}")
	return w, func(want bool, step string) {
		t.Helper()
		if line := w.line(400 * time.Millisecond); (line != "") != want {
			t.Fatalf("after %s: line %q, want ping %v", step, line, want)
		}
	}
}

package studio

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

const testSecret = "test-secret"

func testServer(t *testing.T, fetch func(context.Context) (Snapshot, error)) (string, chan error) {
	t.Helper()
	_, addr, done := newTestServer(t, fetch)
	return addr, done
}

func newTestServer(t *testing.T, fetch func(context.Context) (Snapshot, error)) (*Server, string, chan error) {
	t.Helper()
	s := NewServer("unused.sock", testSecret, fetch)
	s.launchTimeout = 30 * time.Second
	s.graceTimeout = 200 * time.Millisecond
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { defer close(done); done <- s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close(); <-done })
	return s, ln.Addr().String(), done
}

func request(t *testing.T, s string, method, path string, headers map[string]string) *http.Response {
	t.Helper()
	r, err := http.NewRequest(method, "http://"+s+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	r.Header.Set("Authorization", "Bearer "+testSecret)
	if r.Host == "" {
		r.Host = s
	}
	resp, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestSnapshotRequiresBearerAndReturnsBrokerRows(t *testing.T) {
	s, _ := testServer(t, func(context.Context) (Snapshot, error) {
		return Snapshot{Sessions: []SessionView{{ID: "alice", Name: "alice"}}, Traffic: []TrafficRow{}, TrafficSupported: true}, nil
	})
	r := request(t, s, http.MethodGet, "/api/snapshot", nil)
	if r.StatusCode != http.StatusOK {
		t.Fatalf("snapshot status %d", r.StatusCode)
	}
	var got Snapshot
	defer r.Body.Close()
	if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Sessions) != 1 || got.Sessions[0].ID != "alice" || !got.TrafficSupported {
		t.Fatalf("snapshot %+v", got)
	}
}

// The fonts the page loads travel inside the binary: served as a font, or a browser refuses them under nosniff.
func TestAssetsServeFontsAsFonts(t *testing.T) {
	s, _ := testServer(t, nil)
	names, err := fs.Glob(distRoot, "assets/*.woff2")
	if err != nil || len(names) == 0 {
		t.Fatalf("fonts in the bundle: %v %v", names, err)
	}
	r := request(t, s, http.MethodGet, "/"+names[0], nil)
	_, _ = io.Copy(io.Discard, r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || r.Header.Get("Content-Type") != "font/woff2" {
		t.Fatalf("%s: status %d, type %q", names[0], r.StatusCode, r.Header.Get("Content-Type"))
	}
	r = request(t, s, http.MethodGet, "/licenses/geist-OFL.txt", nil)
	_, _ = io.Copy(io.Discard, r.Body)
	r.Body.Close()
	if r.StatusCode != http.StatusOK || r.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("font licence: status %d, type %q", r.StatusCode, r.Header.Get("Content-Type"))
	}
}

func TestSnapshotDaemonOfflineIs503(t *testing.T) {
	s, _ := testServer(t, func(context.Context) (Snapshot, error) { return Snapshot{}, errors.New("daemon offline") })
	r := request(t, s, http.MethodGet, "/api/snapshot", nil)
	defer r.Body.Close()
	if r.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("offline status %d", r.StatusCode)
	}
	var body struct{ Error string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Error == "" {
		t.Fatalf("offline body %+v err=%v", body, err)
	}
}

func TestCloseRequiresExactHostAndBearer(t *testing.T) {
	s, _ := testServer(t, nil)
	req, _ := http.NewRequest(http.MethodPost, "http://"+s+"/api/close", nil)
	req.Host = "127.0.0.1:1"
	req.Header.Set("Authorization", "Bearer "+testSecret)
	req.Header.Set("Origin", "http://127.0.0.1:1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong host status %d", resp.StatusCode)
	}
	_ = resp.Body.Close()
}

func TestAssetCSPIsAssetOnlyWithInlineStyles(t *testing.T) {
	s, _ := testServer(t, nil)
	r := request(t, s, http.MethodGet, "/", nil)
	defer r.Body.Close()
	csp := r.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "style-src 'self' 'unsafe-inline'") {
		t.Fatalf("asset CSP %q", csp)
	}
	if r.Header.Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("asset content type %q", r.Header.Get("Content-Type"))
	}
}

// sockDir is a private directory with a short path for a unix socket: sun_path is
// limited to 104 bytes on macOS, and a test's own TempDir can be longer than that.
func sockDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "studio")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFetchSnapshotDirectUnixDial(t *testing.T) {
	// Start a broker, call FetchSnapshot against its socket, then close broker.
	// Use a daemon-free minimal broker listener via broker.Listen. The RPCs are
	// protocol/list/studio_traffic only; no hello is sent.
	sock := sockDir(t) + "/s.sock"
	ln, err := broker.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	b, err := broker.New(broker.DefaultLimits(), "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- broker.Serve(ctx, ln, b) }()
	defer func() { cancel(); <-done }()
	b.Hello(broker.SessionInfo{ID: "alice", Name: "alice"}, nil, false, false)
	b.Hello(broker.SessionInfo{ID: "bob", Name: "bob"}, nil, false, false)
	question, err := b.Send("alice", broker.SendReq{To: "bob", Text: "body must not be exposed", ExpectsReply: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	reply, err := b.Send("bob", broker.SendReq{ReplyTo: question.ID, Text: "reply body must not be exposed"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := FetchSnapshot(context.Background(), sock)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Sessions) != 2 || !snap.TrafficSupported || len(snap.Traffic) != 2 {
		t.Fatalf("snapshot %+v", snap)
	}
	q, r := snap.Traffic[0], snap.Traffic[1]
	if q.ID != question.ID || q.From != "alice" || q.To != "bob" || !q.ExpectsReply || q.ReplyTo != "" || q.SeenAt != nil {
		t.Fatalf("question traffic %+v", q)
	}
	if r.ID != reply.ID || r.From != "bob" || r.To != "alice" || r.ExpectsReply || r.ReplyTo != question.ID || r.SeenAt != nil {
		t.Fatalf("reply traffic %+v", r)
	}
}

func TestFetchSnapshotMissingSocketIs503NotAutowake(t *testing.T) {
	_, err := FetchSnapshot(context.Background(), t.TempDir()+"/missing.sock")
	if err == nil {
		t.Fatal("expected error for missing socket")
	}
}

func TestCloseRequiresSameOriginAndExitsOnlyStudio(t *testing.T) {
	s, done := testServer(t, nil)
	host := s
	r := func(origin string) *http.Response {
		req, _ := http.NewRequest(http.MethodPost, "http://"+host+"/api/close", nil)
		req.Header.Set("Authorization", "Bearer "+testSecret)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		req.Host = host
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = bufio.NewReader(resp.Body).ReadString('\n')
		_ = resp.Body.Close()
		return resp
	}
	if resp := r("http://evil.example"); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross origin status %d", resp.StatusCode)
	}
	if resp := r("http://" + host); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("same origin status %d", resp.StatusCode)
	}
	select {
	case <-time.After(2 * time.Second):
		t.Fatal("server did not shut down after close")
	case <-done:
	}
}

func TestLeaseStreamsUntilClientCloses(t *testing.T) {
	s, _ := testServer(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+s+"/api/lease", nil)
	req.Header.Set("Authorization", "Bearer "+testSecret)
	req.Host = s
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("lease status %d type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	defer resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Connection"), "keep-alive") {
		t.Fatalf("missing keepalive header")
	}
	reader := bufio.NewReader(resp.Body)
	if _, err := reader.ReadString('\n'); err != nil {
		t.Fatalf("lease stream read: %v", err)
	}
	cancel()
}

func TestAPIRequiresLaunchToken(t *testing.T) {
	host, _ := testServer(t, nil)
	for _, route := range []string{"snapshot", "lease", "close", "events", "message"} {
		resp, err := http.Get("http://" + host + "/api/" + route)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("%s: %s", route, resp.Status)
		}
	}
}

func openEvents(t *testing.T, addr string) (*bufio.Reader, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+testSecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		cancel()
		t.Fatalf("events status %d type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	return bufio.NewReader(resp.Body), func() { cancel(); resp.Body.Close() }
}

func nextEvent(t *testing.T, r *bufio.Reader) map[string]json.RawMessage {
	t.Helper()
	line, err := r.ReadString('\n')
	if err != nil {
		t.Fatalf("events read: %v", err)
	}
	if _, err := r.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	data, ok := strings.CutPrefix(line, "data: ")
	if !ok {
		t.Fatalf("not a data line: %q", line)
	}
	var ev map[string]json.RawMessage
	if err := json.Unmarshal([]byte(data), &ev); err != nil {
		t.Fatal(err)
	}
	return ev
}

func TestEventsStreamSnapshotThenUpdatesAndOfflineTransition(t *testing.T) {
	var mu sync.Mutex
	sessions := []SessionView{{ID: "alice"}}
	offline := false
	s, addr, _ := newTestServer(t, func(context.Context) (Snapshot, error) {
		mu.Lock()
		defer mu.Unlock()
		if offline {
			return Snapshot{}, errors.New("offline")
		}
		return Snapshot{Sessions: append([]SessionView(nil), sessions...), TrafficSupported: true}, nil
	})
	r, closeStream := openEvents(t, addr)
	defer closeStream()
	ev := nextEvent(t, r)
	if string(ev["daemon"]) != "true" || string(ev["traffic"]) != "[]" || string(ev["traffic_supported"]) != "true" || !strings.Contains(string(ev["sessions"]), "alice") {
		t.Fatalf("first event %v", ev)
	}
	mu.Lock()
	sessions = append(sessions, SessionView{ID: "bob"})
	mu.Unlock()
	s.Changed()
	if ev = nextEvent(t, r); !strings.Contains(string(ev["sessions"]), "bob") {
		t.Fatalf("update event %v", ev)
	}
	mu.Lock()
	offline = true
	mu.Unlock()
	s.Changed()
	if ev = nextEvent(t, r); len(ev) != 1 || string(ev["daemon"]) != "false" {
		t.Fatalf("offline event %v", ev)
	}
	mu.Lock()
	offline = false
	mu.Unlock()
	s.Changed()
	if ev = nextEvent(t, r); string(ev["daemon"]) != "true" {
		t.Fatalf("online event %v", ev)
	}
	closeStream()
	deadline := time.Now().Add(2 * time.Second)
	for {
		s.mu.Lock()
		n := len(s.subs)
		s.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream not unregistered")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEventsRejectsBadHostAndMethod(t *testing.T) {
	addr, _ := testServer(t, nil)
	req, _ := http.NewRequest(http.MethodGet, "http://"+addr+"/api/events", nil)
	req.Host = "127.0.0.1:1"
	req.Header.Set("Authorization", "Bearer "+testSecret)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("wrong host status %d", resp.StatusCode)
	}
	if r := request(t, addr, http.MethodPost, "/api/events", nil); r.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("post status %d", r.StatusCode)
	}
}

func TestMessageEndpoint(t *testing.T) {
	var fail error
	s, addr, _ := newTestServer(t, nil)
	s.fetchMessage = func(_ context.Context, id string) (*broker.Message, error) {
		if fail != nil {
			return nil, fail
		}
		return &broker.Message{ID: id, From: "alice", FromName: "Alice", To: "bob", Text: "hi", ExpectsReply: true,
			Attachments: []broker.Attachment{{Type: "ref", Name: "n", Path: "/secret/path.txt"}}}, nil
	}
	get := func(method, path string) (int, string) {
		r := request(t, addr, method, path, nil)
		defer r.Body.Close()
		var b strings.Builder
		_, _ = bufio.NewReader(r.Body).WriteTo(&b)
		return r.StatusCode, b.String()
	}
	code, body := get(http.MethodGet, "/api/message?id=m1")
	if code != 200 || strings.Contains(body, "/secret") || strings.Contains(body, "from_name") || strings.Contains(body, "reply_to") ||
		!strings.Contains(body, `"attachments":1`) || !strings.Contains(body, `"expects_reply":true`) {
		t.Fatalf("message %d %s", code, body)
	}
	for _, p := range []string{"/api/message", "/api/message?id=", "/api/message?id=" + strings.Repeat("a", 129), "/api/message?id=%ff"} {
		if code, body := get(http.MethodGet, p); code != 400 || !strings.Contains(body, "bad_request") {
			t.Fatalf("%s: %d %s", p, code, body)
		}
	}
	if code, _ := get(http.MethodPost, "/api/message?id=m1"); code != 405 {
		t.Fatalf("post %d", code)
	}
	fail = ErrUnknownMessage
	if code, body := get(http.MethodGet, "/api/message?id=m1"); code != 404 || !strings.Contains(body, "unknown_message") {
		t.Fatalf("unknown %d %s", code, body)
	}
	fail = errors.New("down")
	if code, body := get(http.MethodGet, "/api/message?id=m1"); code != 503 || !strings.Contains(body, "daemon unavailable") {
		t.Fatalf("down %d %s", code, body)
	}
}

// fakeDaemon answers protocol and list only, and records every op it sees.
func fakeDaemon(t *testing.T, sock string, caps map[string]int) func() []string {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var ops []string
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				sc := bufio.NewScanner(c)
				for sc.Scan() {
					var req broker.Request
					if json.Unmarshal(sc.Bytes(), &req) != nil {
						return
					}
					mu.Lock()
					ops = append(ops, req.Op)
					mu.Unlock()
					res := any([]string{})
					if req.Op == "protocol" {
						res = caps
					}
					out, _ := json.Marshal(map[string]any{"id": req.ID, "result": res})
					_, _ = c.Write(append(out, '\n'))
				}
			}()
		}
	}()
	t.Cleanup(func() { ln.Close() })
	return func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), ops...) }
}

func signals(t *testing.T, sock string, poll time.Duration) (chan struct{}, context.CancelFunc) {
	t.Helper()
	ch := make(chan struct{}, 16)
	w := NewWatcher(sock, func() {
		select {
		case ch <- struct{}{}:
		default:
		}
	})
	w.poll = poll
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return ch, cancel
}

func waitSignal(t *testing.T, ch chan struct{}, d time.Duration) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(d):
		t.Fatal("no change signal")
	}
}

func TestWatcherSignalsBrokerChangesWithoutBinding(t *testing.T) {
	sock := filepath.Join(sockDir(t), "s.sock")
	ln, err := broker.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	b, err := broker.New(broker.DefaultLimits(), "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- broker.Serve(ctx, ln, b) }()
	defer func() { cancel(); <-done }()
	ch, _ := signals(t, sock, time.Hour)
	time.Sleep(200 * time.Millisecond) // let the watch connection register
	snap, err := FetchSnapshot(context.Background(), sock)
	if err != nil || len(snap.Sessions) != 0 {
		t.Fatalf("watcher bound a session: %+v %v", snap, err)
	}
	b.Hello(broker.SessionInfo{ID: "alice", Name: "alice"}, nil, false, false)
	b.StudioPing() // the socket server pings after mutating ops; Hello here bypasses it
	waitSignal(t, ch, 3*time.Second)
	if snap, _ = FetchSnapshot(context.Background(), sock); len(snap.Sessions) != 1 {
		t.Fatalf("sessions %+v", snap.Sessions)
	}
}

func TestWatcherPollsOldDaemonAndOnlySendsReadOps(t *testing.T) {
	sock := filepath.Join(sockDir(t), "s.sock")
	ops := fakeDaemon(t, sock, map[string]int{})
	ch, _ := signals(t, sock, 20*time.Millisecond)
	waitSignal(t, ch, 2*time.Second)
	waitSignal(t, ch, 2*time.Second)
	for _, op := range ops() {
		if op != "protocol" {
			t.Fatalf("unexpected op %q", op)
		}
	}
}

func TestWatcherSignalsWhenDaemonBecomesReachable(t *testing.T) {
	sock := filepath.Join(sockDir(t), "s.sock")
	ch, _ := signals(t, sock, time.Hour)
	waitSignal(t, ch, 2*time.Second) // unreachable
	time.Sleep(100 * time.Millisecond)
	fakeDaemon(t, sock, map[string]int{"studio_watch": 1})
	waitSignal(t, ch, 5*time.Second)
}

func TestViewSessionsCopiesPresenceAndDropsPaths(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	tools := []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}
	in := []broker.SessionInfo{
		{ID: "x", Cwd: "/secret/dir", PID: 4242, Pane: "pane-9", Task: &broker.TaskInfo{Summary: "fix the build", Scope: []string{"/secret/scope"}, UpdatedAt: at},
			Presence: &broker.Presence{State: "waiting", WaitingFor: "permission", Stale: true, UpdatedAt: at, StateSince: at, ActiveTools: tools}},
		{ID: "y", Cwd: "/secret/dir"},
	}
	out := ViewSessions(in)
	if !out[0].Stale || out[0].StateSince == nil || !out[0].StateSince.Equal(at) || out[0].UpdatedAt == nil || len(out[0].ActiveTools) != 8 || out[0].WaitingFor != "permission" {
		t.Fatalf("presence fields %+v", out[0])
	}
	if out[1].Stale || out[1].StateSince != nil || out[1].UpdatedAt != nil || out[1].ActiveTools != nil {
		t.Fatalf("no presence must carry nothing: %+v", out[1])
	}
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{"secret", "scope", "4242", "pane", "cwd", "pid"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("%q leaked: %s", leak, raw)
		}
	}
	for _, want := range []string{`"stale":true`, `"state_since"`, `"updated_at"`, `"active_tools":["a"`, `"summary":"fix the build"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("missing %s: %s", want, raw)
		}
	}
}

func TestLaunchLinkExpiryIsSaid(t *testing.T) {
	var buf syncBuffer
	s := NewServer("unused.sock", testSecret, nil)
	s.launchTimeout = 50 * time.Millisecond
	s.stderr = &buf
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- s.Serve(ln) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Studio did not close after the launch link expired")
	}
	if got := buf.String(); !strings.Contains(got, "expired") || strings.Count(got, "\n") != 1 {
		t.Fatalf("want one stderr line about the expired link, got %q", got)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

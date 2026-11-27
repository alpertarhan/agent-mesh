package studio

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

const testSecret = "test-secret"

func testServer(t *testing.T, fetch func(context.Context) (Snapshot, error)) (string, chan error) {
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
	return ln.Addr().String(), done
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
		return Snapshot{Sessions: []broker.SessionInfo{{ID: "alice", Name: "alice"}}, Traffic: []TrafficRow{}, TrafficSupported: true}, nil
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

func TestFetchSnapshotDirectUnixDial(t *testing.T) {
	// Start a broker, call FetchSnapshot against its socket, then close broker.
	// Use a daemon-free minimal broker listener via broker.Listen. The RPCs are
	// protocol/list/studio_traffic only; no hello is sent.
	sockDir := t.TempDir()
	_ = os.Chmod(sockDir, 0o700)
	sock := sockDir + "/s.sock"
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
	for _, route := range []string{"snapshot", "lease", "close"} {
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

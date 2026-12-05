package main

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// Keep the socket path short on macOS, where TMPDIR alone can be over 50 bytes.
func deadlineTestSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "agm")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s.sock")
}

func TestDialIncludesColdStartInDeadline(t *testing.T) {
	t.Setenv("AGM_SOCKET", deadlineTestSocket(t))
	starter, err := exec.LookPath("true")
	if err != nil {
		t.Fatal(err)
	}
	oldExecutable, oldDeadline := executable, rpcDeadline
	t.Cleanup(func() { executable, rpcDeadline = oldExecutable, oldDeadline })
	executable = func() (string, error) { return starter, nil }

	start := time.Now()
	rpcDeadline = start.Add(40 * time.Millisecond)
	if c, err := dial(); err == nil {
		c.nc.Close()
		t.Fatal("dial connected to a missing daemon")
	}
	if elapsed := time.Since(start); elapsed > 600*time.Millisecond {
		t.Fatalf("cold dial took %s with a 40 ms budget", elapsed)
	}
}

type writeDeadlineRecorder struct {
	net.Conn
	deadlines []time.Time
}

func (r *writeDeadlineRecorder) SetWriteDeadline(d time.Time) error {
	r.deadlines = append(r.deadlines, d)
	return nil
}

func (r *writeDeadlineRecorder) Write(p []byte) (int, error) { return len(p), nil }

func TestPresencePreservesConnectionWriteDeadline(t *testing.T) {
	ln, err := net.Listen("unix", deadlineTestSocket(t))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("AGM_SOCKET", ln.Addr().String())
	oldDeadline := rpcDeadline
	t.Cleanup(func() { rpcDeadline = oldDeadline })
	rpcDeadline = time.Now().Add(60 * time.Millisecond)
	c, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer c.nc.Close()
	r := &writeDeadlineRecorder{Conn: c.nc}
	c.nc = r
	reportPresence(c, &broker.Presence{State: "busy"})
	if len(r.deadlines) != 2 || r.deadlines[0].After(rpcDeadline) || !r.deadlines[1].Equal(rpcDeadline) {
		t.Fatalf("observe write deadlines = %v, want a cap and restore at %s", r.deadlines, rpcDeadline)
	}
}

func TestWaitUntilShortTimeout(t *testing.T) {
	b, _ := testBroker(t)
	if err := b.Hello(broker.SessionInfo{ID: "target", PID: os.Getpid()}, nil, false, false); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, stderr, code := agm(t, "", "wait", "-until", "idle", "-timeout", "60ms", "-json", "target")
	if elapsed := time.Since(start); elapsed > 600*time.Millisecond {
		t.Errorf("wait took %s with a 60 ms timeout", elapsed)
	}
	var response broker.Response
	if err := json.Unmarshal([]byte(stderr), &response); code == 0 || err != nil ||
		response.Error == nil || response.Error.Code != codeTimeout {
		t.Fatalf("wait exit %d: %q, want timeout", code, stderr)
	}
}

func TestWaitUntilOfflineAfterResolvedSessionCloses(t *testing.T) {
	ln, err := net.Listen("unix", deadlineTestSocket(t))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	t.Setenv("AGM_SOCKET", ln.Addr().String())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		sc, enc := bufio.NewScanner(c), json.NewEncoder(c)
		seen := false
		for sc.Scan() {
			var req broker.Request
			if json.Unmarshal(sc.Bytes(), &req) != nil {
				return
			}
			resp := broker.Response{ID: req.ID}
			switch req.Op {
			case "protocol":
				resp.Result = map[string]int{"protocol": broker.Protocol, "coordination": broker.CoordinationSupport}
			case "resolve":
				if seen {
					resp.Error = &broker.Error{Code: broker.CodeUnknownTarget, Message: "session closed"}
				} else {
					resp.Result = broker.SessionInfo{ID: "acme-id", Name: "worker", Live: true, Activity: "busy"}
					seen = true
				}
			}
			if enc.Encode(resp) != nil {
				return
			}
		}
	}()
	out, stderr, code := agm(t, "", "wait", "-until", "offline", "-timeout", "3s", "-json", "worker")
	ln.Close()
	<-done
	var info broker.SessionInfo
	if err := json.Unmarshal([]byte(out), &info); code != 0 || err != nil ||
		info.ID != "acme-id" || info.Live || info.Connected {
		t.Fatalf("wait exit %d: output %q, stderr %q; want the known session offline", code, out, stderr)
	}
}

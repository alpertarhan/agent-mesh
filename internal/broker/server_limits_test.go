package broker

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// listenForLimits runs a broker with lim on a fresh socket until the test ends, and
// returns the socket, its listener and the broker.
func listenForLimits(t *testing.T, lim Limits) (string, net.Listener, *Broker) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "mesh") // short path: unix socket limit ~104 bytes on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "l.sock")
	b, err := New(lim, "")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	return sock, ln, b
}

// serveOn serves ln with b until the test ends.
func serveOn(t *testing.T, ln net.Listener, b *Broker) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, b) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	})
}

// syncBuffer is a log sink a test reads while the daemon goroutine still writes to it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// captureLogs sends the daemon's log lines to a buffer until the test ends.
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	logs := &syncBuffer{}
	old := log.Writer()
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(old) })
	return logs
}

// closedByServer reports that the daemon closed nc without writing anything.
func closedByServer(nc net.Conn) bool {
	_ = nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, err := io.ReadFull(nc, make([]byte, 1))
	return err == io.EOF
}

// askOnce sends one protocol request on nc and reads its reply.
func askOnce(t *testing.T, nc net.Conn, sc *bufio.Scanner) {
	t.Helper()
	if _, err := fmt.Fprintf(nc, "{\"id\":1,\"op\":\"protocol\"}\n"); err != nil {
		t.Fatal(err)
	}
	if !sc.Scan() {
		t.Fatalf("no reply: %v", sc.Err())
	}
}

// A connection that sends nothing is closed after firstRequestTimeout: it holds its
// buffers and goroutines, and counts as work that keeps an auto-started daemon awake.
// One that speaks in time may then stay silent for as long as it likes.
func TestServerClosesASilentConnection(t *testing.T) {
	old := firstRequestTimeout
	firstRequestTimeout = 200 * time.Millisecond
	t.Cleanup(func() { firstRequestTimeout = old })
	sock, ln, b := listenForLimits(t, DefaultLimits())
	serveOn(t, ln, b)
	logs := captureLogs(t)
	silent, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer silent.Close()
	if !closedByServer(silent) {
		t.Fatal("a connection that sent nothing was still open")
	}
	nc, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	sc := bufio.NewScanner(nc)
	askOnce(t, nc, sc)
	time.Sleep(2 * firstRequestTimeout)
	askOnce(t, nc, sc)
	if n := strings.Count(logs.String(), "closed a connection that sent no request for 200ms"); n != 1 {
		t.Fatalf("the silent connection was logged %d times, want once; log:\n%s", n, logs.String())
	}
}

// Past MaxConns a new connection is closed without being read, while the admitted
// ones keep working; a closed connection frees its slot. The cap is logged once a
// minute at most: a saturated daemon with churn refuses every hook.
func TestServerRefusesConnectionsOverTheCap(t *testing.T) {
	lim := DefaultLimits()
	lim.MaxConns = 2
	sock, ln, b := listenForLimits(t, lim)
	serveOn(t, ln, b)
	logs := captureLogs(t)
	dial := func() (net.Conn, *bufio.Scanner) {
		t.Helper()
		nc, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { nc.Close() })
		return nc, bufio.NewScanner(nc)
	}
	refused := func(what string) {
		t.Helper()
		nc, _ := dial()
		if !closedByServer(nc) {
			t.Fatalf("%s: the connection was not closed", what)
		}
	}
	capLines := func() int { return strings.Count(logs.String(), "connections open, closing new ones") }
	a, sa := dial()
	c, sc := dial()
	askOnce(t, a, sa)
	askOnce(t, c, sc) // both are counted
	refused("at the cap")
	refused("still at the cap")
	if n := capLines(); n != 1 {
		t.Fatalf("the cap was logged %d times in one minute, want once; log:\n%s", n, logs.String())
	}
	base := b.now()
	b.mu.Lock()
	b.now = func() time.Time { return base.Add(2 * time.Minute) } // admit reads the clock under the lock
	b.mu.Unlock()
	refused("at the cap two minutes later")
	if n := capLines(); n != 2 {
		t.Fatalf("the cap was logged %d times after two minutes, want twice; log:\n%s", n, logs.String())
	}
	askOnce(t, c, sc) // the admitted ones still work
	a.Close()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		nc, s := dial()
		_ = nc.SetReadDeadline(time.Now().Add(time.Second))
		if _, err := fmt.Fprintf(nc, "{\"id\":1,\"op\":\"protocol\"}\n"); err == nil && s.Scan() {
			return // admitted: the closed connection freed its slot
		}
		nc.Close()
		if time.Now().After(deadline) {
			t.Fatal("no slot was freed")
		}
	}
}

// fdLimitListener refuses the first n accepts the way a daemon at its file-descriptor
// limit sees them.
type fdLimitListener struct {
	net.Listener
	left atomic.Int32
}

func (l *fdLimitListener) Accept() (net.Conn, error) {
	if l.left.Add(-1) >= 0 {
		return nil, &net.OpError{Op: "accept", Net: l.Addr().Network(), Addr: l.Addr(), Err: syscall.EMFILE}
	}
	return l.Listener.Accept()
}

// An accept error that passes by itself, such as the fd limit while a connection is
// closing, must not end the daemon: every waiter, presence and handoff would go.
func TestServeSurvivesTemporaryAcceptErrors(t *testing.T) {
	sock, ln, b := listenForLimits(t, DefaultLimits())
	limited := &fdLimitListener{Listener: ln}
	limited.left.Store(3)
	serveOn(t, limited, b)
	nc, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatalf("the daemon did not survive the fd limit: %v", err)
	}
	defer nc.Close()
	_ = nc.SetReadDeadline(time.Now().Add(5 * time.Second)) // a daemon that gave up must fail fast, not hang
	askOnce(t, nc, bufio.NewScanner(nc))
}

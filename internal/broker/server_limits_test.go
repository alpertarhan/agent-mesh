package broker

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// serveLimits runs a broker with lim on a fresh socket until the test ends.
func serveLimits(t *testing.T, lim Limits) string {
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
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, b) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	})
	return sock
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
	sock := serveLimits(t, DefaultLimits())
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
}

// Past MaxConns a new connection is closed without being read, while the admitted
// ones keep working; a closed connection frees its slot.
func TestServerRefusesConnectionsOverTheCap(t *testing.T) {
	lim := DefaultLimits()
	lim.MaxConns = 2
	sock := serveLimits(t, lim)
	dial := func() (net.Conn, *bufio.Scanner) {
		t.Helper()
		nc, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { nc.Close() })
		return nc, bufio.NewScanner(nc)
	}
	a, sa := dial()
	c, sc := dial()
	askOnce(t, a, sa)
	askOnce(t, c, sc) // both are counted
	over, _ := dial()
	if !closedByServer(over) {
		t.Fatal("a third connection was not closed")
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

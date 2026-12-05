package broker

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestServerConcurrentMesh: N sessions each send K messages to every other session
// concurrently over the real socket; every message must arrive exactly once.
func TestServerConcurrentMesh(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mesh") // short path: unix socket limit ~104 bytes on macOS
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "m.sock")

	lim := DefaultLimits()
	lim.SendBurst, lim.SendPerMin, lim.MailboxCap = 1e6, 1e6, 1e6
	b, _ := New(lim, "")
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, b) }()

	const n, k = 20, 5
	type client struct {
		nc  net.Conn
		enc *json.Encoder
		got atomic.Int64
	}
	clients := make([]*client, n)
	var readers sync.WaitGroup
	for i := range n {
		nc, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		c := &client{nc: nc, enc: json.NewEncoder(nc)}
		clients[i] = c
		ready := make(chan struct{})
		readers.Add(1)
		go func() {
			defer readers.Done()
			sc := bufio.NewScanner(nc)
			for sc.Scan() {
				var frame struct {
					ID    int64  `json:"id"`
					Event string `json:"event"`
					Error *Error `json:"error"`
				}
				json.Unmarshal(sc.Bytes(), &frame)
				switch {
				case frame.Error != nil:
					t.Errorf("client %d: %v", i, frame.Error)
				case frame.Event == "message":
					c.got.Add(1)
				case frame.ID == 1:
					close(ready)
				}
			}
		}()
		c.enc.Encode(Request{ID: 1, Op: "hello", Session: &SessionInfo{ID: fmt.Sprintf("s%02d", i)}, Subscribe: true})
		<-ready
	}

	var senders sync.WaitGroup
	for i, c := range clients {
		senders.Add(1)
		go func() {
			defer senders.Done()
			id := int64(2)
			for range k {
				for j := range n {
					if j != i {
						c.enc.Encode(Request{ID: id, Op: "send", SendReq: SendReq{To: fmt.Sprintf("s%02d", j), Text: "x"}})
						id++
					}
				}
			}
		}()
	}
	senders.Wait()

	want := int64((n - 1) * k)
	deadline := time.Now().Add(5 * time.Second)
	for _, c := range clients {
		for c.got.Load() < want && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
		if got := c.got.Load(); got != want {
			t.Errorf("received %d, want %d", got, want)
		}
	}

	cancel()
	for _, c := range clients {
		c.nc.Close()
	}
	readers.Wait()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

// A client from 0.9 still sends pane, parent and depth in its hello. The daemon
// keeps the fields it knows and ignores the others instead of failing the hello.
func TestHelloIgnoresRemovedFields(t *testing.T) {
	dir, err := os.MkdirTemp("", "mesh")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "m.sock")
	b, _ := New(DefaultLimits(), "")
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go Serve(ctx, ln, b)
	nc, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	fmt.Fprintln(nc, `{"id":1,"op":"hello","session":{"id":"old","name":"old","harness":"pi","pane":"p3","parent":"mom","depth":1}}`)
	var res Response
	if err := json.NewDecoder(nc).Decode(&res); err != nil || res.Error != nil || res.ID != 1 {
		t.Fatalf("hello: %+v %v", res, err)
	}
	info, err := b.Resolve("old")
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "old" || info.Name != "old" || info.Harness != "pi" {
		t.Fatalf("the fields a 0.9 client sends were not kept: %+v", info)
	}
	raw, _ := json.Marshal(info)
	for _, gone := range []string{"pane", "parent", "depth"} {
		if strings.Contains(string(raw), gone) {
			t.Fatalf("%q came back: %s", gone, raw)
		}
	}
}

func TestServerAcceptsMaximumFrame(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "mesh-max-frame")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "m.sock")
	b, err := New(DefaultLimits(), "")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, b) }()
	defer func() { cancel(); _ = ln.Close() }()

	register := func(nc net.Conn, id int64, session string) {
		t.Helper()
		enc := json.NewEncoder(nc)
		if err := enc.Encode(Request{ID: id, Op: "hello", Session: &SessionInfo{ID: session}, Subscribe: true}); err != nil {
			t.Fatal(err)
		}
		sc := bufio.NewScanner(nc)
		for sc.Scan() {
			var resp Response
			if err := json.Unmarshal(sc.Bytes(), &resp); err != nil || resp.ID != id {
				continue
			}
			if resp.Error != nil {
				t.Fatalf("register %s: %v", session, resp.Error)
			}
			return
		}
		t.Fatalf("register %s: no reply", session)
	}
	s1, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer s1.Close()
	s2, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	register(s1, 1, "max-a")
	register(s2, 2, "max-b")

	req := Request{ID: 3, Op: "send", SendReq: SendReq{To: "max-b", Text: strings.Repeat("x", MaxMessage-1000)}}
	line, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	if len(line) > MaxFrame-1 {
		t.Fatalf("frame is %d bytes, want at most %d", len(line), MaxFrame-1)
	}
	if _, err := s1.Write(append(line, '\n')); err != nil {
		t.Fatal(err)
	}
	var resp Response
	if err := json.NewDecoder(s1).Decode(&resp); err != nil {
		t.Fatal(err)
	}
	if resp.ID != 3 || resp.Error != nil {
		t.Fatalf("maximum frame response = %+v", resp)
	}
}

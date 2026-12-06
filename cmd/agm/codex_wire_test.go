package main

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

// codexExchange runs codexDeliverTurn against a fake app-server on a Unix socket
// (no server for an empty status). The fake answers each request with a ping "p"
// and a reply split in two fragments, or with raw and a hang-up. It returns the
// client frames it read.
func codexExchange(t *testing.T, status, raw, thread string) ([]string, error) {
	home := socketDir(t)
	t.Setenv("CODEX_HOME", home)
	requireOK(t, os.MkdirAll(home+"/app-server-control", 0o700))
	var frames []string
	done := make(chan struct{})
	close(done)
	if status != "" {
		ln, err := net.Listen("unix", home+"/app-server-control/app-server-control.sock")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		done = make(chan struct{})
		go func() {
			defer close(done)
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			r := bufio.NewReader(conn)
			http.ReadRequest(r)
			fmt.Fprintf(conn, "HTTP/1.1 %s\r\nContent-Length: 0\r\n\r\n", status)
			for id := 1; ; {
				var head [2]byte
				if _, err := io.ReadFull(r, head[:]); err != nil {
					return
				}
				buf := make([]byte, 4+head[1]&0x7f)
				io.ReadFull(r, buf)
				for i := range buf[4:] {
					buf[4+i] ^= buf[i%4]
				}
				if head[0]&0x80 == 0 || head[1]&0x80 == 0 {
					t.Error("client frame not final or not masked")
				}
				frames = append(frames, string(buf[4:]))
				if raw != "" {
					io.WriteString(conn, raw)
					return
				}
				if strings.Contains(frames[len(frames)-1], `"id"`) {
					if strings.Contains(frames[len(frames)-1], "thread/loaded/list") { // another request's answer first
						_, _ = io.WriteString(conn, "\x81\x21{\"id\":99,\"result\":{\"data\":[\"x\"]}}")
					}
					reply := fmt.Sprintf(`{"id":%d,"result":{"data":["t1"]}}`, id)
					fmt.Fprintf(conn, "\x89\x01p\x01%c%s\x80%c%s", 5, reply[:5], len(reply)-5, reply[5:])
					id++
				}
			}
		}()
	}
	err := codexDeliverTurn(thread, "hi")
	<-done
	return frames, err
}

func TestCodexDeliverTurn(t *testing.T) {
	frames, err := codexExchange(t, "101 x", "", "t1")
	if err != nil {
		t.Fatal(err)
	}
	turn := slices.IndexFunc(frames, func(f string) bool { return strings.Contains(f, `"threadId":"t1"`) })
	if !slices.Contains(frames, "p") || turn < 0 || !slices.Contains(frames, `{"method":"initialized"}`) {
		t.Fatalf("frames = %q, want a pong then turn/start for t1", frames)
	}
}

func TestCodexDeliverTurnErrors(t *testing.T) {
	huge := "\x81\x7f\x7f\xff\xff\xff\xff\xff\xff\xff"
	for _, tc := range []struct{ name, status, raw, thread, want string }{
		{"not loaded", "101 x", "", "other", "not loaded"},
		{"bad status", "400 Bad Request", "", "t1", "400"},
		{"close frame", "101 x", "\x88\x00" + huge, "t1", "connection lost: EOF"},
		{"truncated frame", "101 x", "\x81", "t1", "connection lost"},
		{"oversized frame", "101 x", huge, "t1", "too large"},
		{"refused", "", "", "t1", "unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := codexExchange(t, tc.status, tc.raw, tc.thread); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCodexFrameLengths(t *testing.T) {
	for n, head := range map[int]string{125: "\x81\xfd", 126: "\x81\xfe\x00\x7e", 1 << 16: "\x81\xff\x00\x00\x00\x00\x00\x01\x00\x00"} {
		a, b := net.Pipe()
		go func() { _ = (&codexWire{conn: a}).write(0x1, make([]byte, n)); _ = a.Close() }()
		got := make([]byte, len(head))
		_, err := io.ReadFull(b, got)
		_, _ = io.Copy(io.Discard, b)
		if err != nil || string(got) != head {
			t.Errorf("a %d-byte payload: header %q, want %q (%v)", n, got, head, err)
		}
	}
}

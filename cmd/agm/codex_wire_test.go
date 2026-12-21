package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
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
			} else if errors.Is(err, errCodexTurnStart) {
				t.Fatalf("non-turn/start error %v must not match errCodexTurnStart", err)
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

func readClientWSFrame(r *bufio.Reader) ([]byte, error) {
	var head [2]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return nil, err
	}
	size := uint64(head[1] & 0x7f)
	switch size {
	case 126:
		var n uint16
		if err := binary.Read(r, binary.BigEndian, &n); err != nil {
			return nil, err
		}
		size = uint64(n)
	case 127:
		if err := binary.Read(r, binary.BigEndian, &size); err != nil {
			return nil, err
		}
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return nil, err
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return payload, nil
}

func writeServerWSFrame(w io.Writer, data []byte) error {
	frame := []byte{0x81}
	switch n := len(data); {
	case n < 126:
		frame = append(frame, byte(n))
	case n < 1<<16:
		frame = binary.BigEndian.AppendUint16(append(frame, 126), uint16(n))
	default:
		frame = binary.BigEndian.AppendUint64(append(frame, 127), uint64(n))
	}
	frame = append(frame, data...)
	_, err := w.Write(frame)
	return err
}

func TestCodexDeliverTurnPagination(t *testing.T) {
	type pageResp struct {
		data       []string
		nextCursor *string
	}
	strPtr := func(s string) *string { return &s }

	for _, tc := range []struct {
		name        string
		thread      string
		pages       func(page int, cursor string) pageResp
		wantErr     string
		wantCursors []string
		wantTurn    bool
	}{
		{
			name:   "multi-page hit",
			thread: "t2",
			pages: func(page int, _ string) pageResp {
				switch page {
				case 0:
					return pageResp{data: []string{"t0"}, nextCursor: strPtr("c2")}
				case 1:
					return pageResp{data: []string{"t1"}, nextCursor: strPtr("c3")}
				default:
					return pageResp{data: []string{"t2"}}
				}
			},
			wantCursors: []string{"", "c2", "c3"},
			wantTurn:    true,
		},
		{
			name:   "stops on first match",
			thread: "t1",
			pages: func(page int, _ string) pageResp {
				return pageResp{data: []string{"t1"}, nextCursor: strPtr("c2")}
			},
			wantCursors: []string{""},
			wantTurn:    true,
		},
		{
			name:   "multi-page not loaded",
			thread: "missing",
			pages: func(page int, _ string) pageResp {
				if page == 0 {
					return pageResp{data: []string{"t0"}, nextCursor: strPtr("c2")}
				}
				return pageResp{data: []string{"t1"}}
			},
			wantErr:     "not loaded",
			wantCursors: []string{"", "c2"},
		},
		{
			name:   "repeated cursor",
			thread: "never",
			pages: func(_ int, _ string) pageResp {
				return pageResp{data: []string{"other"}, nextCursor: strPtr("loop")}
			},
			wantErr:     `duplicate cursor "loop"`,
			wantCursors: []string{"", "loop"},
		},
		{
			name:   "cyclic cursor",
			thread: "never",
			pages: func(page int, _ string) pageResp {
				switch page {
				case 0:
					return pageResp{data: []string{"other"}, nextCursor: strPtr("c1")}
				case 1:
					return pageResp{data: []string{"other"}, nextCursor: strPtr("c2")}
				default:
					return pageResp{data: []string{"other"}, nextCursor: strPtr("c1")}
				}
			},
			wantErr:     `duplicate cursor "c1"`,
			wantCursors: []string{"", "c1", "c2"},
		},
		{
			name:   "max page guard",
			thread: "never",
			pages: func(page int, _ string) pageResp {
				return pageResp{data: []string{"other"}, nextCursor: strPtr(fmt.Sprintf("c%d", page+1))}
			},
			wantErr: "too many pages",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := socketDir(t)
			t.Setenv("CODEX_HOME", home)
			requireOK(t, os.MkdirAll(home+"/app-server-control", 0o700))
			ln, err := net.Listen("unix", home+"/app-server-control/app-server-control.sock")
			requireOK(t, err)
			defer func() { _ = ln.Close() }()

			var cursors []string
			turnStarted := false
			done := make(chan struct{})
			go func() {
				defer close(done)
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				_, _ = http.ReadRequest(r)
				_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nContent-Length: 0\r\n\r\n")
				page := 0
				for {
					raw, err := readClientWSFrame(r)
					if err != nil {
						return
					}
					var req struct {
						ID     int             `json:"id"`
						Method string          `json:"method"`
						Params json.RawMessage `json:"params"`
					}
					if json.Unmarshal(raw, &req) != nil || req.ID == 0 {
						continue
					}
					var result any = map[string]any{}
					switch req.Method {
					case "thread/loaded/list":
						var p struct {
							Cursor string `json:"cursor"`
						}
						_ = json.Unmarshal(req.Params, &p)
						cursors = append(cursors, p.Cursor)
						resp := tc.pages(page, p.Cursor)
						page++
						result = map[string]any{"data": resp.data, "nextCursor": resp.nextCursor}
					case "turn/start":
						var p struct {
							ThreadID string `json:"threadId"`
						}
						_ = json.Unmarshal(req.Params, &p)
						if p.ThreadID == tc.thread {
							turnStarted = true
						}
					}
					reply, _ := json.Marshal(map[string]any{"id": req.ID, "result": result})
					if writeServerWSFrame(conn, reply) != nil {
						return
					}
				}
			}()

			err = codexDeliverTurn(tc.thread, "hello")
			<-done
			if tc.wantErr == "" {
				requireOK(t, err)
			} else {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				if errors.Is(err, errCodexTurnStart) {
					t.Fatalf("pagination error %v must not match errCodexTurnStart", err)
				}
			}
			if turnStarted != tc.wantTurn {
				t.Fatalf("turnStarted = %v, want %v", turnStarted, tc.wantTurn)
			}
			if tc.wantCursors != nil {
				if !slices.Equal(cursors, tc.wantCursors) {
					t.Fatalf("cursors = %q, want %q", cursors, tc.wantCursors)
				}
			} else if len(cursors) != codexMaxPages {
				t.Fatalf("page count = %d, want %d", len(cursors), codexMaxPages)
			}
		})
	}
}

func TestCodexDeliverTurnStartErrors(t *testing.T) {
	for _, tc := range []struct {
		name          string
		failMethod    string
		dropOnTurn    bool
		wantErr       string
		wantTurnStart bool
	}{
		{
			name:          "turn/start RPC rejection",
			failMethod:    "turn/start",
			wantErr:       "codex turn/start: turn already active",
			wantTurnStart: true,
		},
		{
			name:          "thread/loaded/list RPC rejection",
			failMethod:    "thread/loaded/list",
			wantErr:       "codex thread/loaded/list: unavailable",
			wantTurnStart: false,
		},
		{
			name:          "initialize RPC rejection",
			failMethod:    "initialize",
			wantErr:       "codex initialize: unsupported",
			wantTurnStart: false,
		},
		{
			name:          "connection lost after turn/start",
			dropOnTurn:    true,
			wantErr:       "connection lost",
			wantTurnStart: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := socketDir(t)
			t.Setenv("CODEX_HOME", home)
			requireOK(t, os.MkdirAll(home+"/app-server-control", 0o700))
			ln, err := net.Listen("unix", home+"/app-server-control/app-server-control.sock")
			requireOK(t, err)
			defer func() { _ = ln.Close() }()

			done := make(chan struct{})
			go func() {
				defer close(done)
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				r := bufio.NewReader(conn)
				_, _ = http.ReadRequest(r)
				_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nContent-Length: 0\r\n\r\n")
				for {
					raw, err := readClientWSFrame(r)
					if err != nil {
						return
					}
					var req struct {
						ID     int    `json:"id"`
						Method string `json:"method"`
					}
					if json.Unmarshal(raw, &req) != nil || req.ID == 0 {
						continue
					}
					if tc.dropOnTurn && req.Method == "turn/start" {
						return // drop connection after reading turn/start
					}
					var resp map[string]any
					switch {
					case req.Method == tc.failMethod:
						msg := "unavailable"
						if req.Method == "turn/start" {
							msg = "turn already active"
						} else if req.Method == "initialize" {
							msg = "unsupported"
						}
						resp = map[string]any{"id": req.ID, "error": map[string]string{"message": msg}}
					case req.Method == "thread/loaded/list":
						resp = map[string]any{"id": req.ID, "result": map[string]any{"data": []string{"t1"}}}
					default:
						resp = map[string]any{"id": req.ID, "result": map[string]any{}}
					}
					reply, _ := json.Marshal(resp)
					if writeServerWSFrame(conn, reply) != nil {
						return
					}
				}
			}()

			err = codexDeliverTurn("t1", "hello")
			<-done
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
			if got := errors.Is(err, errCodexTurnStart); got != tc.wantTurnStart {
				t.Fatalf("errors.Is(%v, errCodexTurnStart) = %v, want %v", err, got, tc.wantTurnStart)
			}
		})
	}
}

func TestCodexWaitRetryGatingWire(t *testing.T) {
	prevDelay := codexRetryDelay
	codexRetryDelay = time.Millisecond
	t.Cleanup(func() { codexRetryDelay = prevDelay })

	for _, tc := range []struct {
		name      string
		mode      string // "turn-rpc-retry", "drop-on-turn", "not-loaded", "no-socket"
		wantConns int
		wantAck   bool
	}{
		{name: "turn/start RPC rejection retries once and acks", mode: "turn-rpc-retry", wantConns: 2, wantAck: true},
		{name: "connection lost after turn/start does not retry", mode: "drop-on-turn", wantConns: 1, wantAck: false},
		{name: "thread not loaded does not retry", mode: "not-loaded", wantConns: 1, wantAck: false},
		{name: "dial failure does not retry", mode: "no-socket", wantConns: 0, wantAck: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := socketDir(t)
			t.Setenv("CODEX_HOME", home)
			conns := 0
			var ln net.Listener
			done := make(chan struct{})
			if tc.mode != "no-socket" {
				requireOK(t, os.MkdirAll(home+"/app-server-control", 0o700))
				var err error
				ln, err = net.Listen("unix", home+"/app-server-control/app-server-control.sock")
				requireOK(t, err)
				go func() {
					defer close(done)
					for {
						conn, err := ln.Accept()
						if err != nil {
							return
						}
						conns++
						attempt := conns
						r := bufio.NewReader(conn)
						_, _ = http.ReadRequest(r)
						_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nContent-Length: 0\r\n\r\n")
						for {
							raw, err := readClientWSFrame(r)
							if err != nil {
								break
							}
							var req struct {
								ID     int    `json:"id"`
								Method string `json:"method"`
							}
							if json.Unmarshal(raw, &req) != nil || req.ID == 0 {
								continue
							}
							if tc.mode == "drop-on-turn" && req.Method == "turn/start" {
								break
							}
							var resp map[string]any
							switch req.Method {
							case "thread/loaded/list":
								loaded := []string{"t1"}
								if tc.mode == "not-loaded" {
									loaded = []string{"other"}
								}
								resp = map[string]any{"id": req.ID, "result": map[string]any{"data": loaded}}
							case "turn/start":
								if tc.mode == "turn-rpc-retry" && attempt == 1 {
									resp = map[string]any{"id": req.ID, "error": map[string]string{"message": "turn still finalizing"}}
								} else {
									resp = map[string]any{"id": req.ID, "result": map[string]any{}}
								}
							default:
								resp = map[string]any{"id": req.ID, "result": map[string]any{}}
							}
							reply, _ := json.Marshal(resp)
							if writeServerWSFrame(conn, reply) != nil {
								break
							}
						}
						_ = conn.Close()
					}
				}()
			} else {
				close(done)
			}

			acked := false
			call := func(op string, _, result any) error {
				switch op {
				case "inbox":
					result.(*inboxResult).Messages = []message{{ID: "m1", From: "peer", Body: "wake"}}
				case "ack":
					acked = true
				}
				return nil
			}
			codexWait(hookClient{call: call}, "t1", codexDeliverTurn)
			if ln != nil {
				_ = ln.Close()
			}
			<-done
			if conns != tc.wantConns {
				t.Fatalf("app-server connections = %d, want %d", conns, tc.wantConns)
			}
			if acked != tc.wantAck {
				t.Fatalf("acked = %v, want %v", acked, tc.wantAck)
			}
		})
	}
}

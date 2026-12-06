package windowsprobe

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const request = "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"list\"}\n"

func unixListen(t *testing.T, path string) *net.UnixListener {
	t.Helper()
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	return ln
}

type closeRead struct {
	net.Conn
	limit    time.Time
	interval time.Duration
	retries  int
	onRetry  func()
}

func (r *closeRead) Read(p []byte) (int, error) {
	for {
		deadline := r.limit
		if r.interval > 0 {
			deadline = time.Now().Add(r.interval)
			if !r.limit.IsZero() && r.limit.Before(deadline) {
				deadline = r.limit
			}
		}
		if err := r.SetReadDeadline(deadline); err != nil {
			return 0, err
		}
		n, err := r.Conn.Read(p)
		var timeout net.Error
		if n != 0 || r.interval == 0 || !errors.As(err, &timeout) || !timeout.Timeout() || !r.limit.IsZero() && !time.Now().Before(r.limit) {
			return n, err
		}
		r.retries++
		if r.onRetry != nil {
			r.onRetry()
		}
	}
}

type closeResult struct {
	err     error
	retries int
}

func TestClose(t *testing.T) {
	for _, serverFirst := range []bool{false, true} {
		for _, tc := range []struct {
			parallel, n int
			interval    time.Duration
		}{
			{1, 5000, 0}, {8, 5000, 0},
			{8, 20000, 250 * time.Millisecond}, {8, 20000, 5 * time.Second},
		} {
			parallel, n, interval := tc.parallel, tc.n, tc.interval
			if serverFirst && interval > 0 {
				n = 5000
			}
			bound := max(time.Second, 2*interval)
			t.Run(fmt.Sprintf("server_first=%t/parallel=%d/interval=%s", serverFirst, parallel, interval), func(t *testing.T) {
				reply := strings.Repeat("x", 254) + "\n"
				path := filepath.Join(t.TempDir(), "s")
				ln := unixListen(t, path)
				eof := make(chan closeResult, n)
				problems := make(chan error, 2*n)
				served := make(chan struct{})
				go func() {
					defer close(served)
					var readers sync.WaitGroup
					defer readers.Wait()
					for range n {
						s, err := ln.AcceptUnix()
						if err != nil {
							return
						}
						readers.Go(func() {
							defer s.Close()
							_ = s.SetDeadline(time.Now().Add(3 * time.Second))
							r := closeRead{Conn: s, limit: time.Now().Add(3 * time.Second)}
							reader := bufio.NewReader(&r)
							if line, err := reader.ReadString('\n'); err != nil || line != request {
								problems <- fmt.Errorf("request: %q: %v", line, err)
								return
							}
							if _, err := io.WriteString(s, reply); err != nil {
								problems <- err
								return
							}
							if !serverFirst {
								r.limit, r.interval = time.Now().Add(bound), interval
								_, err := reader.ReadByte()
								eof <- closeResult{err, r.retries}
							}
						})
					}
				}()
				var clients sync.WaitGroup
				for worker := range parallel {
					clients.Go(func() {
						for i := worker; i < n; i += parallel {
							if err := exchange(path, request, reply, serverFirst, interval, bound, eof); err != nil {
								problems <- err
							}
						}
					})
				}
				clients.Wait()
				_ = ln.Close()
				<-served
				close(problems)
				close(eof)
				var seen, missed, other, eofAfterRetry, eofAfterMultiple int
				for result := range eof {
					err := result.err
					var deadline net.Error
					switch {
					case errors.Is(err, io.EOF):
						seen++
						if result.retries > 0 {
							eofAfterRetry++
						}
						if result.retries > 1 {
							eofAfterMultiple++
						}
					case errors.As(err, &deadline) && deadline.Timeout():
						missed++
					default:
						if other == 0 {
							t.Logf("unexpected close result: %v", err)
						}
						other++
					}
				}
				t.Logf("CLOSE server_first=%t parallel=%d interval=%v bound=%v attempted=%d eof=%d missed=%d eof_after_retry=%d eof_after_multiple=%d other=%d exchange_errors=%d",
					serverFirst, parallel, interval, bound, n, seen, missed, eofAfterRetry, eofAfterMultiple, other, len(problems))
				if len(problems) > 0 {
					t.Errorf("first exchange error: %v", <-problems)
				}
				if seen+missed != n {
					t.Errorf("expected %d EOF observations or timeouts, got %d", n, seen+missed)
				}
			})
		}
	}
}

func exchange(path, request, reply string, serverFirst bool, interval, bound time.Duration, eof chan<- closeResult) error {
	c, err := net.DialTimeout("unix", path, 3*time.Second)
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.WriteString(c, request); err != nil {
		return err
	}
	if serverFirst {
		r := closeRead{Conn: c, limit: time.Now().Add(bound), interval: interval}
		body, err := io.ReadAll(&r)
		if string(body) != reply {
			return fmt.Errorf("control response length %d (want %d): %v", len(body), len(reply), err)
		}
		if err == nil {
			err = io.EOF // ReadAll consumes EOF.
		}
		eof <- closeResult{err, r.retries}
		return nil
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil || line != reply {
		return fmt.Errorf("hook response length %d (want %d): %v", len(line), len(reply), err)
	}
	return nil
}

func TestBun(t *testing.T) {
	bun := os.Getenv("AGM_PROBE_BUN")
	if bun == "" {
		bun = "bun"
	}
	for _, api := range []string{"node:net", "Bun.connect"} {
		t.Run(api, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "s")
			ln := unixListen(t, path)
			served := make(chan bool, 1)
			go func() {
				c, err := ln.Accept()
				if err != nil {
					served <- false
					return
				}
				defer c.Close()
				_ = c.SetDeadline(time.Now().Add(3 * time.Second))
				line, err := bufio.NewReader(c).ReadString('\n')
				if err != nil || line != "ping\n" {
					served <- false
					return
				}
				_, err = io.WriteString(c, "pong\n")
				served <- err == nil
			}()
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, bun, "bun.js", api, path).CombinedOutput()
			_ = ln.Close()
			accepted := <-served
			t.Logf("BUN api=%s line_exchange=%t output=%q err=%v", api, accepted && err == nil, out, err)
			if len(out) == 0 || (err == nil && !accepted) {
				t.Errorf("probe did not report a consistent result (context: %v)", ctx.Err())
			}
		})
	}
}

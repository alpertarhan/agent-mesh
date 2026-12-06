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
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const idleConnections = 30

func TestMain(m *testing.M) {
	if mode := os.Getenv("AGM_WIN_IDLE_MODE"); mode != "" {
		interval, err := time.ParseDuration(mode)
		if err == nil {
			err = idleServer(os.Getenv("AGM_SOCKET"), interval)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

func cpuTime() (time.Duration, error) {
	p, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, err
	}
	var born, exited, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(p, &born, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	ticks := func(ft syscall.Filetime) uint64 { return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime) }
	return time.Duration(ticks(kernel)+ticks(user)) * 100 * time.Nanosecond, nil
}

func idleServer(path string, interval time.Duration) error {
	ln, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer ln.Close()
	fmt.Println("ready")
	var wakeups atomic.Uint64
	started := make(chan struct{}, idleConnections)
	for range idleConnections {
		c, err := ln.Accept()
		if err != nil {
			return err
		}
		defer c.Close()
		var input io.Reader = c
		if interval > 0 {
			input = &closeRead{Conn: c, interval: interval, onRetry: func() { wakeups.Add(1) }}
		}
		go func() {
			started <- struct{}{}
			_, _ = bufio.NewReader(input).ReadByte()
		}()
	}
	for range idleConnections {
		<-started
	}
	beforeCPU, err := cpuTime()
	if err != nil {
		return err
	}
	beforeWake := wakeups.Load()
	start := time.Now()
	time.Sleep(time.Minute)
	afterCPU, err := cpuTime()
	if err != nil {
		return err
	}
	fmt.Printf("IDLE connections=%d interval=%s elapsed=%s cpu=%s reader_timeout_wakeups=%d\n",
		idleConnections, interval, time.Since(start).Round(time.Millisecond), afterCPU-beforeCPU, wakeups.Load()-beforeWake)
	return nil
}

func TestIdle(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, interval := range []time.Duration{0, 250 * time.Millisecond, 5 * time.Second} {
		t.Run(interval.String(), func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "i")
			ctx, cancel := context.WithTimeout(t.Context(), 80*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe)
			cmd.Env = append(os.Environ(), "AGM_WIN_IDLE_MODE="+interval.String(), "AGM_SOCKET="+path)
			cmd.Stderr = os.Stderr
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
			scan := bufio.NewScanner(out)
			if !scan.Scan() || scan.Text() != "ready" {
				t.Fatalf("idle probe did not listen: %q %v", scan.Text(), scan.Err())
			}
			for range idleConnections {
				c, err := net.DialTimeout("unix", path, 2*time.Second)
				if err != nil {
					t.Fatal(err)
				}
				defer c.Close()
			}
			if !scan.Scan() {
				t.Fatalf("idle probe did not report: %v", scan.Err())
			}
			t.Log(scan.Text())
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReadDeadline(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	retried := make(chan struct{}, 1)
	r := closeRead{Conn: right, interval: 25 * time.Millisecond, limit: time.Now().Add(500 * time.Millisecond)}
	r.onRetry = func() {
		select {
		case retried <- struct{}{}:
		default:
		}
	}
	go func() {
		_, _ = io.WriteString(left, "split ")
		select {
		case <-retried:
			_, _ = io.WriteString(left, "line\n")
		case <-t.Context().Done():
		}
	}()
	reader := bufio.NewReader(&r)
	line, err := reader.ReadString('\n')
	if err != nil || line != "split line\n" || r.retries == 0 {
		t.Fatalf("fragment across timeout: %q, retries=%d, err=%v", line, r.retries, err)
	}
	_, err = reader.ReadByte()
	var timeout net.Error
	late := time.Since(r.limit)
	if !errors.As(err, &timeout) || !timeout.Timeout() || late < 0 || late > 250*time.Millisecond {
		t.Fatalf("preserved deadline: err=%v lateness=%s", err, late)
	}
	t.Logf("DEADLINE complete_line=true retries=%d explicit_deadline_lateness=%s", r.retries, late)
}

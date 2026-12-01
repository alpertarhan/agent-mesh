package main

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/studio"
)

func TestStudioRunShutsDownServeOnContextCancel(t *testing.T) {
	secret, err := studio.NewSecret()
	if err != nil {
		t.Fatal(err)
	}
	srv := studio.NewServer("unused.sock", secret, nil)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- studioRun(ctx, srv, listener) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("studioRun returned before context cancel: %v", err)
		}
		t.Fatal("studioRun returned before context cancel")
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("studioRun after cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("studioRun did not shut down Serve")
	}
}

func TestLaunchPageGoesOnToTheLink(t *testing.T) {
	u := "http://127.0.0.1:4321/#token=abc_-123"
	page := launchPage(u)
	for _, want := range []string{`location.replace("http://127.0.0.1:4321/#token=abc_-123")`, `<a href="http://127.0.0.1:4321/#token=abc_-123">`} {
		if !strings.Contains(page, want) {
			t.Fatalf("launch page lacks %s: %s", want, page)
		}
	}
}

func TestOpenBrowserGivesEachLaunchItsOwnFile(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(bin, "args")
	stub := "#!/bin/sh\necho \"$1\" >> " + log + "\n"
	for _, n := range []string{"xdg-open", "open"} {
		if err := os.WriteFile(filepath.Join(bin, n), []byte(stub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("AGM_SOCKET", filepath.Join(t.TempDir(), "m.sock"))
	rmA, err := openBrowser("http://127.0.0.1:1/#token=a")
	if err != nil {
		t.Fatal(err)
	}
	rmB, err := openBrowser("http://127.0.0.1:2/#token=b")
	if err != nil {
		t.Fatal(err)
	}
	// The stub openers append in the background: a write that lands in TempDir's cleanup fails it ("directory not empty").
	for i := 0; ; i++ {
		if b, _ := os.ReadFile(log); strings.Count(string(b), "\n") == 2 {
			break
		}
		if i == 500 {
			t.Fatalf("the opener stubs did not run: %s", log)
		}
		time.Sleep(10 * time.Millisecond)
	}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(socketPath()), "studio-open*"))
	if len(files) != 2 {
		t.Fatalf("want one opener file per launch, got %v", files)
	}
	rmA()
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(socketPath()), "studio-open*"))
	if len(left) != 1 {
		t.Fatalf("remove must delete only its own file, left %v", left)
	}
	if b, _ := os.ReadFile(left[0]); !strings.Contains(string(b), "token=b") {
		t.Fatalf("second launch lost its link: %s", b)
	}
	rmB()
}

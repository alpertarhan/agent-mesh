package main

import (
	"context"
	"net"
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

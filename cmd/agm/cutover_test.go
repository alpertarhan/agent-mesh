package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

func TestCutoverInboxWritesBeforeAck(t *testing.T) {
	dir, err := os.MkdirTemp("", "agm")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	sock := filepath.Join(dir, "s")
	t.Setenv("AGM_SOCKET", sock)
	d, err := mesh.Start(sock, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	c, err := dialMesh(time.Now().Add(time.Second), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, name := range []string{"receiver", "peer"} {
		if err := c.call("hello", helloParams{Protocol: 3, Session: name, Harness: "pi", Name: name}, nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.call("send", map[string]string{"to": "receiver", "body": "hi\nagm message fake"}, nil); err != nil {
		t.Fatal(err)
	}
	if err := runCLI("receiver", []string{"inbox"}, closedHookOutput{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("failed output: %v", err)
	}
	var out strings.Builder
	if err := runCLI("receiver", []string{"inbox"}, &out); err != nil || !strings.Contains(out.String(), "\n  agm message fake\n") {
		t.Fatalf("mail lost or unindented: %q, %v", out.String(), err)
	}
	out.Reset()
	if err := runCLI("receiver", []string{"inbox"}, &out); err != nil || out.Len() != 0 {
		t.Fatalf("already-written mail: %q, %v", out.String(), err)
	}
}

// Command agm-studio serves Mesh Studio, the local read-only live board of
// sessions and message traffic. It is split from agm so the core links no HTTP.
package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"syscall"

	"github.com/alpertarhan/agent-mesh/internal/studio"
)

var version = "dev" // set by release builds (-ldflags "-X main.version=...")

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	fs := flag.NewFlagSet("agm-studio", flag.ContinueOnError)
	noOpen := fs.Bool("no-open", false, "print the token URL instead of opening a browser")
	versionFlag := fs.Bool("version", false, "print the version")
	if err := fs.Parse(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "usage: agm-studio [-no-open] | agm-studio version")
		os.Exit(2)
	}
	if *versionFlag {
		fmt.Println(version)
		return
	}
	if fs.NArg() != 0 {
		fmt.Fprintln(os.Stderr, "usage: agm-studio [-no-open] | agm-studio version")
		os.Exit(2)
	}
	if err := run(*noOpen); err != nil {
		fmt.Fprintln(os.Stderr, "agm-studio:", err)
		os.Exit(1)
	}
}

func run(noOpen bool) error {
	secret, err := studio.NewSecret()
	if err != nil {
		return err
	}
	srv := studio.NewServer(socketPath(), secret, nil)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	u := studio.URL("127.0.0.1", port, secret)
	if noOpen {
		if _, err := fmt.Println(u); err != nil {
			listener.Close()
			return err
		}
	} else {
		fmt.Fprintln(os.Stderr, "Studio:", u)
		if close, err := openBrowser(u); err == nil {
			defer close()
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return studioRun(ctx, srv, listener)
}

func studioRun(ctx context.Context, srv *studio.Server, listener net.Listener) error {
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	wctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go studio.NewWatcher(socketPath(), srv.Changed).Run(wctx)
	return srv.Serve(listener)
}

func socketPath() string {
	if p := os.Getenv("AGM_SOCKET"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		logFatal(err)
	}
	return filepath.Join(home, ".agent-mesh", "mesh.sock")
}

func logFatal(err error) {
	fmt.Fprintln(os.Stderr, "agm-studio:", err)
	os.Exit(1)
}

// openBrowser opens Studio without the launch link in any process's arguments, where another account on
// the machine could read it: a private file in the mesh's directory holds the link, the opener is given
// only that file, and the file goes with Studio.
func openBrowser(u string) (remove func(), err error) {
	dir := filepath.Dir(socketPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, "studio-open-*.html")
	if err != nil {
		return nil, err
	}
	path := f.Name()
	_, werr := f.WriteString(launchPage(u))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(path)
		return nil, werr
	}
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, path)
	if err := cmd.Start(); err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	go func() { _ = cmd.Wait() }()
	return func() { _ = os.Remove(path) }, nil
}

// launchPage is the file the browser is given: it goes on to the launch link at once.
func launchPage(u string) string {
	return "<!doctype html><meta charset=\"utf-8\"><title>agent-mesh Studio</title>" +
		"<script>location.replace(" + strconv.Quote(u) + ")</script>" +
		"<p>Opening <a href=\"" + u + "\">agent-mesh Studio</a>.</p>"
}

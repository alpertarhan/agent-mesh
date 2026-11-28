package main

import (
	"context"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"syscall"

	"github.com/alpertarhan/agent-mesh/internal/studio"
)

func studioCommand(args []string) error {
	fs := flag.NewFlagSet("studio", flag.ContinueOnError)
	noOpen := fs.Bool("no-open", false, "print the token URL instead of opening a browser")
	if err := parse(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usageErr("studio [-no-open]")
	}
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
	if *noOpen {
		if err := printlnOut(u); err != nil {
			listener.Close()
			return err
		}
	} else {
		fmt.Fprintln(os.Stderr, "Studio:", u)
		openBrowser(u)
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

func openBrowser(u string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	cmd := exec.Command(name, u)
	if err := cmd.Start(); err == nil {
		go cmd.Wait()
	}
}

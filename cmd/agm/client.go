package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

type meshClient struct {
	net.Conn
	input *bufio.Reader
	id    int
}

func socketPath() string {
	if p := os.Getenv("AGM_SOCKET"); p != "" {
		if path, err := filepath.Abs(p); err == nil {
			return path
		}
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".agent-mesh", "agm.sock")
}

var launchDaemon = func() error { return detach("daemon") }

func dialMesh(deadline time.Time) (*meshClient, error) {
	d := net.Dialer{Deadline: deadline}
	c, err := d.Dial("unix", socketPath())
	if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
		if err := launchDaemon(); err != nil {
			return nil, err
		}
		for c == nil && time.Now().Before(deadline) {
			time.Sleep(min(25*time.Millisecond, time.Until(deadline)))
			c, err = d.Dial("unix", socketPath())
		}
	}
	if err != nil {
		return nil, fmt.Errorf("connect to agent-mesh: %w", err)
	}
	if err := c.SetDeadline(deadline); err != nil {
		c.Close()
		return nil, err
	}
	return &meshClient{Conn: c, input: bufio.NewReader(c)}, nil
}

func detach(args ...string) error {
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(bin, args...)
	if args[0] == "daemon" {
		if cmd.Dir, err = os.UserHomeDir(); err != nil {
			return err
		}
		cmd.Env = append(os.Environ(), "AGM_SOCKET="+socketPath())
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

type protocolError string

func (e protocolError) Error() string { return string(e) }

func (c *meshClient) call(method string, params, out any) error {
	c.id++
	req := map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params}
	if params == nil {
		delete(req, "params")
	}
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return err
	}
	line, err := c.input.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return err
	}
	var r struct {
		JSONRPC string
		ID      int
		Error   *struct {
			Code    int
			Message string
			Data    struct{ Protocol int }
		}
		Result json.RawMessage
	}
	if err != nil || json.Unmarshal(line, &r) != nil || r.JSONRPC != "2.0" || r.ID != c.id {
		return protocolError(socketPath() + " is not an agent-mesh daemon: check AGM_SOCKET")
	}
	if r.Error != nil {
		if r.Error.Code == 5 {
			return protocolError(fmt.Sprintf("the daemon speaks protocol %d, not 3: run agm install, then restart this session", r.Error.Data.Protocol))
		}
		return fmt.Errorf("%s: %s", method, r.Error.Message)
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

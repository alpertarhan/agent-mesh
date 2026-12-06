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
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".agent-mesh", "mesh.sock")
}

func dialMesh(deadline time.Time, start func() error) (*meshClient, error) {
	d := net.Dialer{Deadline: deadline}
	c, err := d.Dial("unix", socketPath())
	if start != nil && (errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED)) {
		if err := start(); err != nil {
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
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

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
	if err != nil {
		return err
	}
	var r struct {
		JSONRPC string
		ID      int
		Error   *struct{ Message string }
		Result  json.RawMessage
	}
	if json.Unmarshal(line, &r) != nil || r.JSONRPC != "2.0" || r.ID != c.id {
		return errors.New("unexpected daemon response; stop any older agm daemon and retry")
	}
	if r.Error != nil {
		return fmt.Errorf("%s: %s", method, r.Error.Message)
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

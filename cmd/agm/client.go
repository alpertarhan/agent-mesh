package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/mesh"
)

type meshClient struct {
	net.Conn
	input    *bufio.Reader
	id       int
	deadline time.Time
	session  string
}

// Close forwards to the current Conn so deferred c.Close() still closes a replacement
// connection swapped in by idle-redial or waitCLI reconnect.
func (c *meshClient) Close() error {
	if c.Conn == nil {
		return nil
	}
	return c.Conn.Close()
}

type meshError struct {
	code int
	msg  string
}

func (e *meshError) Error() string { return e.msg }

func isRPCError(err error, code int) bool {
	var me *meshError
	return errors.As(err, &me) && me.code == code
}

func socketPath() string {
	if p := os.Getenv("AGM_SOCKET"); p != "" {
		if path, err := filepath.Abs(p); err == nil {
			p = path
		}
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".agent-mesh", "agm.sock")
}

var launchDaemon = func() error { return detach("daemon") }

func dialMesh(deadline time.Time) (*meshClient, error) {
	sock := socketPath()
	if err := mesh.CheckSocketPath(sock); err != nil {
		return nil, err
	}
	// A missing directory is the daemon's to create; one that exists must be ours, or we
	// could be talking to another user's daemon.
	if err := mesh.CheckPrivateDir(filepath.Dir(sock)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	d := net.Dialer{Deadline: deadline}
	c, err := d.Dial("unix", sock)
	if daemonAbsent(err) {
		if err := launchDaemon(); err != nil {
			return nil, err
		}
		for c == nil && time.Now().Before(deadline) {
			time.Sleep(min(25*time.Millisecond, time.Until(deadline)))
			c, err = d.Dial("unix", sock)
		}
		if err != nil {
			return nil, fmt.Errorf("%w; run agm daemon to see why", err)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("connect to agent-mesh: %w", err)
	}
	if err := c.SetDeadline(deadline); err != nil {
		c.Close()
		return nil, err
	}
	return &meshClient{Conn: c, input: bufio.NewReader(c), deadline: deadline}, nil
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
	cmd.SysProcAttr = detachAttr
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
	err := json.NewEncoder(c).Encode(req)
	var line []byte
	if err == nil {
		line, err = c.input.ReadBytes('\n')
	}
	if err != nil && len(line) == 0 {
		// A daemon exiting for idle can close a connection it accepted without reading it.
		// The first request is hello or list, so it is safe to send once more on a new connection.
		if c.id == 1 && (errors.Is(err, io.EOF) || connDropped(err)) {
			n, err := dialMesh(c.deadline)
			if err != nil {
				return err
			}
			_ = c.Close()
			c.Conn, c.input = n.Conn, n.input
			return c.call(method, params, out)
		}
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
	if err != nil || json.Unmarshal(line, &r) != nil || r.JSONRPC != "2.0" || r.ID != c.id && (r.Error == nil || r.Error.Code != 3) {
		return fmt.Errorf("%s is not an agent-mesh daemon: check AGM_SOCKET", socketPath())
	}
	if r.Error != nil {
		p, _ := params.(map[string]any)
		to, _ := p["to"].(string)
		rpcErr := func(msg string) error { return &meshError{code: r.Error.Code, msg: msg} }
		switch r.Error.Code {
		case 2:
			if p["reply_to"] != nil {
				return rpcErr("the original sender is no longer on the mesh")
			}
			if to != "" {
				return rpcErr(fmt.Sprintf("no agent named %q; agm list shows who is on the mesh", to))
			}
			if hp, ok := params.(helloParams); ok && hp.Session != "" {
				if hp.source != "" {
					return rpcErr(fmt.Sprintf("no agent matches session %q (from %s); agm list shows who is on the mesh", hp.Session, hp.source))
				}
				return rpcErr(fmt.Sprintf("no agent matches session %q; agm list shows who is on the mesh", hp.Session))
			}
			return rpcErr("no agent matches this session; agm list shows who is on the mesh")
		case 3:
			return rpcErr("the text is over 4,000 bytes, counting two more for each line after the first; put it in a file and send the path")
		case 4:
			if to == "" {
				return rpcErr("the recipient's mailbox is full")
			}
			return rpcErr(fmt.Sprintf("%s's mailbox is full", to))
		case 5:
			return rpcErr(fmt.Sprintf("the daemon speaks protocol %d, not 3: run agm install, then restart this session", r.Error.Data.Protocol))
		case -32601:
			if method == "rename" {
				return rpcErr("the running daemon does not support rename; restart it with the updated agm")
			}
		case -32602:
			if method == "rename" {
				return rpcErr("name must contain a letter a-z or a digit")
			}
			if method == "hello" { // neither a session nor an ancestor to bind by
				return rpcErr("no agent matches this session; agm list shows who is on the mesh")
			}
			return rpcErr("text must be non-blank UTF-8 without control, format, or line and paragraph separator characters except tabs and newlines; reply IDs must be 32 lowercase hex digits")
		}
		return rpcErr(fmt.Sprintf("%s: %s", method, r.Error.Message))
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

package main

import (
	"bufio"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"time"
	"unicode/utf8"
)

const (
	protocol     = 3
	unknownAgent = 2
	mailboxFull  = 4
	callTimeout  = 10 * time.Second
)

type client struct {
	net.Conn
	in *bufio.Reader
	id int
}

type rpcError struct {
	Code    int
	Message string
	Data    struct{ Protocol int }
}

func (e *rpcError) Error() string {
	if e.Code == 5 {
		return fmt.Sprintf("daemon speaks protocol %d, need %d", e.Data.Protocol, protocol)
	}
	return fmt.Sprintf("rpc %d: %q", e.Code, e.Message)
}

func isRPC(err error, code int) bool {
	e, ok := errors.AsType[*rpcError](err)
	return ok && e.Code == code
}

func dial(socket string) (*client, error) {
	c, err := net.DialTimeout("unix", socket, callTimeout)
	if err != nil {
		return nil, err
	}
	return &client{Conn: c, in: bufio.NewReader(c)}, nil
}

// A send with a lost answer may already be on disk. Never replay it here.
func (c *client) call(method string, params, out any) error {
	if err := c.SetDeadline(time.Now().Add(callTimeout)); err != nil {
		return err
	}
	c.id++
	req := map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params}
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	line := []byte{}
	for {
		part, err := c.in.ReadSlice('\n')
		if len(line)+len(part) > 4<<20 {
			return fmt.Errorf("%s: response over 4 MiB", method)
		}
		line = append(line, part...)
		if err == nil {
			break
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return fmt.Errorf("%s: %w", method, err)
		}
	}
	var resp struct {
		JSONRPC string
		ID      int
		Error   *rpcError
		Result  json.RawMessage
	}
	if !utf8.Valid(line) || json.Unmarshal(line, &resp) != nil || resp.JSONRPC != "2.0" || resp.ID != c.id {
		return fmt.Errorf("%s: invalid JSON-RPC response", method)
	}
	if resp.Error != nil {
		if resp.Result != nil || resp.Error.Message == "" {
			return fmt.Errorf("%s: malformed RPC error", method)
		}
		return fmt.Errorf("%s: %w", method, resp.Error)
	}
	if len(resp.Result) == 0 || resp.Result[0] != '{' || json.Unmarshal(resp.Result, out) != nil {
		return fmt.Errorf("%s: invalid result", method)
	}
	return nil
}

type helloParams struct {
	Protocol int    `json:"protocol"`
	Session  string `json:"session"`
	Harness  string `json:"harness,omitempty"`
	Name     string `json:"name,omitempty"`
	Live     bool   `json:"live,omitempty"`
	State    string `json:"state,omitempty"`
	TTL      int    `json:"ttl,omitempty"`
	Cwd      string `json:"cwd,omitempty"`
}

var agentName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

func (c *client) hello(p helloParams) (string, error) {
	p.Protocol = protocol
	var out struct{ Session, Name string }
	if err := c.call("hello", p, &out); err != nil {
		return "", err
	}
	if out.Session != p.Session || !agentName.MatchString(out.Name) {
		return "", errors.New("invalid hello identity")
	}
	return out.Name, nil
}

func (c *client) bind(session string) (string, error) {
	return c.hello(helloParams{Session: session})
}

func (c *client) probe() error {
	_, err := c.bind("bridge/probe/" + rand.Text())
	if isRPC(err, unknownAgent) {
		return nil
	}
	if err == nil {
		return errors.New("daemon bound an unknown probe session")
	}
	return err
}

type agent struct {
	Name, Harness, State, Cwd string
	Since                     time.Time
	Pending                   *int
}

var rank = map[string]int{"busy": 0, "waiting": 0, "idle": 0, "unknown": 1, "offline": 2}

func (c *client) list() ([]agent, error) {
	var out struct{ Agents []agent }
	if err := c.call("list", struct{}{}, &out); err != nil {
		return nil, err
	}
	if out.Agents == nil {
		return nil, errors.New("list: missing agents")
	}
	seen := map[string]bool{}
	for _, a := range out.Agents {
		_, known := rank[a.State]
		valid := agentName.MatchString(a.Name) && a.Harness != "" && known && !a.Since.IsZero()
		if !valid || seen[a.Name] || a.Pending == nil || *a.Pending < 0 {
			return nil, errors.New("list: incomplete or duplicate agent")
		}
		seen[a.Name] = true
	}
	return out.Agents, nil
}

type sendParams struct {
	To      string `json:"to,omitempty"`
	Body    string `json:"body"`
	ReplyTo string `json:"reply_to,omitempty"`
	Ask     bool   `json:"ask,omitempty"`
}

func (c *client) send(p sendParams) (string, error) {
	var out struct{ ID string }
	if err := c.call("send", p, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", errors.New("send: missing id")
	}
	return out.ID, nil
}

type message struct {
	ID, From, Body string
	ReplyTo        string `json:"reply_to"`
	Ask            bool
}

func (c *client) inbox() ([]message, error) {
	var out struct{ Messages []message }
	if err := c.call("inbox", map[string]int{"max_bytes": 4000}, &out); err != nil {
		return nil, err
	}
	if out.Messages == nil {
		return nil, errors.New("inbox: missing messages")
	}
	for _, m := range out.Messages {
		if m.ID == "" || !agentName.MatchString(m.From) || m.Body == "" {
			return nil, errors.New("inbox: incomplete message")
		}
	}
	return out.Messages, nil
}

func (c *client) ack(id string) error {
	return c.call("ack", map[string][]string{"ids": {id}}, &struct{}{})
}

func (c *client) bye() error {
	return c.call("bye", struct{}{}, &struct{}{})
}

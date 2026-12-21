package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/textproto"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	codexIOTimeout  = 20 * time.Second
	codexMaxMessage = 16 << 20
	codexMaxPages   = 100
)

var errCodexTurnStart = errors.New("codex turn/start")

// A lost response may replay accepted mail later; never ack without acceptance.
func codexDeliverTurn(thread, text string) error {
	userHome, _ := os.UserHomeDir()
	sock := filepath.Join(codexDir(userHome), "app-server-control", "app-server-control.sock")
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return fmt.Errorf("codex app-server unavailable: %w", err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(codexIOTimeout)); err != nil {
		return err
	}
	w := &codexWire{conn: conn, r: bufio.NewReader(conn)}
	if err := w.upgrade(); err != nil {
		return err
	}
	if err := w.call("initialize", map[string]any{"clientInfo": map[string]string{"name": "agent-mesh", "version": version}}, nil); err != nil {
		return err
	}
	if err := w.write(0x1, []byte(`{"method":"initialized"}`)); err != nil {
		return err
	}
	if err := w.threadLoaded(thread); err != nil {
		return err
	}
	input := []map[string]string{{"type": "text", "text": text}}
	return w.call("turn/start", map[string]any{"threadId": thread, "input": input}, nil)
}

func (w *codexWire) threadLoaded(thread string) error {
	cursor := ""
	seen := map[string]struct{}{}
	for range codexMaxPages {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var loaded struct {
			Data       []string `json:"data"`
			NextCursor string   `json:"nextCursor"`
		}
		if err := w.call("thread/loaded/list", params, &loaded); err != nil {
			return err
		}
		if slices.Contains(loaded.Data, thread) {
			return nil
		}
		if loaded.NextCursor == "" {
			return errors.New("codex thread not loaded")
		}
		if _, dup := seen[loaded.NextCursor]; dup {
			return fmt.Errorf("codex thread/loaded/list: duplicate cursor %q", loaded.NextCursor)
		}
		seen[loaded.NextCursor] = struct{}{}
		cursor = loaded.NextCursor
	}
	return errors.New("codex thread/loaded/list: too many pages")
}

type codexWire struct {
	conn   net.Conn
	r      *bufio.Reader
	nextID int
}

func (w *codexWire) upgrade() error {
	var key [16]byte
	rand.Read(key[:])
	_, err := fmt.Fprintf(w.conn, "GET / HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\n"+
		"Connection: Upgrade\r\nSec-WebSocket-Key: %s\r\nSec-WebSocket-Version: 13\r\n\r\n",
		base64.StdEncoding.EncodeToString(key[:]))
	if err != nil {
		return err
	}
	tp := textproto.NewReader(w.r)
	status, err := tp.ReadLine()
	if err != nil {
		return err
	}
	if _, err := tp.ReadMIMEHeader(); err != nil {
		return err
	}
	if f := strings.Fields(status); len(f) < 2 || f[1] != "101" {
		return fmt.Errorf("codex app-server: websocket upgrade: %s", status)
	}
	return nil
}

// call sends a request and waits for its response, skipping notifications.
func (w *codexWire) call(method string, params, out any) error {
	w.nextID++
	req, _ := json.Marshal(map[string]any{"id": w.nextID, "method": method, "params": params})
	if err := w.write(0x1, req); err != nil {
		return err
	}
	for {
		data, err := w.read()
		if err != nil {
			return fmt.Errorf("codex app-server connection lost: %w", err)
		}
		var m struct {
			ID     int
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		if json.Unmarshal(data, &m) != nil || m.ID != w.nextID {
			continue
		}
		if m.Error != nil {
			if method == "turn/start" {
				return fmt.Errorf("%w: %s", errCodexTurnStart, m.Error.Message)
			}
			return fmt.Errorf("codex %s: %s", method, m.Error.Message)
		}
		return json.Unmarshal(m.Result, &out) // a nil out discards the result
	}
}

// write sends one final, masked client frame.
func (w *codexWire) write(op byte, data []byte) error {
	frame := []byte{0x80 | op}
	switch n := len(data); {
	case n < 126:
		frame = append(frame, 0x80|byte(n))
	case n < 1<<16:
		frame = binary.BigEndian.AppendUint16(append(frame, 0x80|126), uint16(n))
	default:
		frame = binary.BigEndian.AppendUint64(append(frame, 0x80|127), uint64(n))
	}
	var mask [4]byte
	rand.Read(mask[:])
	frame = append(frame, mask[:]...)
	for i, b := range data {
		frame = append(frame, b^mask[i%4])
	}
	_, err := w.conn.Write(frame)
	return err
}

// read returns the next data message, answering pings and joining fragments.
func (w *codexWire) read() ([]byte, error) {
	var msg []byte
	for {
		var head struct{ Flags, Len byte }
		err := binary.Read(w.r, binary.BigEndian, &head)
		size := uint64(head.Len & 0x7f)
		switch {
		case err != nil:
		case size == 126:
			var n uint16
			err = binary.Read(w.r, binary.BigEndian, &n)
			size = uint64(n)
		case size == 127:
			err = binary.Read(w.r, binary.BigEndian, &size)
		}
		if err != nil {
			return nil, err
		}
		if size > codexMaxMessage-uint64(len(msg)) {
			return nil, errors.New("codex app-server: message too large")
		}
		payload := make([]byte, size)
		if _, err := io.ReadFull(w.r, payload); err != nil {
			return nil, err
		}
		switch head.Flags & 0x0f {
		case 0x8:
			return nil, io.EOF
		case 0x9:
			if err := w.write(0xA, payload); err != nil {
				return nil, err
			}
		case 0x0, 0x1, 0x2:
			msg = append(msg, payload...)
			if head.Flags&0x80 != 0 {
				return msg, nil
			}
		}
	}
}

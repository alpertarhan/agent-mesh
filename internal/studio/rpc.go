package studio

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// FetchSnapshot talks to the daemon over a direct Unix dial. It never
// starts or wakes a daemon: a missing socket is returned as an error.
func FetchSnapshot(ctx context.Context, socketPath string) (Snapshot, error) {
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", socketPath)
	if err != nil {
		return Snapshot{}, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return Snapshot{}, err
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 64<<10), broker.MaxFrame)
	var nextID int64
	call := func(req broker.Request) (json.RawMessage, error) {
		nextID++
		req.ID = nextID
		data, err := json.Marshal(req)
		if err != nil {
			return nil, err
		}
		if _, err := conn.Write(append(data, '\n')); err != nil {
			return nil, err
		}
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return nil, err
			}
			return nil, errors.New("daemon closed connection without a response")
		}
		var frame struct {
			ID     int64           `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *broker.Error   `json:"error"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			return nil, err
		}
		if frame.ID != req.ID {
			return nil, fmt.Errorf("daemon responded out of order: got %d, want %d", frame.ID, req.ID)
		}
		if frame.Error != nil {
			return nil, frame.Error
		}
		if len(frame.Result) == 0 {
			return nil, errors.New("daemon returned no result")
		}
		return frame.Result, nil
	}
	var caps map[string]int
	raw, err := call(broker.Request{Op: "protocol"})
	if err != nil {
		return Snapshot{}, err
	}
	if err := json.Unmarshal(raw, &caps); err != nil {
		return Snapshot{}, err
	}
	var sessions []broker.SessionInfo
	raw, err = call(broker.Request{Op: "list"})
	if err != nil {
		return Snapshot{}, err
	}
	if err := json.Unmarshal(raw, &sessions); err != nil {
		return Snapshot{}, err
	}
	if sessions == nil {
		sessions = []broker.SessionInfo{}
	}
	snap := Snapshot{Sessions: sessions, Traffic: []TrafficRow{}}
	if caps["studio_traffic"] >= TrafficSupport {
		snap.TrafficSupported = true
		raw, err = call(broker.Request{Op: "studio_traffic"})
		if err != nil {
			return Snapshot{}, err
		}
		var traffic []TrafficRow
		if err := json.Unmarshal(raw, &traffic); err != nil {
			return Snapshot{}, err
		}
		if traffic == nil {
			traffic = []TrafficRow{}
		}
		snap.Traffic = traffic
	}
	return snap, nil
}

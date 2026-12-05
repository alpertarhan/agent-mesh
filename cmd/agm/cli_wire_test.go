package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

type wireStep struct {
	op     string
	result any
}

func scriptCLI(t *testing.T, steps ...wireStep) {
	t.Helper()
	ln, err := net.Listen("unix", deadlineTestSocket(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AGM_SOCKET", ln.Addr().String())
	done := make(chan error, 1)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			defer c.Close()
			_ = c.SetDeadline(time.Now().Add(2 * time.Second))
			dec, enc := json.NewDecoder(c), json.NewEncoder(c)
			for _, step := range steps {
				var req broker.Request
				if err = dec.Decode(&req); err != nil {
					break
				}
				if req.Op != step.op {
					err = fmt.Errorf("received %s, want %s", req.Op, step.op)
					break
				}
				resp := broker.Response{ID: req.ID, Result: step.result}
				if e, ok := step.result.(*broker.Error); ok {
					resp.Result, resp.Error = nil, e
				}
				if err = enc.Encode(resp); err != nil {
					break
				}
			}
		}
		done <- err
	}()
	t.Cleanup(func() {
		ln.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func TestReportToJSONDoesNotResolveAfterCommit(t *testing.T) {
	clearIdentityEnv(t)
	t.Setenv("PI_SESSION_ID", "worker")
	scriptCLI(t, wireStep{"hello", nil}, wireStep{"protocol", map[string]int{"protocol": broker.Protocol, "report_to": 1}},
		wireStep{"resolve", broker.SessionInfo{ID: "lead"}}, wireStep{"report_to", nil})
	out, stderr, code := agm(t, "", "report-to", "-json", "lead")
	if code != 0 || stderr != "" || strings.TrimSpace(out) != `{"cleared":false,"reports_to":"lead","session":"worker"}` {
		t.Fatalf("report-to -json: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}

func TestKeyedAskReadsCapabilitiesOnce(t *testing.T) {
	scriptCLI(t, wireStep{"protocol", map[string]int{"protocol": broker.Protocol, "idempotency": 1}},
		wireStep{"resolve", broker.SessionInfo{ID: "worker"}}, wireStep{"hello", nil},
		wireStep{"send", broker.Message{ID: "0123456789abcdef", To: "lead"}})
	out, stderr, code := agm(t, "worker", "ask", "-key", "try-once", "-no-wait", "-json", "lead", "please check")
	if code != 0 || stderr != "" || !strings.Contains(out, "0123456789abcdef") {
		t.Fatalf("keyed ask: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}

func TestWhoamiAncestryUsesOneRoster(t *testing.T) {
	clearIdentityEnv(t)
	scriptCLI(t, wireStep{"list", []broker.SessionInfo{{ID: "parent", Name: "my parent", PID: os.Getppid()}}})
	out, stderr, code := agm(t, "", "whoami", "-json")
	var who whoami
	if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &who) != nil || who.ID != "parent" ||
		!who.Registered || who.Session == nil || who.Session.Name != "my parent" || !strings.Contains(who.Source, "process ancestry") {
		t.Fatalf("whoami -json: exit %d, stdout %q, stderr %q", code, out, stderr)
	}
}

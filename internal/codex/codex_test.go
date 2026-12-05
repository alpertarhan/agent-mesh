package codex

import (
	"bufio"
	"io"
	"net"
	"net/textproto"
	"strings"
	"testing"
)

func TestHandshakeResponse(t *testing.T) {
	for _, tc := range []struct {
		name  string
		resp  string
		valid bool
	}{
		{
			name:  "switching protocols",
			resp:  "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n",
			valid: true,
		},
		{
			name:  "bad request",
			resp:  "HTTP/1.1 400 Bad Request\r\nContent-Length: 0\r\n\r\n",
			valid: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clientConn, serverConn := net.Pipe()
			defer clientConn.Close()
			defer serverConn.Close()
			go func() {
				_, _ = textproto.NewReader(bufio.NewReader(serverConn)).ReadMIMEHeader()
				_, _ = io.WriteString(serverConn, tc.resp)
			}()
			c := &client{nc: clientConn, r: bufio.NewReader(clientConn)}
			err := c.handshake()
			if tc.valid && err != nil {
				t.Fatalf("handshake = %v, want success", err)
			}
			if !tc.valid && err == nil {
				t.Fatal("handshake succeeded for a 400 response")
			}
			if !tc.valid && !strings.Contains(err.Error(), "400") {
				t.Fatalf("handshake error %v does not name the status", err)
			}
		})
	}
}

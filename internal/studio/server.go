package studio

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/alpertarhan/agent-mesh/internal/broker"
)

// Server is a loopback-only Studio HTTP host. It opens no broker connection
// of its own: snapshots dial on demand, and /api/lease is only a presence
// stream which never contacts the broker.
type Server struct {
	secret         string
	fetch          func(context.Context) (Snapshot, error)
	fetchMessage   func(context.Context, string) (*broker.Message, error)
	subs           map[chan struct{}]struct{}
	server         *http.Server
	listener       net.Listener
	shutdownCtx    context.Context
	shutdownCancel context.CancelFunc
	mu             sync.Mutex
	leases         int
	timer          *time.Timer
	launchTimeout  time.Duration
	graceTimeout   time.Duration
	launch         *time.Timer // the timer armed at Serve, for the launch link
	stderr         io.Writer
}

// NewServer returns a Studio host for socketPath. A nil fetch uses the
// package's direct Unix dial.
func NewServer(socketPath, secret string, fetch func(context.Context) (Snapshot, error)) *Server {
	if fetch == nil {
		fetch = func(ctx context.Context) (Snapshot, error) { return FetchSnapshot(ctx, socketPath) }
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Server{
		secret: secret,
		fetch:  fetch,
		fetchMessage: func(ctx context.Context, id string) (*broker.Message, error) {
			return FetchMessage(ctx, socketPath, id)
		},
		subs:           map[chan struct{}]struct{}{},
		shutdownCtx:    ctx,
		shutdownCancel: cancel,
		stderr:         os.Stderr,
		launchTimeout:  30 * time.Second,
		graceTimeout:   5 * time.Second,
	}
	s.server = &http.Server{
		Handler:           http.HandlerFunc(s.handle),
		MaxHeaderBytes:    16 << 10,
		IdleTimeout:       90 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
	}
	return s
}

// Changed wakes every open /api/events stream. It never blocks; signals that
// arrive while a stream is busy coalesce into one.
func (s *Server) Changed() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for ch := range s.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// Serve accepts HTTP on listener until shutdown.
func (s *Server) Serve(listener net.Listener) error {
	s.listener = listener
	s.mu.Lock()
	s.armTimeout(s.launchTimeout)
	s.launch = s.timer
	s.mu.Unlock()
	defer func() { s.mu.Lock(); s.disarmTimeout(); s.mu.Unlock() }()
	err := s.server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// armTimeout and disarmTimeout run under mu: a callback already waiting on
// the lock must not close the host after a new tab has taken a lease.
func (s *Server) armTimeout(d time.Duration) {
	var timer *time.Timer
	timer = time.AfterFunc(d, func() {
		s.mu.Lock()
		expired := s.timer == timer && s.leases == 0
		if expired {
			s.shutdownCancel()
		}
		unopened := expired && timer == s.launch
		s.mu.Unlock()
		if unopened {
			fmt.Fprintln(s.stderr, "agm studio: the launch link expired unopened")
		}
		if expired {
			_ = s.Close()
		}
	})
	s.timer = timer
}

func (s *Server) disarmTimeout() {
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

func (s *Server) Close() error {
	s.shutdownCancel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.server.Shutdown(ctx)
}

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Host != s.listener.Addr().String() {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid host"})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		if !s.authorized(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
	}
	switch r.URL.EscapedPath() {
	case "/api/snapshot":
		s.handleSnapshot(w, r)
	case "/api/events":
		s.handleEvents(w, r)
	case "/api/message":
		s.handleMessage(w, r)
	case "/api/close":
		s.handleClose(w, r)
	case "/api/lease":
		s.handleLease(w, r)
	default:
		if strings.HasPrefix(r.URL.Path, "/api/") {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
			return
		}
		s.handleAsset(w, r)
	}
}

func (s *Server) authorized(r *http.Request) bool {
	const prefix = "Bearer "
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, prefix) || s.secret == "" {
		return false
	}
	got := strings.TrimSpace(auth[len(prefix):])
	return subtle.ConstantTimeCompare([]byte(got), []byte(s.secret)) == 1
}

func (s *Server) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	snap, err := s.fetch(r.Context())
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "daemon unavailable"})
		return
	}
	if snap.Sessions == nil {
		snap.Sessions = []SessionView{}
	}
	if snap.Traffic == nil {
		snap.Traffic = []TrafficRow{}
	}
	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	sub := make(chan struct{}, 1)
	s.mu.Lock()
	s.subs[sub] = struct{}{}
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.subs, sub); s.mu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	send := func() bool {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		snap, err := s.fetch(ctx)
		cancel()
		var data []byte
		if err != nil {
			data = []byte(`{"daemon":false}`)
		} else {
			if snap.Sessions == nil {
				snap.Sessions = []SessionView{}
			}
			if snap.Traffic == nil {
				snap.Traffic = []TrafficRow{}
			}
			data, _ = json.Marshal(struct {
				Daemon bool `json:"daemon"`
				Snapshot
			}{true, snap})
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	if !send() {
		return
	}
	beat := time.NewTicker(15 * time.Second)
	defer beat.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-s.shutdownCtx.Done():
			return
		case <-sub:
			if !send() {
				return
			}
		case <-beat.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handleMessage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	id := r.URL.Query().Get("id")
	if id == "" || len(id) > 128 || !utf8.ValidString(id) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad_request"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	m, err := s.fetchMessage(ctx, id)
	if errors.Is(err, ErrUnknownMessage) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown_message"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "daemon unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, MessageView{ID: m.ID, From: m.From, To: m.To, Text: m.Text, ReplyTo: m.ReplyTo,
		ExpectsReply: m.ExpectsReply, At: m.At, Attachments: len(m.Attachments)})
}

func (s *Server) handleClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if r.ContentLength != 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request body not allowed"})
		return
	}
	if r.Header.Get("Origin") != "http://"+r.Host {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "invalid origin"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go func() { _ = s.Close() }()
}

func (s *Server) handleLease(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	s.mu.Lock()
	if s.shutdownCtx.Err() != nil {
		s.mu.Unlock()
		http.Error(w, "Studio closed", http.StatusServiceUnavailable)
		return
	}
	s.leases++
	s.disarmTimeout()
	s.mu.Unlock()
	defer s.leaseReleased()
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	select {
	case <-r.Context().Done():
	case <-s.shutdownCtx.Done():
	}
}

func (s *Server) leaseReleased() {
	s.mu.Lock()
	s.leases--
	if s.leases == 0 && s.shutdownCtx.Err() == nil {
		s.armTimeout(s.graceTimeout)
	}
	s.mu.Unlock()
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if name == "" {
		name = "index.html"
	}
	if strings.Contains(name, "..") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid path"})
		return
	}
	data, err := fs.ReadFile(distRoot, name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	w.Header().Set("Content-Type", contentType(name))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'none'")
	_, _ = w.Write(data)
}

func contentType(name string) string {
	switch path.Ext(name) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".json":
		return "application/json"
	case ".svg":
		return "image/svg+xml"
	case ".png":
		return "image/png"
	case ".ico":
		return "image/x-icon"
	case ".woff2":
		// A browser refuses a font served as anything else while nosniff is set.
		return "font/woff2"
	case ".txt", ".md":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// NewSecret returns a random per-launch token for the Studio URL fragment.
func NewSecret() (string, error) {
	b := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// URL is the browser entry point. The token lives only in the fragment.
func URL(host string, port int, secret string) string {
	return "http://" + host + ":" + strconv.Itoa(port) + "/#token=" + secret
}

// Package wsserver is the HTTP surface of the separate WebSocket service
// (cmd/ws): it upgrades sockets for clients whose token the main service accepts and reports
// liveness and readiness. Frames reach the hub from the SNS-fed queue.
package wsserver

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/ekhrunov/messenger/server/internal/middleware"
	"github.com/ekhrunov/messenger/server/internal/requestorigin"
	"github.com/ekhrunov/messenger/server/internal/ws"
	"github.com/gorilla/websocket"
)

// MaxSocketLifetime bounds one socket so clients reconnect and their token is checked again.
const MaxSocketLifetime = 12 * time.Hour

type server struct {
	auth     TokenValidator
	hub      *ws.Hub
	logger   *slog.Logger
	ready    func() bool
	upgrader websocket.Upgrader
}

// New returns the service handler. ready reports whether the event queue is
// subscribed; /ready answers 503 until then. rateLimit guards the upgrade
// handshake by client IP.
func New(auth TokenValidator, hub *ws.Hub, logger *slog.Logger, ready func() bool, rateLimit middleware.RateLimitConfig) http.Handler {
	s := &server{
		auth:   auth,
		hub:    hub,
		logger: logger,
		ready:  ready,
		upgrader: websocket.Upgrader{
			CheckOrigin: func(r *http.Request) bool {
				return requestorigin.MatchesPublicOrigin(r, r.Header.Get("Origin"))
			},
		},
	}

	limit := middleware.RateLimit(rateLimit, middleware.IPKey)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, _ *http.Request) {
		if !s.ready() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("GET /api/v1/ws", limit(http.HandlerFunc(s.serveWS)))

	return middleware.Logging(logger)(mux)
}

func (s *server) serveWS(w http.ResponseWriter, r *http.Request) {
	if !s.ready() {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}

	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		token = bearerToken(r)
	}
	if token == "" {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	userID, err := s.auth.Validate(r.Context(), token)
	if errors.Is(err, ErrUnauthorized) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if err != nil {
		s.logger.Warn("token validation failed", "err", err)
		http.Error(w, "authentication unavailable", http.StatusServiceUnavailable)
		return
	}

	conn, err := s.upgrader.Upgrade(w, r, nil)
	if err != nil {
		s.logger.Warn("websocket upgrade failed", "err", err)
		return
	}

	go ws.Serve(conn, s.hub, userID, s.logger, MaxSocketLifetime)
}

func bearerToken(r *http.Request) string {
	scheme, token, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Authorization")), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

package middleware

import (
	"bufio"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/ekhrunov/messenger/server/internal/version"
)

// healthTracker remembers the last status served by GET /health so only
// changes are logged.
type healthTracker struct {
	mu   sync.Mutex
	seen bool
	last int
}

// observe records status and reports the previous one; changed is false when
// the status equals the previous one.
func (t *healthTracker) observe(status int) (from int, first, changed bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	first = !t.seen
	from = t.last
	changed = first || from != status
	t.seen = true
	t.last = status
	return from, first, changed
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, fmt.Errorf("response does not implement http.Hijacker")
	}
	return hijacker.Hijack()
}

func (w *responseWriter) Flush() {
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *responseWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (w *responseWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

// Logging logs every request, except two probes. GET/HEAD /health is logged
// only when its status changes (and once for the first probe after startup).
// /ready, for any method, is logged only when its status is not 200, so a
// failing readiness probe shows up on every call and a healthy one is silent.
func Logging(logger *slog.Logger) func(http.Handler) http.Handler {
	health := &healthTracker{}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			wrapped := &responseWriter{ResponseWriter: w}
			next.ServeHTTP(wrapped, r)
			status := wrapped.status
			if status == 0 {
				status = http.StatusOK
			}
			if r.URL.Path == "/ready" && status == http.StatusOK {
				return
			}
			if (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == "/health" {
				from, first, changed := health.observe(status)
				if !changed {
					return
				}
				attrs := []any{
					"path", r.URL.Path,
					"to", status,
					"version", version.Version,
					"duration", time.Since(start).String(),
				}
				if first {
					attrs = append(attrs, "from", "none")
				} else {
					attrs = append(attrs, "from", from)
				}
				logger.Info("health state changed", attrs...)
				return
			}
			logger.Info("request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"duration", time.Since(start).String(),
			)
		})
	}
}

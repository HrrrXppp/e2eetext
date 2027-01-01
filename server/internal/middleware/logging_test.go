package middleware

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestLogging_IncludesStatusCode(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	handler := Logging(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/search", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	var entry map[string]any
	if err := json.Unmarshal(logBuf.Bytes(), &entry); err != nil {
		t.Fatalf("decode log entry: %v", err)
	}

	if entry["msg"] != "request" {
		t.Fatalf("msg = %v, want request", entry["msg"])
	}
	if entry["path"] != "/api/v1/search" {
		t.Fatalf("path = %v, want /api/search", entry["path"])
	}
	if status, ok := entry["status"].(float64); !ok || int(status) != http.StatusNotFound {
		t.Fatalf("status = %v, want %d", entry["status"], http.StatusNotFound)
	}
}

func TestLogging_DefaultsToOKWhenWriteHeaderNotCalled(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))

	handler := Logging(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if !strings.Contains(logBuf.String(), `"status":200`) {
		t.Fatalf("log = %q, want status 200", logBuf.String())
	}
}

func healthLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var e map[string]any
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("decode %q: %v", line, err)
		}
		out = append(out, e)
	}
	return out
}

func TestLogging_HealthLogsOnlyStateChanges(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	status := http.StatusOK
	handler := Logging(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
	}))
	probe := func() {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health", nil))
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodHead, "/health", nil))
	}

	for i := 0; i < 5; i++ {
		probe()
	}
	lines := healthLines(t, &logBuf)
	if len(lines) != 1 || lines[0]["msg"] != "health state changed" || lines[0]["from"] != "none" || lines[0]["to"] != float64(200) {
		t.Fatalf("baseline lines = %v", lines)
	}
	if _, ok := lines[0]["version"]; !ok {
		t.Fatalf("baseline line has no version: %v", lines[0])
	}

	logBuf.Reset()
	status = http.StatusInternalServerError
	probe()
	probe()
	status = http.StatusOK
	probe()
	probe()
	lines = healthLines(t, &logBuf)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2: %v", len(lines), lines)
	}
	if lines[0]["from"] != float64(200) || lines[0]["to"] != float64(500) {
		t.Fatalf("first transition = %v", lines[0])
	}
	if lines[1]["from"] != float64(500) || lines[1]["to"] != float64(200) {
		t.Fatalf("second transition = %v", lines[1])
	}
}

func TestLogging_HealthDoesNotAffectOtherPaths(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	handler := Logging(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	for i := 0; i < 3; i++ {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/ping", nil))
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/health", nil))
	}
	if got := len(healthLines(t, &logBuf)); got != 6 {
		t.Fatalf("got %d lines, want 6", got)
	}
}

func TestLogging_HealthConcurrent(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	handler := Logging(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health", nil))
		}()
	}
	wg.Wait()
	if got := len(healthLines(t, &logBuf)); got != 1 {
		t.Fatalf("got %d lines, want 1", got)
	}
}

func TestLogging_ReadyLoggedOnlyWhenNotOK(t *testing.T) {
	tests := []struct {
		name       string
		method     string
		status     int
		wantLogged bool
	}{
		{"get 200 skipped", http.MethodGet, http.StatusOK, false},
		{"head 200 skipped", http.MethodHead, http.StatusOK, false},
		{"post 200 skipped", http.MethodPost, http.StatusOK, false},
		{"get 503 logged", http.MethodGet, http.StatusServiceUnavailable, true},
		{"head 503 logged", http.MethodHead, http.StatusServiceUnavailable, true},
		{"post 500 logged", http.MethodPost, http.StatusInternalServerError, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logBuf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
			handler := Logging(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
			}))

			handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(tt.method, "/ready", nil))

			if got := logBuf.Len() > 0; got != tt.wantLogged {
				t.Fatalf("logged = %v, want %v (log %q)", got, tt.wantLogged, logBuf.String())
			}
			if tt.wantLogged && !strings.Contains(logBuf.String(), `"msg":"request"`) {
				t.Fatalf("log = %q, want a request record", logBuf.String())
			}
		})
	}
}

func TestLogging_ReadyDefaultOKIsSkipped(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	handler := Logging(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))

	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ready", nil))

	if logBuf.Len() != 0 {
		t.Fatalf("log = %q, want none", logBuf.String())
	}
}

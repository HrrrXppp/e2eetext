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
	for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodPost} {
		for _, tc := range []struct {
			status  int
			wantLog bool
		}{
			{http.StatusOK, false},
			{http.StatusServiceUnavailable, true},
		} {
			var logBuf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
			handler := Logging(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
			}))
			// Twice: a failing probe is logged on every call, not only on change.
			for range 2 {
				handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(method, "/ready", nil))
			}
			lines := strings.Count(logBuf.String(), "\n")
			want := 0
			if tc.wantLog {
				want = 2
			}
			if lines != want {
				t.Fatalf("%s /ready status %d: %d log lines, want %d", method, tc.status, lines, want)
			}
		}
	}
}

func TestLogging_ReadyDefaultOKIsNotLogged(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logBuf, nil))
	handler := Logging(logger)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/ready", nil))
	if logBuf.Len() != 0 {
		t.Fatalf("implicit 200 on /ready was logged: %s", logBuf.String())
	}
}

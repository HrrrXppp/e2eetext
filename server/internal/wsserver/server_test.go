package wsserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ekhrunov/messenger/server/internal/middleware"
	"github.com/ekhrunov/messenger/server/internal/ws"
	"github.com/gorilla/websocket"
)

type fakeValidator struct {
	users map[string]string
	err   error
}

func (f fakeValidator) Validate(_ context.Context, token string) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if id, ok := f.users[token]; ok {
		return id, nil
	}
	return "", ErrUnauthorized
}

func newTestServer(t *testing.T, ready bool) (*httptest.Server, *ws.Hub) {
	t.Helper()
	return newTestServerWith(t, ready, fakeValidator{users: map[string]string{"good": "u1"}})
}

func newTestServerWith(t *testing.T, ready bool, v TokenValidator) (*httptest.Server, *ws.Hub) {
	t.Helper()
	hub := ws.NewHub()
	srv := httptest.NewServer(New(v, hub, slog.New(slog.NewTextHandler(io.Discard, nil)), func() bool { return ready }, middleware.RateLimitConfig{RequestsPerMinute: 30, Burst: 10}))
	t.Cleanup(srv.Close)
	return srv, hub
}

func status(t *testing.T, rawURL string) int {
	t.Helper()
	resp, err := http.Get(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestHealthAndReady(t *testing.T) {
	notReady, _ := newTestServer(t, false)
	if got := status(t, notReady.URL+"/health"); got != http.StatusOK {
		t.Fatalf("health = %d", got)
	}
	if got := status(t, notReady.URL+"/ready"); got != http.StatusServiceUnavailable {
		t.Fatalf("ready = %d", got)
	}
	ready, _ := newTestServer(t, true)
	if got := status(t, ready.URL+"/ready"); got != http.StatusOK {
		t.Fatalf("ready = %d", got)
	}
}

func TestWSRejectsMissingOrBadToken(t *testing.T) {
	srv, _ := newTestServer(t, true)
	if got := status(t, srv.URL+"/api/v1/ws"); got != http.StatusUnauthorized {
		t.Fatalf("no token = %d", got)
	}
	if got := status(t, srv.URL+"/api/v1/ws?token=bad"); got != http.StatusUnauthorized {
		t.Fatalf("bad token = %d", got)
	}
}

func TestWSAnswers503WhenMainServiceUnavailable(t *testing.T) {
	srv, _ := newTestServerWith(t, true, fakeValidator{err: errors.New("connection refused")})
	if got := status(t, srv.URL+"/api/v1/ws?token=good"); got != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", got)
	}
}

func TestWSRefusesWhenNotReady(t *testing.T) {
	srv, _ := newTestServer(t, false)
	if got := status(t, srv.URL+"/api/v1/ws?token=good"); got != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", got)
	}
}

func TestWSAcceptsBearerHeader(t *testing.T) {
	srv, hub := newTestServer(t, true)
	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, http.Header{"Authorization": []string{"Bearer good"}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for hub.ConnectionCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if hub.ConnectionCount() != 1 {
		t.Fatal("socket was not registered")
	}
}

func TestWSDeliversFramesAndAnswersHeartbeat(t *testing.T) {
	srv, hub := newTestServer(t, true)

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/ws?token=good"
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	deadline := time.Now().Add(2 * time.Second)
	for hub.ConnectionCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if hub.Deliver("u1", []byte(`{"type":"chat.added","chatId":"c1"}`)) != 1 {
		t.Fatal("frame was not delivered to the registered socket")
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, msg, err := conn.ReadMessage()
	if err != nil || string(msg) != `{"type":"chat.added","chatId":"c1"}` {
		t.Fatalf("msg = %s, err = %v", msg, err)
	}

	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"heartbeat"}`)); err != nil {
		t.Fatal(err)
	}
	_, msg, err = conn.ReadMessage()
	if err != nil || string(msg) != `{"type":"heartbeat.ack"}` {
		t.Fatalf("ack = %s, err = %v", msg, err)
	}
}

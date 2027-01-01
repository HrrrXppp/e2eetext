package ws

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// deliverJSON encodes v as a frame and hands it to the hub, the way the
// WebSocket service does with frames from the queue.
func deliverJSON(t *testing.T, hub *Hub, userID string, v any) int {
	t.Helper()
	frame, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("encode frame: %v", err)
	}
	return hub.Deliver(userID, frame)
}

func TestHub_DeliverUnread_NoConnections(t *testing.T) {
	hub := NewHub()
	deliverJSON(t, hub, "missing-user", ChatUnreadEvent{
		Type:  EventTypeChatUnread,
		Chats: []ChatUnreadItem{},
	})
}

func TestHub_DeliverAdded_SendsEvent(t *testing.T) {
	hub := NewHub()
	registered := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Upgrade(w, r, nil, 1024, 1024)
		if err != nil {
			t.Errorf("upgrade websocket: %v", err)
			return
		}

		hub.Register("user-1", conn)
		close(registered)
		<-r.Context().Done()
		hub.Unregister("user-1", conn)
		conn.Close()
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	clientConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer clientConn.Close()

	select {
	case <-registered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for websocket registration")
	}

	deliverJSON(t, hub, "user-1", ChatAddedEvent{
		Type:   EventTypeChatAdded,
		ChatID: "node/chat-1",
	})

	_, payload, err := clientConn.ReadMessage()
	if err != nil {
		t.Fatalf("read websocket message: %v", err)
	}

	var event ChatAddedEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		t.Fatalf("decode websocket payload: %v", err)
	}
	if event.Type != EventTypeChatAdded {
		t.Fatalf("type = %q, want %q", event.Type, EventTypeChatAdded)
	}
	if event.ChatID != "node/chat-1" {
		t.Fatalf("chatId = %q, want node/chat-1", event.ChatID)
	}
}

func TestHub_DeliverRemoved_SendsEvent(t *testing.T) {
	hub := NewHub()
	registered := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Upgrade(w, r, nil, 1024, 1024)
		if err != nil {
			t.Errorf("upgrade websocket: %v", err)
			return
		}

		hub.Register("user-1", conn)
		close(registered)
		<-r.Context().Done()
		hub.Unregister("user-1", conn)
		conn.Close()
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	clientConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer clientConn.Close()

	select {
	case <-registered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for websocket registration")
	}

	deliverJSON(t, hub, "user-1", ChatRemovedEvent{
		Type:   EventTypeChatRemoved,
		ChatID: "node/chat-1",
	})

	_, payload, err := clientConn.ReadMessage()
	if err != nil {
		t.Fatalf("read websocket message: %v", err)
	}

	var event ChatRemovedEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		t.Fatalf("decode websocket payload: %v", err)
	}
	if event.Type != EventTypeChatRemoved {
		t.Fatalf("type = %q, want %q", event.Type, EventTypeChatRemoved)
	}
	if event.ChatID != "node/chat-1" {
		t.Fatalf("chatId = %q, want node/chat-1", event.ChatID)
	}
}

func TestHub_DeliverUnread_SendsEvent(t *testing.T) {
	hub := NewHub()
	registered := make(chan struct{})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Upgrade(w, r, nil, 1024, 1024)
		if err != nil {
			t.Errorf("upgrade websocket: %v", err)
			return
		}

		hub.Register("user-1", conn)
		close(registered)
		<-r.Context().Done()
		hub.Unregister("user-1", conn)
		conn.Close()
	}))
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	clientConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer clientConn.Close()

	select {
	case <-registered:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for websocket registration")
	}

	deliverJSON(t, hub, "user-1", ChatUnreadEvent{
		Type: EventTypeChatUnread,
		Chats: []ChatUnreadItem{
			{ChatID: "node/chat-1", UnreadMessageCount: 2, UpdatedAt: time.Date(2026, 6, 11, 12, 0, 0, 0, time.UTC)},
		},
	})

	_, payload, err := clientConn.ReadMessage()
	if err != nil {
		t.Fatalf("read websocket message: %v", err)
	}

	var event ChatUnreadEvent
	if err := json.Unmarshal(payload, &event); err != nil {
		t.Fatalf("decode websocket payload: %v", err)
	}
	if event.Type != EventTypeChatUnread {
		t.Fatalf("type = %q, want %q", event.Type, EventTypeChatUnread)
	}
	if len(event.Chats) != 1 || event.Chats[0].ChatID != "node/chat-1" {
		t.Fatalf("chats = %+v", event.Chats)
	}
	if event.Chats[0].UnreadMessageCount != 2 {
		t.Fatalf("UnreadMessageCount = %d, want 2", event.Chats[0].UnreadMessageCount)
	}
}

func TestHub_ConnectionCount(t *testing.T) {
	hub := NewHub()
	if got := hub.ConnectionCount(); got != 0 {
		t.Fatalf("empty hub count = %d, want 0", got)
	}

	a, b, c := new(websocket.Conn), new(websocket.Conn), new(websocket.Conn)
	hub.Register("user-1", a)
	hub.Register("user-1", b)
	hub.Register("user-2", c)
	if got := hub.ConnectionCount(); got != 3 {
		t.Fatalf("count = %d, want 3", got)
	}

	hub.Unregister("user-1", a)
	if got := hub.ConnectionCount(); got != 2 {
		t.Fatalf("count after first unregister = %d, want 2", got)
	}

	hub.Unregister("user-2", c)
	hub.Unregister("user-2", c) // idempotent
	if got := hub.ConnectionCount(); got != 1 {
		t.Fatalf("count after unregister = %d, want 1", got)
	}
}

package ws

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/gorilla/websocket"
)

type Hub struct {
	mu    sync.RWMutex
	conns map[string]map[*websocket.Conn]struct{}

	// total mirrors the number of registered connections so ConnectionCount
	// can read it without taking mu.
	total atomic.Int64

	// delivered counts frames written to sockets.
	delivered atomic.Int64
}

func NewHub() *Hub {
	return &Hub{
		conns: make(map[string]map[*websocket.Conn]struct{}),
	}
}

func (h *Hub) Register(userID string, conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.conns[userID] == nil {
		h.conns[userID] = make(map[*websocket.Conn]struct{})
	}
	if _, exists := h.conns[userID][conn]; !exists {
		h.conns[userID][conn] = struct{}{}
		h.total.Add(1)
	}
}

func (h *Hub) Unregister(userID string, conn *websocket.Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()

	userConns, ok := h.conns[userID]
	if !ok {
		return
	}

	if _, exists := userConns[conn]; exists {
		delete(userConns, conn)
		h.total.Add(-1)
	}
	if len(userConns) == 0 {
		delete(h.conns, userID)
	}
}

// ConnectionCount returns the number of WebSocket connections currently
// registered on this node (all users combined).
func (h *Hub) ConnectionCount() int {
	return int(h.total.Load())
}

func (h *Hub) NotifyChatUnread(userID string, event ChatUnreadEvent) {
	h.notify(userID, event)
}

func (h *Hub) NotifyChatAdded(userID string, event ChatAddedEvent) {
	h.notify(userID, event)
}

func (h *Hub) NotifyChatRemoved(userID string, event ChatRemovedEvent) {
	h.notify(userID, event)
}

func (h *Hub) notify(userID string, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}

	h.Deliver(userID, data)
}

// Deliver writes an already-encoded frame to every connection of userID on
// this node. The WebSocket service uses it to forward frames from the queue.
// It reports how many connections were written to.
func (h *Hub) Deliver(userID string, frame []byte) int {
	h.mu.RLock()
	defer h.mu.RUnlock()

	delivered := 0
	for conn := range h.conns[userID] {
		if err := conn.WriteMessage(websocket.TextMessage, frame); err == nil {
			delivered++
		}
	}
	h.delivered.Add(int64(delivered))
	return delivered
}

// FramesDelivered returns the total number of frames written to sockets since
// the process started.
func (h *Hub) FramesDelivered() int64 {
	return h.delivered.Load()
}

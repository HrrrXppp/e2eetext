package ws

import (
	"log/slog"
	"time"

	"github.com/gorilla/websocket"
)

// Serve registers conn for userID on hub, answers heartbeats, and blocks until
// the connection ends. A positive maxLifetime closes the socket after that
// long with a going-away code so the client reconnects and its token is checked again.
func Serve(conn *websocket.Conn, hub *Hub, userID string, logger *slog.Logger, maxLifetime time.Duration) {
	defer conn.Close()

	hub.Register(userID, conn)
	defer hub.Unregister(userID, conn)

	if maxLifetime > 0 {
		timer := time.AfterFunc(maxLifetime, func() {
			deadline := time.Now().Add(time.Second)
			_ = conn.WriteControl(websocket.CloseMessage,
				websocket.FormatCloseMessage(websocket.CloseGoingAway, "session expired"), deadline)
			_ = conn.Close()
		})
		defer timer.Stop()
	}

	logger.Info("websocket connected", "user_id", userID)

	for {
		_, payload, err := conn.ReadMessage()
		if err != nil {
			break
		}

		if !IsHeartbeat(payload) {
			continue
		}

		ack, err := HeartbeatAckPayload()
		if err != nil {
			logger.Warn("encode heartbeat ack failed", "err", err)
			continue
		}

		if err := conn.WriteMessage(websocket.TextMessage, ack); err != nil {
			break
		}
	}

	logger.Info("websocket disconnected", "user_id", userID)
}

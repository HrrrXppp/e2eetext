package ws

// EventPublisher delivers realtime events to a user's WebSocket clients.
// The in-process Hub implements it today; later steps add a publisher that
// fans events out through SNS to a separate WebSocket service.
type EventPublisher interface {
	NotifyChatUnread(userID string, event ChatUnreadEvent)
	NotifyChatAdded(userID string, event ChatAddedEvent)
	NotifyChatRemoved(userID string, event ChatRemovedEvent)
}

var _ EventPublisher = (*Hub)(nil)

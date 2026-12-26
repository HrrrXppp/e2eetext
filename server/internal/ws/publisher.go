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

// MultiPublisher hands every event to each of its publishers, in order. The
// API uses it to feed the in-process hub and the SNS publisher at once while
// the WebSocket service is verified (#178, step 3).
type MultiPublisher []EventPublisher

func (m MultiPublisher) NotifyChatUnread(userID string, event ChatUnreadEvent) {
	for _, p := range m {
		p.NotifyChatUnread(userID, event)
	}
}

func (m MultiPublisher) NotifyChatAdded(userID string, event ChatAddedEvent) {
	for _, p := range m {
		p.NotifyChatAdded(userID, event)
	}
}

func (m MultiPublisher) NotifyChatRemoved(userID string, event ChatRemovedEvent) {
	for _, p := range m {
		p.NotifyChatRemoved(userID, event)
	}
}

var _ EventPublisher = MultiPublisher(nil)

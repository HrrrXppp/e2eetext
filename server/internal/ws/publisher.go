package ws

// EventPublisher sends realtime events for a user's WebSocket clients. The API
// publishes through SNS (SNSPublisher); the separate WebSocket service, which
// subscribes to the topic, delivers them to sockets.
type EventPublisher interface {
	NotifyChatUnread(userID string, event ChatUnreadEvent)
	NotifyChatAdded(userID string, event ChatAddedEvent)
	NotifyChatRemoved(userID string, event ChatRemovedEvent)
}

// NopPublisher drops every event. The API uses it when EVENTS_TOPIC_ARN is not
// set (local development): clients then see new chats and messages only when
// they refetch over REST.
type NopPublisher struct{}

func (NopPublisher) NotifyChatUnread(string, ChatUnreadEvent)   {}
func (NopPublisher) NotifyChatAdded(string, ChatAddedEvent)     {}
func (NopPublisher) NotifyChatRemoved(string, ChatRemovedEvent) {}

var _ EventPublisher = NopPublisher{}

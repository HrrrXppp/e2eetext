package ws

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/sns"

	"github.com/ekhrunov/messenger/server/internal/config"
)

type fakeSNS struct {
	mu       sync.Mutex
	messages []string
	attrs    []map[string]string
}

func (f *fakeSNS) Publish(_ context.Context, in *sns.PublishInput, _ ...func(*sns.Options)) (*sns.PublishOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messages = append(f.messages, *in.Message)
	attrs := map[string]string{"topic": *in.TopicArn}
	for k, v := range in.MessageAttributes {
		attrs[k] = *v.StringValue
	}
	f.attrs = append(f.attrs, attrs)
	return &sns.PublishOutput{}, nil
}

func discardLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func TestSNSPublisherPublishesEnvelope(t *testing.T) {
	client := &fakeSNS{}
	p := NewSNSPublisher(client, "arn:topic", "node-1", config.DefaultEventPublisher(), discardLogger())

	p.NotifyChatAdded("user-1", ChatAddedEvent{Type: EventTypeChatAdded, ChatID: "c1"})
	p.NotifyChatRemoved("user-2", ChatRemovedEvent{Type: EventTypeChatRemoved, ChatID: "c2"})
	p.Close()
	p.NotifyChatAdded("user-3", ChatAddedEvent{Type: EventTypeChatAdded, ChatID: "c3"}) // after Close: ignored

	if len(client.messages) != 2 {
		t.Fatalf("published %d messages, want 2", len(client.messages))
	}
	byUser := map[string]Envelope{}
	for _, m := range client.messages {
		var e Envelope
		if err := json.Unmarshal([]byte(m), &e); err != nil {
			t.Fatal(err)
		}
		if e.V != EnvelopeVersion || e.EventID == "" || e.TS.IsZero() {
			t.Fatalf("bad envelope %+v", e)
		}
		byUser[e.UserID] = e
	}
	if string(byUser["user-1"].Data) != `{"type":"chat.added","chatId":"c1"}` || byUser["user-1"].Type != EventTypeChatAdded {
		t.Fatalf("user-1 envelope %+v", byUser["user-1"])
	}
	if byUser["user-2"].Type != EventTypeChatRemoved {
		t.Fatalf("user-2 envelope %+v", byUser["user-2"])
	}
	if len(client.attrs) == 0 {
		t.Fatal("no message attributes were captured")
	}
	for _, a := range client.attrs {
		if a["topic"] != "arn:topic" || a["nodeId"] != "node-1" || a["schemaVersion"] != "1" || a["eventType"] == "" || a["userId"] == "" {
			t.Fatalf("attrs %v", a)
		}
	}
}

func TestTruncateUnreadKeepsNewestChats(t *testing.T) {
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	event := ChatUnreadEvent{Type: EventTypeChatUnread}
	for i := 0; i < 100; i++ {
		event.Chats = append(event.Chats, ChatUnreadItem{ChatID: "chat-" + time.Duration(i).String(), UnreadMessageCount: i, UpdatedAt: base.Add(time.Duration(i) * time.Minute)})
	}

	if got := truncateUnread(event, 1<<20); len(got) != 100 {
		t.Fatalf("under the limit must not truncate, got %d", len(got))
	}

	limit := 2000
	got := truncateUnread(event, limit)
	if len(got) == 0 || len(got) >= 100 {
		t.Fatalf("len = %d", len(got))
	}
	data, _ := json.Marshal(ChatUnreadEvent{Type: event.Type, Chats: got})
	if len(data) > limit {
		t.Fatalf("frame %d bytes exceeds %d", len(data), limit)
	}
	if got[0].UnreadMessageCount != 99 {
		t.Fatalf("newest chat must be kept first, got %+v", got[0])
	}
}

type recordingPublisher struct{ calls []string }

func (r *recordingPublisher) NotifyChatUnread(string, ChatUnreadEvent) {
	r.calls = append(r.calls, "unread")
}
func (r *recordingPublisher) NotifyChatAdded(string, ChatAddedEvent) {
	r.calls = append(r.calls, "added")
}
func (r *recordingPublisher) NotifyChatRemoved(string, ChatRemovedEvent) {
	r.calls = append(r.calls, "removed")
}

func TestMultiPublisherFansOutToEveryPublisher(t *testing.T) {
	a, b := &recordingPublisher{}, &recordingPublisher{}
	m := MultiPublisher{a, b}

	m.NotifyChatUnread("u", ChatUnreadEvent{})
	m.NotifyChatAdded("u", ChatAddedEvent{})
	m.NotifyChatRemoved("u", ChatRemovedEvent{})

	want := []string{"unread", "added", "removed"}
	for _, r := range []*recordingPublisher{a, b} {
		if len(r.calls) != 3 || r.calls[0] != want[0] || r.calls[1] != want[1] || r.calls[2] != want[2] {
			t.Fatalf("calls = %v, want %v", r.calls, want)
		}
	}
}

func TestSNSPublisherCountsPublishedAndFailed(t *testing.T) {
	p := NewSNSPublisher(&fakeSNS{}, "arn:topic", "node-1", config.DefaultEventPublisher(), discardLogger())
	p.NotifyChatAdded("u", ChatAddedEvent{Type: EventTypeChatAdded, ChatID: "c1"})
	p.Close()
	p.NotifyChatAdded("u", ChatAddedEvent{Type: EventTypeChatAdded, ChatID: "c2"}) // dropped: closed

	if p.Published() != 1 || p.Failed() != 1 {
		t.Fatalf("published=%d failed=%d, want 1 and 1", p.Published(), p.Failed())
	}
}

//go:build integration

package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ekhrunov/messenger/server/internal/ws"
)

// fakeSNS is a minimal SNS Publish endpoint. The API is pointed at it through
// AWS_ENDPOINT_URL and records every envelope it publishes, so tests can check
// the events that would reach a user's sockets via the WebSocket service.
type fakeSNS struct {
	server *httptest.Server
	mu     sync.Mutex
	events []ws.Envelope
}

func newFakeSNS(t *testing.T) *fakeSNS {
	t.Helper()
	f := &fakeSNS{}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)

	t.Setenv("AWS_ENDPOINT_URL", f.server.URL)
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	// Keep the SDK from reading the developer's own AWS files or IMDS.
	t.Setenv("AWS_CONFIG_FILE", os.DevNull)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", os.DevNull)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	return f
}

func (f *fakeSNS) handle(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	form, err := url.ParseQuery(string(raw))
	if err != nil || form.Get("Action") != "Publish" {
		http.Error(w, "unsupported", http.StatusBadRequest)
		return
	}
	var envelope ws.Envelope
	if err := json.Unmarshal([]byte(form.Get("Message")), &envelope); err != nil {
		http.Error(w, "bad message", http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.events = append(f.events, envelope)
	f.mu.Unlock()

	w.Header().Set("Content-Type", "text/xml")
	_, _ = io.WriteString(w, `<PublishResponse xmlns="http://sns.amazonaws.com/doc/2010-03-31/"><PublishResult><MessageId>fake</MessageId></PublishResult><ResponseMetadata><RequestId>fake</RequestId></ResponseMetadata></PublishResponse>`)
}

// eventStream reads the events published for one user after it was opened,
// like a socket connected at that moment.
type eventStream struct {
	f      *fakeSNS
	userID string
	next   int
}

// watchEvents starts watching events for actor; earlier events are ignored.
func watchEvents(h *harness, actor *user) *eventStream {
	h.events.mu.Lock()
	defer h.events.mu.Unlock()
	// Events carry the local user id; actor.ID is "<nodeId>/<localId>".
	_, localID, _ := strings.Cut(actor.ID, "/")
	return &eventStream{f: h.events, userID: localID, next: len(h.events.events)}
}

// readEvent decodes the frame of the next event of wantType published for the
// user. Events are published asynchronously, so one caused by earlier setup
// steps can arrive after the stream was opened; other types are skipped.
func readEvent(t *testing.T, s *eventStream, wantType string, into any) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.f.mu.Lock()
		for s.next < len(s.f.events) {
			envelope := s.f.events[s.next]
			s.next++
			var head struct {
				Type string `json:"type"`
			}
			_ = json.Unmarshal(envelope.Data, &head)
			if envelope.UserID == s.userID && head.Type == wantType {
				s.f.mu.Unlock()
				if err := json.Unmarshal(envelope.Data, into); err != nil {
					t.Fatalf("decode event %q: %v", envelope.Data, err)
				}
				return
			}
		}
		s.f.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("no %s event published for user %s within 5s", wantType, s.userID)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEvents_ChatAddedEvent(t *testing.T) {
	h := newHarness(t)

	alice := registerUser(t, h, "alice")
	bob := registerUser(t, h, "bob")

	bobConn := watchEvents(h, bob)

	chat, err := createChat(h, alice, "Alice & Bob", []*user{alice, bob}, randomUUID(t))
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}

	var event struct {
		Type   string `json:"type"`
		ChatID string `json:"chatId"`
	}
	readEvent(t, bobConn, "chat.added", &event)

	if event.Type != "chat.added" {
		t.Fatalf("event type = %q, want chat.added", event.Type)
	}
	if event.ChatID != chat.ID {
		t.Fatalf("event chatId = %q, want %q", event.ChatID, chat.ID)
	}
}

func TestEvents_ChatUnreadEvent(t *testing.T) {
	h := newHarness(t)

	alice := registerUser(t, h, "alice")
	bob := registerUser(t, h, "bob")

	chat, err := createChat(h, alice, "Alice & Bob", []*user{alice, bob}, randomUUID(t))
	if err != nil {
		t.Fatalf("create chat: %v", err)
	}

	bobConn := watchEvents(h, bob)

	var sent apiMessage
	resp := h.do("POST", "/api/v1/message", map[string]any{
		"chat_id": chat.ID,
		"user_id": alice.ID,
		"data":    "hello from alice",
	}, alice, &sent)
	if resp.StatusCode != 201 {
		t.Fatalf("POST /api/v1/message: status %d", resp.StatusCode)
	}

	var event struct {
		Type  string `json:"type"`
		Chats []struct {
			ChatID             string `json:"chatId"`
			UnreadMessageCount int    `json:"unreadMessageCount"`
		} `json:"chats"`
	}
	readEvent(t, bobConn, "chat.unread", &event)

	if event.Type != "chat.unread" {
		t.Fatalf("event type = %q, want chat.unread", event.Type)
	}

	found := false
	for _, item := range event.Chats {
		if item.ChatID == chat.ID {
			found = true
			if item.UnreadMessageCount < 1 {
				t.Fatalf("chat %q unreadMessageCount = %d, want >= 1", item.ChatID, item.UnreadMessageCount)
			}
		}
	}
	if !found {
		t.Fatalf("chat.unread event %+v did not include chat %q", event.Chats, chat.ID)
	}
}

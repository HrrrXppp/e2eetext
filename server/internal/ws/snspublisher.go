package ws

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"
)

const (
	// maxFrameBytes caps one chat.unread frame. SNS and SQS allow 256 KiB per
	// message, and the envelope adds a little on top.
	maxFrameBytes = 200 * 1024

	publishQueueSize = 1024
	publishWorkers   = 4
	publishTimeout   = 10 * time.Second
)

// SNSAPI is the subset of the SNS client the publisher uses.
type SNSAPI interface {
	Publish(ctx context.Context, params *sns.PublishInput, optFns ...func(*sns.Options)) (*sns.PublishOutput, error)
}

type publishJob struct {
	envelope Envelope
}

// SNSPublisher publishes realtime events to an SNS topic for the WebSocket
// service. Calls only enqueue: a bounded buffer and a few workers do the SNS
// call, so a slow SNS never blocks an HTTP response. A full buffer drops the
// event (clients resync through REST) and logs it.
type SNSPublisher struct {
	client   SNSAPI
	topicARN string
	nodeID   string
	logger   *slog.Logger

	mu     sync.RWMutex // guards closed and sends on jobs
	closed bool
	jobs   chan publishJob
	wg     sync.WaitGroup
}

// NewSNSPublisher starts the workers. Call Close on shutdown to drain.
func NewSNSPublisher(client SNSAPI, topicARN, nodeID string, logger *slog.Logger) *SNSPublisher {
	p := &SNSPublisher{
		client:   client,
		topicARN: topicARN,
		nodeID:   nodeID,
		logger:   logger,
		jobs:     make(chan publishJob, publishQueueSize),
	}
	for i := 0; i < publishWorkers; i++ {
		p.wg.Add(1)
		go p.work()
	}
	return p
}

// Close stops accepting events and waits for queued ones to be sent.
func (p *SNSPublisher) Close() {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		close(p.jobs)
	}
	p.mu.Unlock()
	p.wg.Wait()
}

func (p *SNSPublisher) NotifyChatUnread(userID string, event ChatUnreadEvent) {
	event.Chats = truncateUnread(event, maxFrameBytes)
	p.enqueue(userID, EventTypeChatUnread, event)
}

func (p *SNSPublisher) NotifyChatAdded(userID string, event ChatAddedEvent) {
	p.enqueue(userID, EventTypeChatAdded, event)
}

func (p *SNSPublisher) NotifyChatRemoved(userID string, event ChatRemovedEvent) {
	p.enqueue(userID, EventTypeChatRemoved, event)
}

func (p *SNSPublisher) enqueue(userID, eventType string, frame any) {
	data, err := json.Marshal(frame)
	if err != nil {
		p.logger.Warn("encode realtime event failed", "type", eventType, "err", err)
		return
	}
	eventID, err := newEventID()
	if err != nil {
		p.logger.Warn("generate realtime event id failed", "type", eventType, "err", err)
		return
	}
	job := publishJob{envelope: Envelope{
		V:       EnvelopeVersion,
		Type:    eventType,
		UserID:  userID,
		EventID: eventID,
		TS:      time.Now().UTC(),
		Data:    data,
	}}

	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return
	}
	select {
	case p.jobs <- job:
	default:
		p.logger.Warn("realtime publish buffer full, event dropped", "type", eventType, "event_id", eventID)
	}
}

func (p *SNSPublisher) work() {
	defer p.wg.Done()
	for job := range p.jobs {
		p.publish(job.envelope)
	}
}

func (p *SNSPublisher) publish(envelope Envelope) {
	body, err := json.Marshal(envelope)
	if err != nil {
		p.logger.Warn("encode realtime envelope failed", "event_id", envelope.EventID, "err", err)
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), publishTimeout)
	defer cancel()

	_, err = p.client.Publish(ctx, &sns.PublishInput{
		TopicArn: aws.String(p.topicARN),
		Message:  aws.String(string(body)),
		MessageAttributes: map[string]snstypes.MessageAttributeValue{
			"eventType":     {DataType: aws.String("String"), StringValue: aws.String(envelope.Type)},
			"userId":        {DataType: aws.String("String"), StringValue: aws.String(envelope.UserID)},
			"nodeId":        {DataType: aws.String("String"), StringValue: aws.String(p.nodeID)},
			"schemaVersion": {DataType: aws.String("Number"), StringValue: aws.String(strconv.Itoa(EnvelopeVersion))},
		},
	})
	if err != nil {
		p.logger.Error("publish realtime event failed", "type", envelope.Type, "event_id", envelope.EventID, "err", err)
	}
}

// truncateUnread keeps the most recently updated chats whose frame fits in
// limit bytes. Clients resync the full list through REST on reconnect.
func truncateUnread(event ChatUnreadEvent, limit int) []ChatUnreadItem {
	data, err := json.Marshal(event)
	if err != nil || len(data) <= limit {
		return event.Chats
	}
	chats := append([]ChatUnreadItem(nil), event.Chats...)
	sort.SliceStable(chats, func(i, j int) bool { return chats[i].UpdatedAt.After(chats[j].UpdatedAt) })

	// Binary search the largest prefix that fits.
	lo, hi := 0, len(chats)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		candidate, err := json.Marshal(ChatUnreadEvent{Type: event.Type, Chats: chats[:mid]})
		if err == nil && len(candidate) <= limit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return chats[:lo]
}

func newEventID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

var _ EventPublisher = (*SNSPublisher)(nil)

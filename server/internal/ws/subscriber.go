package ws

import (
	"container/list"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

const (
	queueRetentionSeconds = "300"
	queueWaitSeconds      = 20
	queueVisibilitySecond = "30"

	pollersPerInstance = 3
	dedupeCapacity     = 10000
	dedupeTTL          = 5 * time.Minute
	cleanupTimeout     = 10 * time.Second
)

// SQSAPI is the subset of the SQS client the subscriber uses.
type SQSAPI interface {
	CreateQueue(ctx context.Context, params *sqs.CreateQueueInput, optFns ...func(*sqs.Options)) (*sqs.CreateQueueOutput, error)
	GetQueueAttributes(ctx context.Context, params *sqs.GetQueueAttributesInput, optFns ...func(*sqs.Options)) (*sqs.GetQueueAttributesOutput, error)
	SetQueueAttributes(ctx context.Context, params *sqs.SetQueueAttributesInput, optFns ...func(*sqs.Options)) (*sqs.SetQueueAttributesOutput, error)
	ReceiveMessage(ctx context.Context, params *sqs.ReceiveMessageInput, optFns ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error)
	DeleteMessageBatch(ctx context.Context, params *sqs.DeleteMessageBatchInput, optFns ...func(*sqs.Options)) (*sqs.DeleteMessageBatchOutput, error)
	DeleteQueue(ctx context.Context, params *sqs.DeleteQueueInput, optFns ...func(*sqs.Options)) (*sqs.DeleteQueueOutput, error)
}

// SNSSubscribeAPI is the subset of the SNS client the subscriber uses.
type SNSSubscribeAPI interface {
	Subscribe(ctx context.Context, params *sns.SubscribeInput, optFns ...func(*sns.Options)) (*sns.SubscribeOutput, error)
	Unsubscribe(ctx context.Context, params *sns.UnsubscribeInput, optFns ...func(*sns.Options)) (*sns.UnsubscribeOutput, error)
}

// Subscriber owns one SQS queue for this WebSocket instance, subscribes it to
// the events topic, and hands every received frame to deliver. Delivery is
// at-least-once and unordered; repeated event ids are dropped.
type Subscriber struct {
	sqs        SQSAPI
	sns        SNSSubscribeAPI
	topicARN   string
	queueName  string
	instanceID string
	logger     *slog.Logger
	deliver    func(userID string, frame []byte)

	queueURL        string
	subscriptionARN string
	ready           atomic.Bool
	dedupe          *dedupe
}

// NewSubscriber builds a Subscriber for queue queuePrefix+instanceID.
func NewSubscriber(sqsClient SQSAPI, snsClient SNSSubscribeAPI, topicARN, queuePrefix, instanceID string, logger *slog.Logger, deliver func(userID string, frame []byte)) *Subscriber {
	return &Subscriber{
		sqs:        sqsClient,
		sns:        snsClient,
		topicARN:   topicARN,
		queueName:  queuePrefix + instanceID,
		instanceID: instanceID,
		logger:     logger,
		deliver:    deliver,
		dedupe:     newDedupe(dedupeCapacity, dedupeTTL, time.Now),
	}
}

// Ready reports whether the queue exists and is subscribed to the topic.
func (s *Subscriber) Ready() bool { return s.ready.Load() }

// Start creates the queue, lets the topic send to it and subscribes it. It
// marks the subscriber ready only when everything succeeded.
func (s *Subscriber) Start(ctx context.Context) error {
	created, err := s.sqs.CreateQueue(ctx, &sqs.CreateQueueInput{
		QueueName: aws.String(s.queueName),
		Attributes: map[string]string{
			string(sqstypes.QueueAttributeNameMessageRetentionPeriod):        queueRetentionSeconds,
			string(sqstypes.QueueAttributeNameReceiveMessageWaitTimeSeconds): fmt.Sprint(queueWaitSeconds),
			string(sqstypes.QueueAttributeNameVisibilityTimeout):             queueVisibilitySecond,
		},
		Tags: map[string]string{
			"instanceId": s.instanceID,
			"createdAt":  time.Now().UTC().Format(time.RFC3339),
		},
	})
	if err != nil {
		return fmt.Errorf("create queue %s: %w", s.queueName, err)
	}
	s.queueURL = aws.ToString(created.QueueUrl)

	attrs, err := s.sqs.GetQueueAttributes(ctx, &sqs.GetQueueAttributesInput{
		QueueUrl:       aws.String(s.queueURL),
		AttributeNames: []sqstypes.QueueAttributeName{sqstypes.QueueAttributeNameQueueArn},
	})
	if err != nil {
		return fmt.Errorf("get queue arn: %w", err)
	}
	queueARN := attrs.Attributes[string(sqstypes.QueueAttributeNameQueueArn)]
	if queueARN == "" {
		return errors.New("queue arn is empty")
	}

	policy, err := json.Marshal(map[string]any{
		"Version": "2012-10-17",
		"Statement": []map[string]any{{
			"Effect":    "Allow",
			"Principal": map[string]string{"Service": "sns.amazonaws.com"},
			"Action":    "sqs:SendMessage",
			"Resource":  queueARN,
			"Condition": map[string]any{"ArnEquals": map[string]string{"aws:SourceArn": s.topicARN}},
		}},
	})
	if err != nil {
		return err
	}
	if _, err := s.sqs.SetQueueAttributes(ctx, &sqs.SetQueueAttributesInput{
		QueueUrl:   aws.String(s.queueURL),
		Attributes: map[string]string{string(sqstypes.QueueAttributeNamePolicy): string(policy)},
	}); err != nil {
		return fmt.Errorf("set queue policy: %w", err)
	}

	sub, err := s.sns.Subscribe(ctx, &sns.SubscribeInput{
		TopicArn:              aws.String(s.topicARN),
		Protocol:              aws.String("sqs"),
		Endpoint:              aws.String(queueARN),
		ReturnSubscriptionArn: true,
		Attributes:            map[string]string{"RawMessageDelivery": "true"},
	})
	if err != nil {
		return fmt.Errorf("subscribe queue to topic: %w", err)
	}
	s.subscriptionARN = aws.ToString(sub.SubscriptionArn)

	s.ready.Store(true)
	s.logger.Info("ws queue subscribed", "queue", s.queueName)
	return nil
}

// Run polls until ctx is cancelled.
func (s *Subscriber) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for i := 0; i < pollersPerInstance; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.poll(ctx)
		}()
	}
	wg.Wait()
}

// Close marks the subscriber not ready, unsubscribes and deletes the queue.
func (s *Subscriber) Close() {
	s.ready.Store(false)
	if s.queueURL == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanupTimeout)
	defer cancel()

	if s.subscriptionARN != "" {
		if _, err := s.sns.Unsubscribe(ctx, &sns.UnsubscribeInput{SubscriptionArn: aws.String(s.subscriptionARN)}); err != nil {
			s.logger.Warn("unsubscribe ws queue failed", "queue", s.queueName, "err", err)
		}
	}
	if _, err := s.sqs.DeleteQueue(ctx, &sqs.DeleteQueueInput{QueueUrl: aws.String(s.queueURL)}); err != nil {
		s.logger.Warn("delete ws queue failed", "queue", s.queueName, "err", err)
	}
}

func (s *Subscriber) poll(ctx context.Context) {
	for ctx.Err() == nil {
		out, err := s.sqs.ReceiveMessage(ctx, &sqs.ReceiveMessageInput{
			QueueUrl:            aws.String(s.queueURL),
			MaxNumberOfMessages: 10,
			WaitTimeSeconds:     queueWaitSeconds,
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			s.logger.Warn("receive ws events failed", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
			continue
		}
		if len(out.Messages) == 0 {
			continue
		}

		entries := make([]sqstypes.DeleteMessageBatchRequestEntry, 0, len(out.Messages))
		for i, msg := range out.Messages {
			s.handle(aws.ToString(msg.Body))
			// Deleted once handed to the hub, not once the socket write
			// succeeded; unparsable messages are deleted too.
			entries = append(entries, sqstypes.DeleteMessageBatchRequestEntry{
				Id:            aws.String(fmt.Sprint(i)),
				ReceiptHandle: msg.ReceiptHandle,
			})
		}
		if _, err := s.sqs.DeleteMessageBatch(ctx, &sqs.DeleteMessageBatchInput{
			QueueUrl: aws.String(s.queueURL),
			Entries:  entries,
		}); err != nil && ctx.Err() == nil {
			s.logger.Warn("delete ws events failed", "err", err)
		}
	}
}

func (s *Subscriber) handle(body string) {
	var envelope Envelope
	if err := json.Unmarshal([]byte(body), &envelope); err != nil || envelope.UserID == "" || len(envelope.Data) == 0 {
		s.logger.Warn("drop unparsable ws event", "err", err)
		return
	}
	if envelope.EventID != "" && !s.dedupe.firstSeen(envelope.EventID) {
		return
	}
	s.deliver(envelope.UserID, envelope.Data)
}

// dedupe remembers recent event ids, bounded by count and age.
type dedupe struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	now      func() time.Time
	order    *list.List
	seen     map[string]*list.Element
}

type dedupeEntry struct {
	id   string
	seen time.Time
}

func newDedupe(capacity int, ttl time.Duration, now func() time.Time) *dedupe {
	return &dedupe{capacity: capacity, ttl: ttl, now: now, order: list.New(), seen: make(map[string]*list.Element)}
}

// firstSeen reports whether id has not been seen within the TTL, and records it.
func (d *dedupe) firstSeen(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()

	now := d.now()
	for front := d.order.Front(); front != nil; front = d.order.Front() {
		entry := front.Value.(dedupeEntry)
		if now.Sub(entry.seen) < d.ttl && d.order.Len() < d.capacity {
			break
		}
		d.order.Remove(front)
		delete(d.seen, entry.id)
	}
	if _, ok := d.seen[id]; ok {
		return false
	}
	d.seen[id] = d.order.PushBack(dedupeEntry{id: id, seen: now})
	return true
}

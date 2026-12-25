package ws

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	sqstypes "github.com/aws/aws-sdk-go-v2/service/sqs/types"
)

type fakeSQS struct {
	mu      sync.Mutex
	created string
	policy  string
	deleted bool
	pending []sqstypes.Message
}

func (f *fakeSQS) CreateQueue(_ context.Context, in *sqs.CreateQueueInput, _ ...func(*sqs.Options)) (*sqs.CreateQueueOutput, error) {
	f.created = *in.QueueName
	url := "http://sqs/" + *in.QueueName
	return &sqs.CreateQueueOutput{QueueUrl: &url}, nil
}

func (f *fakeSQS) GetQueueAttributes(context.Context, *sqs.GetQueueAttributesInput, ...func(*sqs.Options)) (*sqs.GetQueueAttributesOutput, error) {
	return &sqs.GetQueueAttributesOutput{Attributes: map[string]string{"QueueArn": "arn:queue"}}, nil
}

func (f *fakeSQS) SetQueueAttributes(_ context.Context, in *sqs.SetQueueAttributesInput, _ ...func(*sqs.Options)) (*sqs.SetQueueAttributesOutput, error) {
	f.policy = in.Attributes["Policy"]
	return &sqs.SetQueueAttributesOutput{}, nil
}

func (f *fakeSQS) ReceiveMessage(ctx context.Context, _ *sqs.ReceiveMessageInput, _ ...func(*sqs.Options)) (*sqs.ReceiveMessageOutput, error) {
	f.mu.Lock()
	msgs := f.pending
	f.pending = nil
	f.mu.Unlock()
	if len(msgs) == 0 {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return &sqs.ReceiveMessageOutput{Messages: msgs}, nil
}

func (f *fakeSQS) DeleteMessageBatch(context.Context, *sqs.DeleteMessageBatchInput, ...func(*sqs.Options)) (*sqs.DeleteMessageBatchOutput, error) {
	return &sqs.DeleteMessageBatchOutput{}, nil
}

func (f *fakeSQS) DeleteQueue(context.Context, *sqs.DeleteQueueInput, ...func(*sqs.Options)) (*sqs.DeleteQueueOutput, error) {
	f.deleted = true
	return &sqs.DeleteQueueOutput{}, nil
}

type fakeSubscribeSNS struct {
	endpoint     string
	raw          string
	unsubscribed bool
}

func (f *fakeSubscribeSNS) Subscribe(_ context.Context, in *sns.SubscribeInput, _ ...func(*sns.Options)) (*sns.SubscribeOutput, error) {
	f.endpoint = *in.Endpoint
	f.raw = in.Attributes["RawMessageDelivery"]
	arn := "arn:sub"
	return &sns.SubscribeOutput{SubscriptionArn: &arn}, nil
}

func (f *fakeSubscribeSNS) Unsubscribe(context.Context, *sns.UnsubscribeInput, ...func(*sns.Options)) (*sns.UnsubscribeOutput, error) {
	f.unsubscribed = true
	return &sns.UnsubscribeOutput{}, nil
}

func envelopeBody(t *testing.T, userID, eventID, data string) *string {
	t.Helper()
	b, err := json.Marshal(Envelope{V: 1, Type: EventTypeChatAdded, UserID: userID, EventID: eventID, TS: time.Now(), Data: json.RawMessage(data)})
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	return &s
}

func TestSubscriberLifecycleAndDelivery(t *testing.T) {
	queue := &fakeSQS{}
	topic := &fakeSubscribeSNS{}

	type frame struct{ user, data string }
	got := make(chan frame, 10)
	sub := NewSubscriber(queue, topic, "arn:topic", "e2eetext-dev-ws-", "i1", discardLogger(), func(userID string, f []byte) {
		got <- frame{userID, string(f)}
	})

	if sub.Ready() {
		t.Fatal("must not be ready before Start")
	}
	if err := sub.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !sub.Ready() || queue.created != "e2eetext-dev-ws-i1" {
		t.Fatalf("ready=%v queue=%q", sub.Ready(), queue.created)
	}
	if topic.endpoint != "arn:queue" || topic.raw != "true" {
		t.Fatalf("subscribe endpoint=%q raw=%q", topic.endpoint, topic.raw)
	}
	if !strings.Contains(queue.policy, "arn:topic") || !strings.Contains(queue.policy, "sqs:SendMessage") {
		t.Fatalf("policy %s", queue.policy)
	}

	garbage := "not json"
	queue.pending = []sqstypes.Message{
		{Body: envelopeBody(t, "u1", "e1", `{"type":"chat.added","chatId":"c1"}`)},
		{Body: envelopeBody(t, "u1", "e1", `{"type":"chat.added","chatId":"c1"}`)}, // duplicate
		{Body: &garbage},
		{Body: envelopeBody(t, "u2", "e2", `{"type":"chat.added","chatId":"c2"}`)},
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { sub.Run(ctx); close(done) }()

	first, second := <-got, <-got
	if first != (frame{"u1", `{"type":"chat.added","chatId":"c1"}`}) || second.user != "u2" {
		t.Fatalf("frames %v %v", first, second)
	}
	select {
	case extra := <-got:
		t.Fatalf("unexpected frame %v", extra)
	case <-time.After(50 * time.Millisecond):
	}

	cancel()
	<-done
	sub.Close()
	if sub.Ready() || !topic.unsubscribed || !queue.deleted {
		t.Fatalf("ready=%v unsubscribed=%v deleted=%v", sub.Ready(), topic.unsubscribed, queue.deleted)
	}
}

func TestDedupeExpiresAndBounds(t *testing.T) {
	now := time.Unix(0, 0)
	d := newDedupe(2, time.Minute, func() time.Time { return now })

	if !d.firstSeen("a") || d.firstSeen("a") {
		t.Fatal("a: first yes, repeat no")
	}
	now = now.Add(2 * time.Minute)
	if !d.firstSeen("a") {
		t.Fatal("a must be new again after the TTL")
	}
	d.firstSeen("b")
	d.firstSeen("c") // evicts a: capacity 2
	if !d.firstSeen("a") {
		t.Fatal("a must have been evicted by capacity")
	}
}

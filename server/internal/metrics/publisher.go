// Package metrics publishes this node's realtime metrics (WebSocket connection
// count, event counters) to CloudWatch. Dataset-wide counts (messages, chats, users) are published by
// the scheduled Lambda in lambdas/metrics, not by the server.
package metrics

import (
	"context"
	"log/slog"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
)

const (
	// MetricWebSocketConnections is the CloudWatch metric name; the cluster
	// total is SUM across the NodeId dimension.
	MetricWebSocketConnections = "WebSocketConnections"

	// Realtime event counters (per interval, per node). The API reports the
	// first two and the WebSocket service reports FramesDelivered.
	MetricEventsPublished = "RealtimeEventsPublished"
	MetricEventsFailed    = "RealtimeEventsFailed"
	MetricFramesDelivered = "RealtimeFramesDelivered"

	// DefaultInterval is the publish resolution (1 minute).
	DefaultInterval = time.Minute

	publishTimeout = 10 * time.Second
)

// PutMetricDataAPI is the subset of the CloudWatch client the publisher uses.
type PutMetricDataAPI interface {
	PutMetricData(ctx context.Context, params *cloudwatch.PutMetricDataInput, optFns ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricDataOutput, error)
}

// Publisher periodically publishes the node's WebSocket connection count.
type Publisher struct {
	client      PutMetricDataAPI
	namespace   string
	environment string
	nodeID      string
	count       func() int
	interval    time.Duration
	logger      *slog.Logger
	counters    []*counter
}

// counter is a monotonically increasing total published as its increase per
// interval.
type counter struct {
	name  string
	total func() int64
	last  int64
}

// AddCounter publishes the increase of total since the previous publish under
// name. Call it before Run.
func (p *Publisher) AddCounter(name string, total func() int64) {
	p.counters = append(p.counters, &counter{name: name, total: total, last: total()})
}

// NewPublisher builds a Publisher. count returns the current number of
// WebSocket connections on this node; nil omits that metric (the API has no
// sockets). environment may be empty, in which case
// the Environment dimension is omitted.
func NewPublisher(client PutMetricDataAPI, namespace, environment, nodeID string, count func() int, interval time.Duration, logger *slog.Logger) *Publisher {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Publisher{
		client:      client,
		namespace:   namespace,
		environment: environment,
		nodeID:      nodeID,
		count:       count,
		interval:    interval,
		logger:      logger,
	}
}

// Run publishes immediately and then every interval until ctx is cancelled.
func (p *Publisher) Run(ctx context.Context) {
	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	for {
		p.publish(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (p *Publisher) publish(ctx context.Context) {
	callCtx, cancel := context.WithTimeout(ctx, publishTimeout)
	defer cancel()

	if _, err := p.client.PutMetricData(callCtx, p.input(time.Now())); err != nil && ctx.Err() == nil {
		p.logger.Warn("publish websocket metric", "err", err)
	}
}

func (p *Publisher) input(now time.Time) *cloudwatch.PutMetricDataInput {
	dims := []types.Dimension{{Name: aws.String("NodeId"), Value: aws.String(p.nodeID)}}
	if p.environment != "" {
		dims = append([]types.Dimension{{Name: aws.String("Environment"), Value: aws.String(p.environment)}}, dims...)
	}
	var data []types.MetricDatum
	if p.count != nil {
		data = append(data, types.MetricDatum{
			MetricName: aws.String(MetricWebSocketConnections),
			Dimensions: dims,
			Timestamp:  aws.Time(now),
			Unit:       types.StandardUnitCount,
			Value:      aws.Float64(float64(p.count())),
		})
	}
	for _, c := range p.counters {
		total := c.total()
		data = append(data, types.MetricDatum{
			MetricName: aws.String(c.name),
			Dimensions: dims,
			Timestamp:  aws.Time(now),
			Unit:       types.StandardUnitCount,
			Value:      aws.Float64(float64(total - c.last)),
		})
		c.last = total
	}
	return &cloudwatch.PutMetricDataInput{Namespace: aws.String(p.namespace), MetricData: data}
}

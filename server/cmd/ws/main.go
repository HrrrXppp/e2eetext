// Command ws is the separate WebSocket service. It owns the sockets and the
// hub, receives events from an SNS-fed SQS queue and forwards them to the
// connected users. It has no database; it validates each client token by asking
// the main service.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/ekhrunov/messenger/server/internal/config"
	"github.com/ekhrunov/messenger/server/internal/metrics"
	"github.com/ekhrunov/messenger/server/internal/middleware"
	"github.com/ekhrunov/messenger/server/internal/ws"
	"github.com/ekhrunov/messenger/server/internal/wsserver"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if err := run(logger); err != nil {
		logger.Error("ws service failed", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.LoadWSService()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.Region))
	if err != nil {
		return err
	}

	validator, err := wsserver.NewAPIValidator(cfg.APIURL, nil)
	if err != nil {
		return err
	}

	instanceID, err := newInstanceID()
	if err != nil {
		return err
	}
	logger = logger.With("instance_id", instanceID)

	hub := ws.NewHub()
	subscriber := ws.NewSubscriber(
		sqs.NewFromConfig(awsCfg), sns.NewFromConfig(awsCfg),
		cfg.TopicARN, cfg.QueuePrefix, instanceID, logger,
		func(userID string, frame []byte) { hub.Deliver(userID, frame) },
	)
	if err := subscriber.Start(ctx); err != nil {
		// A queue may have been created before the failing step.
		subscriber.Close()
		return err
	}
	pollersDone := make(chan struct{})
	go func() {
		defer close(pollersDone)
		subscriber.Run(ctx)
	}()

	if cfg.Metrics.Enabled() {
		logger.Info("cloudwatch metrics enabled", "namespace", cfg.Metrics.Namespace, "environment", cfg.Metrics.Environment)
		publisher := metrics.NewPublisher(
			cloudwatch.NewFromConfig(awsCfg), cfg.Metrics.Namespace, cfg.Metrics.Environment,
			instanceID, hub.ConnectionCount, metrics.DefaultInterval, logger,
		)
		publisher.AddCounter(metrics.MetricFramesDelivered, hub.FramesDelivered)
		go publisher.Run(ctx)
	}

	server := &http.Server{
		Addr: cfg.Addr,
		Handler: wsserver.New(validator, hub, logger, subscriber.Ready, middleware.RateLimitConfig{
			RequestsPerMinute: cfg.RateLimit.RequestsPerMinute,
			Burst:             cfg.RateLimit.Burst,
		}),
		ReadTimeout: 10 * time.Second,
		IdleTimeout: 60 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() {
		logger.Info("ws service listening", "addr", cfg.Addr)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case err := <-serveErr:
		stop()
		<-pollersDone
		subscriber.Close()
		return err
	case <-ctx.Done():
	}
	logger.Info("shutting down")

	// Not ready first, so no new upgrades start; then drop the queue.
	subscriber.Close()
	<-pollersDone

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return server.Shutdown(shutdownCtx)
}

// newInstanceID is unique per process, so two containers on one host get
// separate queues and separate NodeId metric dimensions.
func newInstanceID() (string, error) {
	host, _ := os.Hostname()
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return "", err
	}
	id := hex.EncodeToString(suffix)
	if host != "" {
		id = sanitize(host) + "-" + id
	}
	return id, nil
}

// sanitize keeps characters SQS queue names allow.
func sanitize(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s) && len(out) < 32; i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_' {
			out = append(out, c)
		}
	}
	return string(out)
}

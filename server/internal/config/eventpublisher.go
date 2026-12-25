package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// EventPublisher tunes the SNS publisher that sends realtime events for the
// WebSocket service (ws.SNSPublisher).
type EventPublisher struct {
	// QueueSize is the buffer between callers and the SNS workers. A full
	// buffer drops the event.
	QueueSize int
	// Workers is the number of goroutines calling SNS.
	Workers int
	// Timeout bounds one SNS Publish call.
	Timeout time.Duration
	// MaxFrameBytes caps one chat.unread frame. SNS and SQS allow 256 KiB per
	// message, and the envelope adds a little on top.
	MaxFrameBytes int
}

// DefaultEventPublisher returns the settings used when the environment does
// not override them.
func DefaultEventPublisher() EventPublisher {
	return EventPublisher{
		QueueSize:     1024,
		Workers:       4,
		Timeout:       10 * time.Second,
		MaxFrameBytes: 200 * 1024,
	}
}

// LoadEventPublisher reads EVENTS_PUBLISH_QUEUE_SIZE, EVENTS_PUBLISH_WORKERS,
// EVENTS_PUBLISH_TIMEOUT (a Go duration such as 10s) and
// EVENTS_PUBLISH_MAX_FRAME_BYTES. Unset variables keep their defaults.
func LoadEventPublisher() (EventPublisher, error) {
	cfg := DefaultEventPublisher()
	var err error
	if cfg.QueueSize, err = positiveIntEnv("EVENTS_PUBLISH_QUEUE_SIZE", cfg.QueueSize); err != nil {
		return EventPublisher{}, err
	}
	if cfg.Workers, err = positiveIntEnv("EVENTS_PUBLISH_WORKERS", cfg.Workers); err != nil {
		return EventPublisher{}, err
	}
	if cfg.MaxFrameBytes, err = positiveIntEnv("EVENTS_PUBLISH_MAX_FRAME_BYTES", cfg.MaxFrameBytes); err != nil {
		return EventPublisher{}, err
	}
	if raw := strings.TrimSpace(os.Getenv("EVENTS_PUBLISH_TIMEOUT")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return EventPublisher{}, fmt.Errorf("EVENTS_PUBLISH_TIMEOUT must be a positive duration such as 10s")
		}
		cfg.Timeout = d
	}
	return cfg, nil
}

// positiveIntEnv reads a positive integer variable, or returns def when it is unset.
func positiveIntEnv(name string, def int) (int, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, fmt.Errorf("%s must be a positive integer", name)
	}
	return n, nil
}

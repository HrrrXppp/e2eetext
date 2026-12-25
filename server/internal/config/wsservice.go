package config

import (
	"fmt"
	"net/url"
	"os"
	"strings"
)

// WSService configures the separate WebSocket service (cmd/ws). It has no
// database. Settings come from the environment, except the handshake rate
// limit, which is rate_limits.ws in the JSON file at CONFIG_PATH (the same
// file and key the main service reads).
type WSService struct {
	Addr        string
	TopicARN    string
	Region      string
	QueuePrefix string
	// APIURL is the base URL of the main service the WS service asks to
	// validate client tokens (GET /api/v1/ws/auth).
	APIURL string
	// RateLimit guards the WebSocket upgrade handshake by client IP. A
	// non-positive value disables limiting. It comes from rate_limits.ws in
	// the JSON config, with the built-in default when that key is omitted.
	RateLimit RateLimitConfig
	Metrics   MetricsConfig
}

// LoadWSService reads the WebSocket service settings from the environment.
func LoadWSService() (WSService, error) {
	loadEnvFiles()

	cfg := WSService{
		Addr:        os.Getenv("WS_ADDR"),
		TopicARN:    strings.TrimSpace(os.Getenv("EVENTS_TOPIC_ARN")),
		Region:      strings.TrimSpace(os.Getenv("AWS_REGION")),
		QueuePrefix: strings.TrimSpace(os.Getenv("WS_QUEUE_PREFIX")),
		APIURL:      strings.TrimSpace(os.Getenv("WS_API_URL")),
		Metrics: MetricsConfig{
			Region:      strings.TrimSpace(os.Getenv("AWS_REGION")),
			Namespace:   strings.TrimSpace(os.Getenv("METRICS_CLOUDWATCH_NAMESPACE")),
			Environment: strings.TrimSpace(os.Getenv("METRICS_ENVIRONMENT")),
		},
	}
	fileCfg, err := loadFileConfig()
	if err != nil {
		return WSService{}, err
	}
	cfg.RateLimit = normalizeRateLimits(fileCfg.RateLimits).WS
	if cfg.Addr == "" {
		cfg.Addr = ":8081"
	}
	if cfg.TopicARN == "" {
		return WSService{}, fmt.Errorf("EVENTS_TOPIC_ARN is required")
	}
	if cfg.Region == "" {
		return WSService{}, fmt.Errorf("AWS_REGION is required")
	}
	if cfg.QueuePrefix == "" {
		return WSService{}, fmt.Errorf("WS_QUEUE_PREFIX is required (for example e2eetext-dev-ws-)")
	}
	if cfg.APIURL == "" {
		return WSService{}, fmt.Errorf("WS_API_URL is required (base URL of the main service, for example http://api:8080)")
	}
	if u, err := url.Parse(cfg.APIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return WSService{}, fmt.Errorf("WS_API_URL must be an http(s) URL")
	}
	return cfg, nil
}

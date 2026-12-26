package app

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/ekhrunov/messenger/server/internal/config"
	"github.com/ekhrunov/messenger/server/internal/handler"
	"github.com/ekhrunov/messenger/server/internal/metrics"
	"github.com/ekhrunov/messenger/server/internal/middleware"
	"github.com/ekhrunov/messenger/server/internal/node"
	"github.com/ekhrunov/messenger/server/internal/repository/postgres"
	"github.com/ekhrunov/messenger/server/internal/service"
	"github.com/ekhrunov/messenger/server/internal/ws"
)

type App struct {
	handler http.Handler
	db      *sql.DB
	// events is the SNS publisher, nil unless EVENTS_TOPIC_ARN is set.
	events *ws.SNSPublisher
}

// Close drains events still queued for SNS. Call it after the HTTP server has
// stopped.
func (a *App) Close() {
	if a.events != nil {
		a.events.Close()
	}
}

// New wires the application. Background workers (the optional CloudWatch
// metrics publisher) are started here and stop when ctx is cancelled.
func New(ctx context.Context, cfg config.Config, logger *slog.Logger, db *sql.DB, nodeRegistry node.Registry) (*App, error) {
	oidcProviderRepo := postgres.NewOIDCProviderRepository(db)
	userRepo := postgres.NewUserRepository(db)
	chatRepo := postgres.NewChatRepository(db)
	messageRepo := postgres.NewMessageRepository(db)
	e2eeRepo := postgres.NewE2EERepository(db)
	authService := service.NewAuthService(cfg, oidcProviderRepo)
	userService := service.NewUserService(userRepo, oidcProviderRepo)
	chatService := service.NewChatService(chatRepo, userRepo, oidcProviderRepo)
	e2eeService := service.NewE2EEService(e2eeRepo, chatRepo, userRepo, oidcProviderRepo)
	messageService := service.NewMessageService(messageRepo, chatRepo, userRepo, oidcProviderRepo)
	hub := ws.NewHub()
	// Dual publish (#178 step 3): with EVENTS_TOPIC_ARN set, every event goes to
	// the in-process hub and to SNS for the separate WebSocket service.
	var events ws.EventPublisher = hub
	var snsPublisher *ws.SNSPublisher
	if cfg.EventsTopicARN != "" {
		awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
		if err != nil {
			return nil, fmt.Errorf("load aws config for events: %w", err)
		}
		snsPublisher = ws.NewSNSPublisher(sns.NewFromConfig(awsCfg), cfg.EventsTopicARN, nodeRegistry.ID, cfg.EventPublisher, logger)
		events = ws.MultiPublisher{hub, snsPublisher}
		logger.Info("realtime events also published to sns", "topic", cfg.EventsTopicARN)
	}
	requireAuth := middleware.RequireAuth(authService)

	// Rate limits by route class (see config.RateLimits for the defaults).
	// Auth and WS run before any user identity exists, so they key by IP;
	// Search, Message, and Default run after RequireAuth and key by user,
	// falling back to IP for the handful of authenticated handlers that
	// don't fit a more specific class.
	authLimit := middleware.RateLimit(toMiddlewareRateLimit(cfg.RateLimits.Auth), middleware.IPKey)
	searchLimit := middleware.RateLimit(toMiddlewareRateLimit(cfg.RateLimits.Search), middleware.UserKey)
	messageLimit := middleware.RateLimit(toMiddlewareRateLimit(cfg.RateLimits.Message), middleware.UserKey)
	defaultLimit := middleware.RateLimit(toMiddlewareRateLimit(cfg.RateLimits.Default), middleware.UserKey)
	wsLimit := middleware.RateLimit(toMiddlewareRateLimit(cfg.RateLimits.WS), middleware.IPKey)

	mux := http.NewServeMux()
	mux.Handle("GET /health", handler.NewHealthHandler())
	// Host-specific. The listener sends these two paths here; a static file
	// can only name one host.
	seo := handler.NewSEOHandler(cfg.Sitemap)
	mux.Handle("GET /sitemap.xml", seo)
	mux.Handle("GET /robots.txt", seo)

	authHandler := handler.NewAuthHandler(authService, nodeRegistry)
	mux.Handle("GET /api/v1/auth/providers", authLimit(http.HandlerFunc(authHandler.ListProviders)))
	mux.Handle("GET /api/v1/auth/{provider}/login", authLimit(http.HandlerFunc(authHandler.Login)))
	mux.Handle("GET /api/v1/auth/{provider}/callback", authLimit(http.HandlerFunc(authHandler.Callback)))
	// POST callback: required by providers using response_mode=form_post
	// (Apple, whenever name/email scopes are requested) — the provider POSTs
	// code/state/the one-time "user" field to this same URL instead of a
	// 302 redirect with query params.
	mux.Handle("POST /api/v1/auth/{provider}/callback", authLimit(http.HandlerFunc(authHandler.Callback)))
	mux.Handle("POST /api/v1/auth/refresh", authLimit(http.HandlerFunc(authHandler.Refresh)))

	userHandler := handler.NewUserHandler(userService, nodeRegistry)
	mux.Handle("GET /api/v1/search", requireAuth(searchLimit(http.HandlerFunc(userHandler.Search))))
	mux.Handle("GET /api/v1/user", requireAuth(defaultLimit(http.HandlerFunc(userHandler.List))))
	mux.Handle("POST /api/v1/user", requireAuth(defaultLimit(http.HandlerFunc(userHandler.Create))))
	mux.Handle("GET /api/v1/user/{nodeId}/{localId}", requireAuth(defaultLimit(http.HandlerFunc(userHandler.GetByID))))
	mux.Handle("PATCH /api/v1/user/{nodeId}/{localId}", requireAuth(defaultLimit(http.HandlerFunc(userHandler.Update))))

	chatHandler := handler.NewChatHandler(chatService, e2eeService, events, nodeRegistry)
	mux.Handle("GET /api/v1/chat", requireAuth(defaultLimit(http.HandlerFunc(chatHandler.List))))
	mux.Handle("POST /api/v1/chat", requireAuth(defaultLimit(http.HandlerFunc(chatHandler.Create))))
	mux.Handle("GET /api/v1/chat/{nodeId}/{localId}/members", requireAuth(defaultLimit(http.HandlerFunc(chatHandler.ListMembers))))
	mux.Handle("POST /api/v1/chat/{nodeId}/{localId}/members", requireAuth(defaultLimit(http.HandlerFunc(chatHandler.AddMembers))))
	mux.Handle("DELETE /api/v1/chat/{nodeId}/{localId}/members/{userNodeId}/{userLocalId}", requireAuth(defaultLimit(http.HandlerFunc(chatHandler.RemoveMember))))

	e2eeHandler := handler.NewE2EEHandler(e2eeService, nodeRegistry)
	mux.Handle("PUT /api/v1/user/{nodeId}/{localId}/identity-key", requireAuth(defaultLimit(http.HandlerFunc(e2eeHandler.PutIdentityKey))))
	mux.Handle("GET /api/v1/user/{nodeId}/{localId}/identity-key", requireAuth(defaultLimit(http.HandlerFunc(e2eeHandler.GetIdentityKey))))
	mux.Handle("GET /api/v1/chat/{nodeId}/{localId}/key-wraps", requireAuth(defaultLimit(http.HandlerFunc(e2eeHandler.ListKeyWraps))))
	mux.Handle("POST /api/v1/chat/{nodeId}/{localId}/key-wraps", requireAuth(defaultLimit(http.HandlerFunc(e2eeHandler.AddKeyVersion))))

	messageHandler := handler.NewMessageHandler(messageService, chatRepo, events, nodeRegistry)
	mux.Handle("GET /api/v1/message", requireAuth(messageLimit(http.HandlerFunc(messageHandler.List))))
	mux.Handle("POST /api/v1/message", requireAuth(messageLimit(http.HandlerFunc(messageHandler.Create))))
	mux.Handle("PATCH /api/v1/message/{nodeId}/{localId}", requireAuth(messageLimit(http.HandlerFunc(messageHandler.Update))))

	wsHandler := handler.NewWSHandler(authService, logger, hub, userRepo, oidcProviderRepo)
	mux.Handle("GET /api/v1/ws", wsLimit(http.HandlerFunc(wsHandler.ServeHTTP)))

	// Token check for the separate WebSocket service, which has no database
	// and forwards the client's token here.
	wsAuthHandler := handler.NewWSAuthHandler(userRepo, oidcProviderRepo)
	mux.Handle("GET /api/v1/ws/auth", requireAuth(defaultLimit(http.HandlerFunc(wsAuthHandler.Validate))))

	root := middleware.Logging(logger)(mux)

	application := &App{handler: root, db: db, events: snsPublisher}

	if cfg.Metrics.Enabled() {
		awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(cfg.Metrics.Region))
		if err != nil {
			return nil, fmt.Errorf("load aws config for metrics: %w", err)
		}
		logger.Info("cloudwatch metrics enabled", "namespace", cfg.Metrics.Namespace, "environment", cfg.Metrics.Environment)
		publisher := metrics.NewPublisher(
			cloudwatch.NewFromConfig(awsCfg),
			cfg.Metrics.Namespace,
			cfg.Metrics.Environment,
			nodeRegistry.ID,
			hub.ConnectionCount,
			metrics.DefaultInterval,
			logger,
		)
		publisher.AddCounter(metrics.MetricFramesDelivered, hub.FramesDelivered)
		if snsPublisher != nil {
			publisher.AddCounter(metrics.MetricEventsPublished, snsPublisher.Published)
			publisher.AddCounter(metrics.MetricEventsFailed, snsPublisher.Failed)
		}
		go publisher.Run(ctx)
	}

	return application, nil
}

func (a *App) DB() *sql.DB {
	return a.db
}

func (a *App) Handler() http.Handler {
	return a.handler
}

// toMiddlewareRateLimit adapts config.RateLimitConfig to
// middleware.RateLimitConfig. The two packages each define their own copy of
// this shape (config can't import middleware: middleware depends on service,
// which already depends on config) rather than share a type across layers.
func toMiddlewareRateLimit(cfg config.RateLimitConfig) middleware.RateLimitConfig {
	return middleware.RateLimitConfig{RequestsPerMinute: cfg.RequestsPerMinute, Burst: cfg.Burst}
}

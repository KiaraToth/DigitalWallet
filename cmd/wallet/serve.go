package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"digitalwallet/internal/api"
	"digitalwallet/internal/apikeys"
	"digitalwallet/internal/config"
	"digitalwallet/internal/fraud"
	"digitalwallet/internal/health"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/metrics"
	"digitalwallet/internal/outbox"
	"digitalwallet/internal/users"
	"digitalwallet/web"
)

const shutdownTimeout = 10 * time.Second

func serve(ctx context.Context, logger *slog.Logger, cfg config.Config, db *pgxpool.Pool) error {
	stats := metrics.New()
	stats.WatchPool(db)
	grafanaURL, err := url.Parse(cfg.GrafanaURL)
	if err != nil {
		return fmt.Errorf("reading GRAFANA_URL: %w", err)
	}
	if cfg.GrafanaURL == "" {
		grafanaURL = nil
	}

	rules := fraud.NewRules(db).WithMetrics(stats)
	if err := rules.Load(ctx); err != nil {
		return fmt.Errorf("loading the fraud rules: %w", err)
	}
	checker := fraud.NewChecker(db, rules, cfg.FraudTimeLimit, cfg.FraudFallback).WithMetrics(stats)
	var redisPing health.Pinger
	if cfg.RedisURL != "" {
		behaviour, closeRedis, err := connectRedis(ctx, logger, cfg.RedisURL, db)
		if err != nil {
			return err
		}
		defer closeRedis()
		redisPing = behaviour
		checker.WithBehaviour(behaviour, func(op string, err error) {
			logger.Error("recent behaviour failed", "op", op, "error", err)
		})
		logger.Info("recent behaviour is read from Redis")
	} else {
		logger.Info("recent behaviour is read from PostgreSQL (REDIS_URL is not set)")
	}
	wallets := ledger.NewService(db, checker).WithMetrics(stats)

	monitor := health.NewMonitor(db, rules, wallets, stats, health.Settings{
		RulesReload: cfg.RulesReload, DriftCheck: cfg.DriftCheck, HoldExpiry: cfg.HoldExpiry,
	})
	if redisPing != nil {
		monitor.WithRedis(redisPing)
	}
	go monitor.Run(ctx, 5*time.Second)

	server := &http.Server{
		Addr: cfg.Address,
		Handler: web.Mount(api.New(users.NewService(db), apikeys.NewService(db), wallets, rules, logger, api.Settings{
			SecureCookie:   cfg.SecureCookie,
			FraudTimeLimit: cfg.FraudTimeLimit,
			FraudFallback:  cfg.FraudFallback,
			HoldExpiry:     cfg.HoldExpiry,
			Metrics:        stats,
			Health:         monitor,
			GrafanaURL:     grafanaURL,
		}).Handler(), web.Page()),
		ReadHeaderTimeout: 10 * time.Second,
	}

	// /metrics has its own listener, so it is never on the public address.
	var metricsServer *http.Server
	if cfg.MetricsAddress != "off" {
		listener, err := net.Listen("tcp", cfg.MetricsAddress)
		if err != nil {
			return fmt.Errorf("serving metrics (METRICS_ADDRESS, or \"off\" to turn them off): %w", err)
		}
		mux := http.NewServeMux()
		mux.Handle("GET /metrics", stats.Handler())
		metricsServer = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
		go metricsServer.Serve(listener)
		logger.Info("metrics", "address", "http://"+cfg.MetricsAddress+"/metrics")
	}

	if len(cfg.KafkaBrokers) > 0 {
		producer, err := outbox.NewKafkaProducer(cfg.KafkaBrokers, cfg.KafkaTopic)
		if err != nil {
			return err
		}
		relayCtx, stopRelay := context.WithCancel(ctx)
		relayDone := make(chan struct{})
		relay := outbox.NewRelay(db, producer, cfg.OutboxBatch, cfg.OutboxPoll, logger).WithMetrics(stats)
		monitor.WithRelay(relay)
		go func() {
			defer close(relayDone)
			relay.Run(relayCtx)
		}()
		defer func() {
			stopRelay()
			<-relayDone
			producer.Close()
		}()
		logger.Info("outbox events go to Kafka", "brokers", cfg.KafkaBrokers, "topic", cfg.KafkaTopic)
	} else {
		logger.Info("outbox events are not published (KAFKA_BROKERS is not set)")
	}

	go rules.Listen(ctx, logger)
	go every(ctx, cfg.RulesReload, func(ctx context.Context) {
		if err := rules.Refresh(ctx); err != nil {
			logger.Error("reloading the rules failed", "trigger", "timer", "error", err)
		}
	})
	go every(ctx, cfg.HoldExpiryCheck, func(ctx context.Context) {
		expired, err := wallets.ExpireHolds(ctx, cfg.HoldExpiry)
		if err != nil {
			logger.Error("hold expiry failed", "error", err)
		}
		if expired > 0 {
			logger.Info("holds expired", "count", expired)
		}
	})
	checkDrift := func(ctx context.Context) {
		problems, err := wallets.CheckDrift(ctx)
		if err != nil {
			logger.Error("drift check failed", "error", err)
		}
		for _, problem := range problems {
			logger.Error("ledger drift", "check", problem.Check, "subject", problem.Subject)
		}
	}
	go func() {
		checkDrift(ctx)
		every(ctx, cfg.DriftCheck, checkDrift)
	}()

	stopped := make(chan error, 1)
	go func() { stopped <- server.ListenAndServe() }()
	logger.Info("listening", "address", "http://"+cfg.Address)

	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if metricsServer != nil {
		metricsServer.Shutdown(shutdownCtx)
	}
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// connectRedis opens Redis, checks it answers, and fills it from PostgreSQL if it holds no recent behaviour.
func connectRedis(ctx context.Context, logger *slog.Logger, url string, db *pgxpool.Pool) (*fraud.RedisBehaviour, func(), error) {
	options, err := redis.ParseURL(url)
	if err != nil {
		return nil, nil, fmt.Errorf("reading REDIS_URL: %w", err)
	}
	options.DialTimeout = 2 * time.Second
	client := redis.NewClient(options)

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := client.Ping(pingCtx).Err(); err != nil {
		client.Close()
		return nil, nil, fmt.Errorf("connecting to Redis: %w", err)
	}
	behaviour := fraud.NewRedisBehaviour(client, db, logger)
	if err := behaviour.Prepare(ctx); err != nil {
		client.Close()
		return nil, nil, fmt.Errorf("preparing Redis: %w", err)
	}
	return behaviour, func() { client.Close() }, nil
}

func every(ctx context.Context, interval time.Duration, job func(context.Context)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			job(ctx)
		}
	}
}

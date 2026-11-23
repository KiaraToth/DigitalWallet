package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"digitalwallet/internal/api"
	"digitalwallet/internal/config"
	"digitalwallet/internal/fraud"
	"digitalwallet/internal/ledger"
	"digitalwallet/internal/users"
)

const shutdownTimeout = 10 * time.Second

func serve(ctx context.Context, logger *slog.Logger, cfg config.Config, db *pgxpool.Pool) error {
	wallets := ledger.NewService(db, fraud.NewChecker(db, cfg.FraudTimeLimit, cfg.FraudFallback))
	server := &http.Server{
		Addr: cfg.Address,
		Handler: api.New(users.NewService(db), wallets, fraud.NewRules(db), logger, api.Settings{
			SecureCookie:   cfg.SecureCookie,
			FraudTimeLimit: cfg.FraudTimeLimit,
			FraudFallback:  cfg.FraudFallback,
			HoldExpiry:     cfg.HoldExpiry,
		}).Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go every(ctx, cfg.HoldExpiryCheck, func(ctx context.Context) {
		expired, err := wallets.ExpireHolds(ctx, cfg.HoldExpiry)
		if err != nil {
			logger.Error("hold expiry failed", "error", err)
		}
		if expired > 0 {
			logger.Info("holds expired", "count", expired)
		}
	})
	go every(ctx, cfg.DriftCheck, func(ctx context.Context) {
		problems, err := wallets.CheckDrift(ctx)
		if err != nil {
			logger.Error("drift check failed", "error", err)
		}
		for _, problem := range problems {
			logger.Error("ledger drift", "check", problem.Check, "subject", problem.Subject)
		}
	})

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
	if err := server.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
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

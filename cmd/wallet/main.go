package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"

	"digitalwallet/internal/config"
	"digitalwallet/internal/database"
)

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("wallet stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	owner, err := database.Connect(ctx, cfg.OwnerDatabaseURL)
	if err != nil {
		return err
	}
	defer owner.Close()

	db, err := database.Connect(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer db.Close()

	logger.Info("connected to the database", "database", db.Config().ConnConfig.Database)
	return nil
}

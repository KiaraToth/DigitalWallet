package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"

	"digitalwallet/internal/config"
	"digitalwallet/internal/database"
)

const usage = "usage: go run ./cmd/wallet [reset]"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(logger, os.Args[1:]); err != nil {
		logger.Error("wallet stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, args []string) error {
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
	appRole := db.Config().ConnConfig.User

	switch {
	case len(args) == 0:
		if err := database.CreateSchema(ctx, owner, appRole); err != nil {
			return err
		}
		logger.Info("database ready", "database", db.Config().ConnConfig.Database)
	case len(args) == 1 && args[0] == "reset":
		if err := database.ResetSchema(ctx, owner, appRole); err != nil {
			return err
		}
		logger.Info("database reset", "database", db.Config().ConnConfig.Database)
	default:
		return errors.New(usage)
	}
	return nil
}

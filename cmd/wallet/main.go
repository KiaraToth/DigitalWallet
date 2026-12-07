package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	_ "time/tzdata"

	"digitalwallet/internal/config"
	"digitalwallet/internal/database"
	"digitalwallet/internal/users"
)

const usage = "usage: go run ./cmd/wallet [reset | reset-test | grant-admin <usertag> | revoke-admin <usertag> | healthcheck]"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(logger, os.Args[1:]); err != nil {
		logger.Error("wallet stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger, args []string) error {
	if len(args) == 1 && args[0] == "healthcheck" {
		return healthcheck()
	}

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
		if err := database.Prepare(ctx, owner, appRole); err != nil {
			return err
		}
		logger.Info("database ready", "database", db.Config().ConnConfig.Database)
		owner.Close()
		return serve(ctx, logger, cfg, db)
	case len(args) == 1 && args[0] == "reset":
		if err := database.Reset(ctx, owner, appRole); err != nil {
			return err
		}
		logger.Info("database reset", "database", db.Config().ConnConfig.Database)
	case len(args) == 1 && args[0] == "reset-test":
		if err := resetTestDatabase(ctx, cfg); err != nil {
			return err
		}
		logger.Info("test database reset")
	case len(args) == 2 && args[0] == "grant-admin":
		if err := users.SetAdmin(ctx, owner, args[1], true); err != nil {
			return err
		}
		logger.Info("admin rights granted", "tag", args[1])
	case len(args) == 2 && args[0] == "revoke-admin":
		if err := users.SetAdmin(ctx, owner, args[1], false); err != nil {
			return err
		}
		logger.Info("admin rights revoked", "tag", args[1])
	case len(args) == 1 && (args[0] == "grant-admin" || args[0] == "revoke-admin"):
		return fmt.Errorf("%s needs a usertag, such as: go run ./cmd/wallet %s ana (in PowerShell, write @ana in quotes or leave out the @)", args[0], args[0])
	default:
		return errors.New(usage)
	}
	return nil
}

func resetTestDatabase(ctx context.Context, cfg config.Config) error {
	ownerURL, err := database.TestURL(cfg.OwnerDatabaseURL)
	if err != nil {
		return err
	}
	appURL, err := database.TestURL(cfg.DatabaseURL)
	if err != nil {
		return err
	}

	owner, err := database.Connect(ctx, ownerURL)
	if err != nil {
		return err
	}
	defer owner.Close()
	app, err := database.Connect(ctx, appURL)
	if err != nil {
		return err
	}
	defer app.Close()

	return database.Reset(ctx, owner, app.Config().ConnConfig.User)
}

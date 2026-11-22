package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

type Config struct {
	DatabaseURL      string
	OwnerDatabaseURL string
}

func Load() (Config, error) {
	if err := godotenv.Load(); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Config{}, fmt.Errorf("reading .env: %w", err)
	}

	var missing []string
	require := func(name string) string {
		value := os.Getenv(name)
		if value == "" {
			missing = append(missing, name)
		}
		return value
	}

	cfg := Config{
		DatabaseURL:      require("DATABASE_URL"),
		OwnerDatabaseURL: require("OWNER_DATABASE_URL"),
	}
	if len(missing) > 0 {
		return Config{}, fmt.Errorf("missing settings: %s (see .env.example)", strings.Join(missing, ", "))
	}
	return cfg, nil
}

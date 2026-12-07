package main

import (
	"cmp"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"
)

// healthcheck asks the running server for /v1/health, which pings the database, and fails unless it answers 200. It needs no other setting, so it works without the database URLs.
func healthcheck() error {
	_, port, err := net.SplitHostPort(cmp.Or(os.Getenv("ADDRESS"), "127.0.0.1:8080"))
	if err != nil {
		return fmt.Errorf("healthcheck: reading ADDRESS: %w", err)
	}

	client := http.Client{Timeout: 3 * time.Second}
	response, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/v1/health")
	if err != nil {
		return fmt.Errorf("healthcheck: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck: the server answered %s", response.Status)
	}
	return nil
}

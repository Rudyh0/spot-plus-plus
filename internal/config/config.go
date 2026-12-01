// Package config reads the few deployment settings that must be known before
// the database is open. Everything else (users, Usenet server, download
// clients, API keys) lives in the database and is managed in the web
// interface. Secrets never come from environment variables.
package config

import (
	"fmt"
	"os"
	"strconv"
)

// Config holds the deployment settings.
type Config struct {
	DataDir string // persistent volume, default /data
	Port    int    // HTTP port inside the container, default 8384
}

// FromEnv reads SPOTPP_DATA_DIR and SPOTPP_PORT.
func FromEnv() (Config, error) {
	c := Config{DataDir: "/data", Port: 8384}
	if v := os.Getenv("SPOTPP_DATA_DIR"); v != "" {
		c.DataDir = v
	}
	if v := os.Getenv("SPOTPP_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil || p < 1 || p > 65535 {
			return c, fmt.Errorf("SPOTPP_PORT must be a port number, got %q", v)
		}
		c.Port = p
	}
	return c, nil
}

// Addr is the listen address.
func (c Config) Addr() string { return fmt.Sprintf(":%d", c.Port) }

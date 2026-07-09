// Package config reads TiDB Cloud connection settings from the environment,
// mirroring the Python tools' db.py (same variable names) so the same .env
// files work for both.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Host           string
	Port           int
	User           string
	Password       string
	DatabaseV1     string
	DatabaseV2     string
	SSLVerify      bool
	SSLCA          string // optional path to a custom CA bundle
	WebPort        string
	DefaultWorkers int
	AuthPassphrase string // if empty, the web UI runs without authentication
}

func Load() (*Config, error) {
	host := os.Getenv("TIDB_HOST")
	user := os.Getenv("TIDB_USER")
	password := os.Getenv("TIDB_PASSWORD")

	var missing []string
	if host == "" {
		missing = append(missing, "TIDB_HOST")
	}
	if user == "" {
		missing = append(missing, "TIDB_USER")
	}
	if password == "" {
		missing = append(missing, "TIDB_PASSWORD")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf(
			"missing required environment variable(s): %s. Copy .env.example to .env and fill in your TiDB Cloud connection details",
			strings.Join(missing, ", "),
		)
	}

	port := 4000
	if v := os.Getenv("TIDB_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("invalid TIDB_PORT %q: %w", v, err)
		}
		port = p
	}

	sslVerify := true
	if v := strings.ToLower(strings.TrimSpace(os.Getenv("TIDB_SSL_VERIFY"))); v == "false" || v == "0" || v == "no" {
		sslVerify = false
	}

	dbV1 := os.Getenv("TIDB_DATABASE")
	if dbV1 == "" {
		dbV1 = "retail_rate_demo"
	}
	dbV2 := os.Getenv("TIDB_DATABASE_V2")
	if dbV2 == "" {
		dbV2 = "retail_rate_demo_v2"
	}

	webPort := os.Getenv("WEB_PORT")
	if webPort == "" {
		webPort = "8080"
	}

	workers := 16
	if v := os.Getenv("DEFAULT_WORKERS"); v != "" {
		w, err := strconv.Atoi(v)
		if err == nil && w > 0 {
			workers = w
		}
	}

	return &Config{
		Host:           host,
		Port:           port,
		User:           user,
		Password:       password,
		DatabaseV1:     dbV1,
		DatabaseV2:     dbV2,
		SSLVerify:      sslVerify,
		SSLCA:          os.Getenv("TIDB_SSL_CA"),
		WebPort:        webPort,
		DefaultWorkers: workers,
		AuthPassphrase: os.Getenv("AUTH_PASSPHRASE"),
	}, nil
}

// DatabaseFor returns the configured database name for the given engine
// ("v1" or "v2").
func (c *Config) DatabaseFor(engine string) string {
	if engine == "v2" {
		return c.DatabaseV2
	}
	return c.DatabaseV1
}

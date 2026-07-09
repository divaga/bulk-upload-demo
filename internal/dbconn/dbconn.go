// Package dbconn manages TiDB Cloud connections: TLS setup (mirroring the
// Python tools' TIDB_SSL_VERIFY / TIDB_SSL_CA escape hatches), schema
// creation, and master-data seeding.
package dbconn

import (
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"fmt"
	"os"
	"strings"

	"github.com/go-sql-driver/mysql"

	"bulkupload/internal/config"
)

var tlsRegistered = map[string]bool{}

// registerTLS registers a named TLS config for this cfg (once) and returns
// the name to use in the DSN's tls= param.
func registerTLS(cfg *config.Config) (string, error) {
	name := "tidb-verify"
	tlsConf := &tls.Config{ServerName: cfg.Host}

	if !cfg.SSLVerify {
		name = "tidb-noverify"
		tlsConf.InsecureSkipVerify = true
	} else if cfg.SSLCA != "" {
		name = "tidb-customca"
		pem, err := os.ReadFile(cfg.SSLCA)
		if err != nil {
			return "", fmt.Errorf("reading TIDB_SSL_CA %q: %w", cfg.SSLCA, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return "", fmt.Errorf("no valid certificates found in TIDB_SSL_CA %q", cfg.SSLCA)
		}
		tlsConf.RootCAs = pool
	}
	// else: default verify=true with the system CA pool (Go's tls.Config
	// with RootCAs=nil uses the OS trust store, equivalent to certifi).

	if !tlsRegistered[name] {
		if err := mysql.RegisterTLSConfig(name, tlsConf); err != nil {
			return "", fmt.Errorf("registering TLS config: %w", err)
		}
		tlsRegistered[name] = true
	}
	return name, nil
}

func dsn(cfg *config.Config, database string) (string, error) {
	tlsName, err := registerTLS(cfg)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s:%s@tcp(%s:%d)/%s?parseTime=true&tls=%s",
		cfg.User, cfg.Password, cfg.Host, cfg.Port, database, tlsName), nil
}

// EnsureDatabase creates the database if it doesn't exist yet, using a
// connection with no database selected (max 1 open conn -- a fresh
// CREATE DATABASE target can't appear in a DSN before it exists).
func EnsureDatabase(cfg *config.Config, database string) error {
	d, err := dsn(cfg, "")
	if err != nil {
		return err
	}
	db, err := sql.Open("mysql", d)
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	_, err = db.Exec(fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s`", database))
	return err
}

// Open opens a pooled connection to the given database (must already exist
// -- call EnsureDatabase first).
func Open(cfg *config.Config, database string) (*sql.DB, error) {
	d, err := dsn(cfg, database)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("mysql", d)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// RunSchema executes a .sql script statement-by-statement against db.
// CREATE DATABASE / USE statements are skipped -- the DSN already selects
// the right database (see EnsureDatabase + Open), so those lines (present
// in the embedded schema files for parity with the standalone Python
// tools) would otherwise hardcode the wrong database name here.
func RunSchema(db *sql.DB, script string) error {
	for _, stmt := range strings.Split(script, ";") {
		cleaned := cleanStatement(stmt)
		if cleaned == "" {
			continue
		}
		upper := strings.ToUpper(cleaned)
		if strings.HasPrefix(upper, "CREATE DATABASE") || strings.HasPrefix(upper, "USE ") {
			continue
		}
		if _, err := db.Exec(cleaned); err != nil {
			return fmt.Errorf("executing statement %q: %w", truncate(cleaned, 80), err)
		}
	}
	return nil
}

func cleanStatement(stmt string) string {
	var lines []string
	for _, line := range strings.Split(stmt, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "--") {
			continue
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

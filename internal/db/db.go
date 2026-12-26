// Package db opens the SQLite database and applies embedded migrations.
package db

import (
	"database/sql"
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Open opens (creating if needed) the database at path and migrates it.
func Open(path string) (*sql.DB, error) {
	d, err := sql.Open("sqlite", dsn(path))
	if err != nil {
		return nil, err
	}
	// By default only two idle connections are kept, so requests coming in
	// parallel (a grid of thumbnails, a sync app) kept opening new ones, each
	// setting its pragmas and reading the schema again. Keep a few, and let
	// them go when things are quiet.
	d.SetMaxIdleConns(8)
	d.SetConnMaxIdleTime(5 * time.Minute)
	if err := d.Ping(); err != nil {
		d.Close()
		return nil, err
	}
	if err := migrate(d); err != nil {
		d.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return d, nil
}

func dsn(path string) string {
	return "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)&_txlock=immediate"
}

// migrate applies every migrations/NNNN_name.sql file not yet recorded, in order.
func migrate(d *sql.DB) error { return migrateTo(d, "") }

// migrateTo is migrate stopping after version last ("" for all): tests
// use it to make a database as an older version left it.
func migrateTo(d *sql.DB, last string) error {
	if _, err := d.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY,
		applied_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP)`); err != nil {
		return err
	}
	sub, err := fs.Sub(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	return apply(d, sub, "", last)
}

// MigrateModule applies a module's *.sql files (at the top of files) not yet
// recorded, in order. They are recorded as "<id>/NNNN_name".
func MigrateModule(d *sql.DB, id string, files fs.FS) error { return apply(d, files, id+"/", "") }

func apply(d *sql.DB, files fs.FS, prefix, last string) error {
	names, err := fs.Glob(files, "*.sql")
	if err != nil {
		return err
	}
	sort.Strings(names)
	for _, name := range names {
		version := prefix + strings.TrimSuffix(name, ".sql")
		if last != "" && version > last {
			break
		}
		var n int
		if err := d.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, version).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		body, err := fs.ReadFile(files, name)
		if err != nil {
			return err
		}
		tx, err := d.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %w", version, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version) VALUES (?)`, version); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// Under is an SQL condition for col being folder p or anything inside it,
// with its arguments. It compares bytes, so it is exact: LIKE would ignore
// case and match "Family/..." for "family". '0' is the byte after '/'.
func Under(col, p string) (string, []any) {
	return "(" + col + " = ? OR (" + col + " >= ? AND " + col + " < ?))", []any{p, p + "/", p + "0"}
}

// Inside is Under without p itself.
func Inside(col, p string) (string, []any) {
	return "(" + col + " >= ? AND " + col + " < ?)", []any{p + "/", p + "0"}
}

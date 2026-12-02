// Package db opens the SQLite database per DATABASE.md section 1: one writer
// handle (single connection) and one read-only handle, with pragmas set via
// DSN. It also runs the embedded migrations at startup (section 2).
package db

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/nocturnalismee/luma-monitoring/backend/migrations"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (CONVENTIONS.md 7 allowlist)
)

// migrationFile matches the required NNNN_name.sql layout (DATABASE.md 2).
var migrationFile = regexp.MustCompile(`^[0-9]{4}_[A-Za-z0-9_-]+\.sql$`)

// basePragmas are applied through the DSN so every physical connection gets
// them (DATABASE.md 1). Values: busy_timeout 5s, WAL, synchronous NORMAL,
// foreign_keys on.
const basePragmas = "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)" +
	"&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(1)"

// Open prepares the database at the given path and returns the writer and
// reader handles described in DATABASE.md section 1:
//
//	writer: MaxOpenConns(1); the only handle allowed to write
//	reader: mode=ro, MaxOpenConns(4)
func Open(dbPath string) (writer *sql.DB, reader *sql.DB, err error) {
	writer, err = sql.Open("sqlite", "file:"+dbPath+"?"+basePragmas)
	if err != nil {
		return nil, nil, fmt.Errorf("open writer: %w", err)
	}
	writer.SetMaxOpenConns(1)
	// Verify pragmas actually took effect on a real connection.
	if err := checkPragmas(writer); err != nil {
		writer.Close()
		return nil, nil, err
	}

	reader, err = sql.Open("sqlite",
		"file:"+dbPath+"?mode=ro&"+basePragmas)
	if err != nil {
		writer.Close()
		return nil, nil, fmt.Errorf("open reader: %w", err)
	}
	reader.SetMaxOpenConns(4)
	return writer, reader, nil
}

func checkPragmas(db *sql.DB) error {
	var journal, fks string
	if err := db.QueryRow("PRAGMA journal_mode").Scan(&journal); err != nil {
		return fmt.Errorf("query journal_mode: %w", err)
	}
	if strings.ToLower(journal) != "wal" {
		return fmt.Errorf("PRAGMA journal_mode = %q, want wal", journal)
	}
	if err := db.QueryRow("PRAGMA foreign_keys").Scan(&fks); err != nil {
		return fmt.Errorf("query foreign_keys: %w", err)
	}
	if fks != "1" {
		return fmt.Errorf("PRAGMA foreign_keys = %q, want 1", fks)
	}
	return nil
}

// Migrate applies every embedded migration file not yet recorded in
// schema_migrations, one transaction per file, in version order
// (DATABASE.md section 2). The runner owns schema_migrations; migration files
// must not create it. Migrate is idempotent: running it twice is a no-op.
func Migrate(ctx context.Context, w *sql.DB) error {
	if _, err := w.ExecContext(ctx,
		`CREATE TABLE IF NOT EXISTS schema_migrations (
		   version INTEGER PRIMARY KEY,
		   applied_at INTEGER NOT NULL
		 )`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		return fmt.Errorf("glob migrations: %w", err)
	}
	sort.Strings(names)

	for _, name := range names {
		if !migrationFile.MatchString(path.Base(name)) {
			return fmt.Errorf("migration %q: filename must match NNNN_name.sql", name)
		}
		var version int
		if _, err := fmt.Sscanf(path.Base(name), "%04d_", &version); err != nil {
			return fmt.Errorf("migration %q: bad version prefix: %w", name, err)
		}

		var have int
		err := w.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM schema_migrations WHERE version = ?", version).Scan(&have)
		if err != nil {
			return fmt.Errorf("check version %d: %w", version, err)
		}
		if have > 0 {
			continue
		}

		stmts, err := migrations.FS.ReadFile(name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}

		err = inTx(ctx, w, func(tx *sql.Tx) error {
			for _, stmt := range splitStatements(string(stmts)) {
				if _, err := tx.ExecContext(ctx, stmt); err != nil {
					return fmt.Errorf("migration %s: %w", name, err)
				}
			}
			_, err := tx.ExecContext(ctx,
				"INSERT INTO schema_migrations (version, applied_at) VALUES (?, ?)",
				version, time.Now().UTC().Unix())
			return err
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// inTx runs fn inside a serialisable transaction on the single-connection
// writer.
func inTx(ctx context.Context, w *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := w.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// splitStatements separates a SQL script on semicolons that end a statement.
// Migration files here contain plain DDL without embedded semicolons in
// strings, so a line-aware split is sufficient and keeps errors attributable.
func splitStatements(script string) []string {
	var out []string
	for _, part := range strings.Split(script, ";") {
		if s := stripComments(part); strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out
}

// stripComments removes full-line "--" comments while preserving the relative
// position of inline trailing comments (so "x; -- y" does not fabricate a
// statement boundary). Remaining whitespace-only fragments are dropped by the
// caller.
func stripComments(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "--") {
			lines[i] = ""
			continue
		}
		if idx := strings.Index(line, "--"); idx >= 0 {
			lines[i] = line[:idx]
		}
	}
	return strings.Join(lines, "\n")
}

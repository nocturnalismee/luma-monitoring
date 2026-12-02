package db

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/nocturnalismee/luma-monitoring/backend/migrations"
)

func openTestDB(t *testing.T) (*sql.DB, *sql.DB) {
	t.Helper()
	w, r, err := Open(t.TempDir() + "/luma.db")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { w.Close(); r.Close() })
	return w, r
}

// Kriteria terima 1: pragmas — journal_mode = wal, foreign_keys = 1.
func TestPragmas(t *testing.T) {
	w, r := openTestDB(t)
	ctx := context.Background()

	for name, db := range map[string]*sql.DB{"writer": w, "reader": r} {
		var journal string
		if err := db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal); err != nil {
			t.Fatalf("%s: journal_mode: %v", name, err)
		}
		if strings.ToLower(journal) != "wal" {
			t.Errorf("%s: journal_mode = %q, want wal", name, journal)
		}
		var fks int
		if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&fks); err != nil {
			t.Fatalf("%s: foreign_keys: %v", name, err)
		}
		if fks != 1 {
			t.Errorf("%s: foreign_keys = %d, want 1", name, fks)
		}
	}
}

// Kriteria terima 2: migrasi idempoten dan schema_migrations dibuat runner.
func TestMigrateIdempotent(t *testing.T) {
	w, _ := openTestDB(t)
	ctx := context.Background()

	if err := Migrate(ctx, w); err != nil {
		t.Fatalf("first Migrate: %v", err)
	}
	if err := Migrate(ctx, w); err != nil {
		t.Fatalf("second Migrate (idempotency): %v", err)
	}

	var version, count int
	if err := w.QueryRowContext(ctx,
		"SELECT version, COUNT(*) FROM schema_migrations GROUP BY version").Scan(&version, &count); err != nil {
		t.Fatalf("schema_migrations: %v", err)
	}
	if version != 1 || count != 1 {
		t.Errorf("schema_migrations = (version %d, count %d), want exactly one row for version 1", version, count)
	}

	// Spot-check a few tables from DATABASE.md section 3 exist.
	for _, table := range []string{"servers", "metrics", "users", "sessions",
		"audit_log", "alert_rules", "notification_queue", "app_settings"} {
		var name string
		err := w.QueryRowContext(ctx,
			"SELECT name FROM sqlite_master WHERE type='table' AND name = ?", table).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			t.Errorf("table %q missing after migration", table)
		} else if err != nil {
			t.Fatalf("check table %q: %v", table, err)
		}
	}

	// Runner-owned table must NOT be created by the migration file itself.
	raw := migrationsContainSchemaMigrations(t)
	if raw {
		t.Error("0001_init.sql must not create schema_migrations (DATABASE.md 2)")
	}
}

func migrationsContainSchemaMigrations(t *testing.T) bool {
	t.Helper()
	data, err := migrations.FS.ReadFile("0001_init.sql")
	if err != nil {
		t.Fatalf("read embedded migration: %v", err)
	}
	return strings.Contains(strings.ToLower(string(data)), "create table schema_migrations") ||
		strings.Contains(strings.ToLower(string(data)), "create table if not exists schema_migrations")
}

// Kriteria terima 3: pembaca tidak bisa menulis.
func TestReaderCannotWrite(t *testing.T) {
	w, r := openTestDB(t)
	ctx := context.Background()
	if err := Migrate(ctx, w); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	_, err := r.ExecContext(ctx,
		"INSERT INTO server_groups (name) VALUES ('nope')")
	if err == nil {
		t.Fatal("reader was able to write; DSN mode=ro failed")
	}
	if !strings.Contains(strings.ToLower(err.Error()), "readonly") &&
		!strings.Contains(strings.ToLower(err.Error()), "read-only") {
		t.Logf("reader write error (expected readonly-ish): %v", err)
	}
}

// Kriteria terima 4: dua writer.Do bersamaan berjalan berurutan tanpa
// "database is locked".
func TestWriterDoSerialised(t *testing.T) {
	w, _ := openTestDB(t)
	ctx := context.Background()
	if err := Migrate(ctx, w); err != nil {
		t.Fatalf("Migrate: %v", err)
	}

	writer := NewWriter(w)

	const n = 20
	var wg sync.WaitGroup
	errCh := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			err := writer.Do(ctx, func(tx *sql.Tx) error {
				_, err := tx.ExecContext(ctx,
					"INSERT INTO server_groups (name) VALUES (?)", "g"+strings.Repeat("x", i%5+1)+itoa(i))
				return err
			})
			if err != nil {
				errCh <- err
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		if strings.Contains(strings.ToLower(err.Error()), "database is locked") {
			t.Fatalf("concurrent writer.Do hit 'database is locked': %v", err)
		}
		t.Fatalf("writer.Do: %v", err)
	}

	var rows int
	if err := w.QueryRowContext(ctx, "SELECT COUNT(*) FROM server_groups").Scan(&rows); err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != n {
		t.Errorf("server_groups rows = %d, want %d (all writes committed)", rows, n)
	}
}

func itoa(i int) string {
	return string(rune('A'+i%26)) + string(rune('a'+i/26))
}

// Open must fail cleanly if the file cannot be opened at all (e.g. bad dir).
func TestOpenRejectsBadPath(t *testing.T) {
	_, _, err := Open("/nonexistent-dir-xyz/luma.db")
	if err == nil {
		t.Fatal("Open on nonexistent directory: want error, got nil")
	}
}

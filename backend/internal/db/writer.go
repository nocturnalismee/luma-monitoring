package db

import (
	"context"
	"database/sql"
	"fmt"
)

// Writer is the single write path to SQLite (DATABASE.md 1): every job that
// needs to write — ingest, evaluator, retention, admin API — calls Do instead
// of opening its own write connection. The underlying sql.DB is limited to one
// open connection, so Do calls are serialised and never see
// "database is locked" from contention inside this process.
type Writer struct {
	db *sql.DB
}

// NewWriter wraps the writer handle returned by Open. Passing a multi-
// connection DB defeats the single-writer rule; Open already sets
// SetMaxOpenConns(1).
func NewWriter(db *sql.DB) *Writer { return &Writer{db: db} }

// DB exposes the handle for read queries made on the writer connection when a
// caller needs read-your-writes semantics inside the same logical operation.
// Prefer the reader handle for ordinary reads.
func (w *Writer) DB() *sql.DB { return w.db }

// Ping verifies both handles answer with SELECT 1; used by /healthz (T-003).
func Ping(ctx context.Context, writer, reader *sql.DB) error {
	for _, pair := range []struct {
		name string
		db   *sql.DB
	}{{"writer", writer}, {"reader", reader}} {
		if err := pair.db.PingContext(ctx); err != nil {
			return fmt.Errorf("db ping %s: %w", pair.name, err)
		}
	}
	return nil
}

// Do runs fn inside one transaction on the single writer connection. Calls
// arriving concurrently queue behind each other (MaxOpenConns(1)) rather than
// failing. If fn returns an error the transaction is rolled back.
func (w *Writer) Do(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := w.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("writer: begin: %w", err)
	}
	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil {
			return fmt.Errorf("writer: rollback after %v: %w", err, rbErr)
		}
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("writer: commit: %w", err)
	}
	return nil
}

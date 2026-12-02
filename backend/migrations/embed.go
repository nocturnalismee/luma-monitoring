// Package migrations embeds the SQL migration files (DATABASE.md section 2).
// Files are named NNNN_name.sql and run in lexical order; never edit an
// already-applied migration — add a new file instead.
package migrations

import "embed"

//go:embed *.sql
var FS embed.FS

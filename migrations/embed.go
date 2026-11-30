// Package migrations embeds the SQL schema migrations into the binary.
package migrations

import "embed"

// FS holds the NNNN_description.sql files applied by cmd/migrate.
//
//go:embed *.sql
var FS embed.FS

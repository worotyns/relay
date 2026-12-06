// Package migrations embeds the versioned SQL migrations applied at startup.
package migrations

import "embed"

// FS contains the numbered .sql files in this directory.
//
//go:embed *.sql
var FS embed.FS

package migrations

import "embed"

// FS holds the numbered SQL migrations applied at process start.
//
//go:embed *.sql
var FS embed.FS

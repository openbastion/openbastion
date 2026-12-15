package migrations

import "embed"

// Files contains immutable, numbered API Gateway schema migrations.
//
//go:embed *.sql
var Files embed.FS

// Package migrations embeds the versioned Atlas migration files.
package migrations

import "embed"

// FS holds *.sql and atlas.sum.
//
//go:embed *.sql atlas.sum
var FS embed.FS

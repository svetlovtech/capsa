// Package migrations embeds the SQL migrations, so the binary carries its own
// schema wherever it runs: a release, a wheel, a container.
package migrations

import "embed"

// FS holds the versioned migrations (NNNNN_name.up.sql / .down.sql), applied
// in name order.
//
//go:embed *.sql
var FS embed.FS

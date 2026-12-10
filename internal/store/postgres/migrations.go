package postgres

import (
	"embed"
	"io/fs"
)

// The schema this binary carries: one file a migration, in the order of its numbers.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// Schema answers the migrations this binary carries, in the order of their numbers: what New applies.
func Schema() (fs.FS, error) {
	return fs.Sub(migrationFiles, "migrations")
}

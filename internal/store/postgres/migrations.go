package postgres

import (
	"embed"
	"fmt"
	"io/fs"
)

// The schema this binary carries: one file a migration, in the order of its numbers.
//
//go:embed migrations/*.sql
var migrationFiles embed.FS

// Schema answers the migrations this binary carries, in the order of their numbers: what New applies.
func Schema() (fs.FS, error) {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("the schema's files: %w", err)
	}
	return sub, nil
}

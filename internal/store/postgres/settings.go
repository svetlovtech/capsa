package postgres

import (
	"context"
	"database/sql"
)

// Settings is what the server says of its storage and of the role's right where its tables go: names and booleans,
// never an address.
type Settings struct {
	// FSync says whether the server makes a write durable before it answers (fsync on). Off, a crash loses what
	// was not written to the disk yet.
	FSync bool
	// Schema is the schema the role's tables are made in — the first of its search path; "" when it has none.
	Schema string
	// MayCreate says the role may create its tables and indexes in Schema. A question of the catalogue: no
	// statement is tried.
	MayCreate bool
}

// ReadSettings reads the server's fsync and the role's right in its schema, and changes nothing. Every role may
// read the two. An error is the server's, by its code alone.
func ReadSettings(ctx context.Context, db *sql.DB) (Settings, error) {
	var s Settings
	var fsync string
	if err := db.QueryRowContext(ctx, `SHOW fsync`).Scan(&fsync); err != nil {
		return Settings{}, mapErr(err)
	}
	s.FSync = fsync == "on"
	var schema sql.NullString
	if err := db.QueryRowContext(ctx, roleRight).Scan(&schema, &s.MayCreate); err != nil {
		return Settings{}, mapErr(err)
	}
	s.Schema = schema.String
	return s, nil
}

// roleRight is the schema the role's tables go to and whether the role may create in it. A search path without
// one schema answers no right.
const roleRight = `SELECT current_schema()::text, COALESCE(has_schema_privilege(current_user, current_schema(), 'CREATE'), false)`

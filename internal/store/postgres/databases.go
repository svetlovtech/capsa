package postgres

import (
	"context"
	"fmt"
)

// A database of the instance is made and dropped from the home's own pool: a base lives in a database of its own,
// made from the template at the head of the migrations, and the registry in the home names it. No statement of
// this file takes a parameter — a database's name is an identifier — so every name is checked before it is
// quoted into the statement, and none is written into an error as the address was.

// CreateDatabaseRight says whether the role the store serves as may make a database — CREATEDB, which the
// superuser has — and names the role, for the grant an administrator runs. A base is refused before anything is
// written when the answer is no.
func (s *Store) CreateDatabaseRight(ctx context.Context) (role string, may bool, err error) {
	if err := s.db.QueryRowContext(ctx, `SELECT rolname, rolcreatedb OR rolsuper FROM pg_roles WHERE rolname = current_user`).Scan(&role, &may); err != nil {
		return "", false, fmt.Errorf("the role's right to make a database: %w", mapErr(err))
	}
	return role, may, nil
}

// HasDatabase says whether a database of the name stands on the server.
func (s *Store) HasDatabase(ctx context.Context, name string) (bool, error) {
	if err := CheckDatabaseName(name); err != nil {
		return false, fmt.Errorf("%q %w", name, err)
	}
	var stands bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&stands); err != nil {
		return false, fmt.Errorf("the database %s: %w", name, mapErr(err))
	}
	return stands, nil
}

// CreateDatabase makes a database from a template database: a copy of its files, the schema the template stands
// at — nothing is applied in it. The template may be held by no other session: the server refuses one that is.
// The database is the role's, and its connection string is InDatabase of the home's.
func (s *Store) CreateDatabase(ctx context.Context, name, template string) error {
	quoted, template, err := twoDatabases(name, template)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `CREATE DATABASE `+quoted+` TEMPLATE `+template); err != nil {
		return fmt.Errorf("make the database %s: %w", name, mapErr(err))
	}
	return nil
}

// CreateExtensions makes in the database a connection string names each extension the schema needs, as capsa init makes
// them: once, and nothing else. It is for a database made empty — the template, from template0 — and runs before any store
// opens it. The connection string is the role's own, so each extension is the role's.
func CreateExtensions(ctx context.Context, dsn string) error {
	db, err := Open(dsn)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	for _, name := range neededExtensions {
		if _, err := db.ExecContext(ctx, "CREATE EXTENSION IF NOT EXISTS "+name); err != nil {
			return fmt.Errorf("make the extension %s: %w", name, mapErr(err))
		}
	}
	return nil
}

// DropDatabase drops a database with the connections still open on it: a base is deleted while a request may hold
// its store, and the store is closed first — the connections are ended here all the same.
func (s *Store) DropDatabase(ctx context.Context, name string) error {
	quoted, err := quoteDatabase(name)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DROP DATABASE `+quoted+` WITH (FORCE)`); err != nil {
		return fmt.Errorf("drop the database %s: %w", name, mapErr(err))
	}
	return nil
}

// twoDatabases is a statement's two names — the database and its template — quoted, or the refusal of the first
// that is not a name.
func twoDatabases(name, template string) (quoted, quotedTemplate string, err error) {
	if quoted, err = quoteDatabase(name); err != nil {
		return "", "", err
	}
	if quotedTemplate, err = quoteDatabase(template); err != nil {
		return "", "", fmt.Errorf("the template %w", err)
	}
	return quoted, quotedTemplate, nil
}

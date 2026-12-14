package store

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// DatabaseName is the database of its own a base is given at its making: b_, the slug's first 21 runes with every
// - a _, _, and seven hex characters of the SHA-256 of the base's id — of a-z, 0-9 and _ alone, unique by the id
// and readable in psql. It is made once, at the making, and the registry keeps it: nothing is derived from a slug
// at a request.
func DatabaseName(id, slug string) string {
	var b strings.Builder
	b.WriteString("b_")
	for i, r := range slug {
		if i == databaseSlugRunes {
			break
		}
		if r == '-' {
			r = '_'
		}
		b.WriteRune(r)
	}
	b.WriteRune('_')
	sum := sha256.Sum256([]byte(id))
	b.WriteString(hex.EncodeToString(sum[:])[:databaseIDHex])
	return b.String()
}

// The name of a base's database: what the slug gives of it, and what the id's hash does.
const (
	databaseSlugRunes = 21
	databaseIDHex     = 7

	// TemplateDatabase is the database a base's own is made from: a copy of it carries the schema at the head of the
	// migrations and both extensions, so nothing is applied in a base at its making. It is open only while it is made
	// and brought to the head: the server refuses a copy from a template another session holds.
	TemplateDatabase = "capsa_template"

	// TemplateStatements are the three statements an administrator runs when the role capsa serves as may not make the
	// template — a role capsa init made before it gave CREATEDB, or one an administrator withheld the right from; the
	// role capsa init makes has it. The extensions are a superuser's: the first on the server, the other two in the
	// database the first made. A refusal quotes them as they stand here.
	TemplateStatements = "CREATE DATABASE capsa_template TEMPLATE template0; CREATE EXTENSION vector; CREATE EXTENSION pg_textsearch;"

	// TemplateOwnership says who runs TemplateStatements: a base's database is copied by the role capsa serves as, and
	// the server lets a role that is not a superuser copy a template it owns — the first statement is the role's, once
	// it may create a database, or is run by a superuser and hands the template over; the extensions are a
	// superuser's, in the database the first made.
	TemplateOwnership = "the first as the role, which owns the template then and copies it when a base is made; the other two as a superuser, in the database the first made"
)

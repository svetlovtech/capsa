package store

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

// A base's database is named once, at its making: b_, the slug's first 21 runes with every - a _, _, and seven
// hex characters of the SHA-256 of the id. The id decides the tail — two bases of one slug would be told apart
// by it — and nothing of a name reaches outside a-z, 0-9 and _.
func TestDatabaseName(t *testing.T) {
	id := "0b9b8f3e-6a4d-4f4e-9a3b-2f1d0c5e7a11"
	assert.Equal(t, "b_team_runet_core_da1b528", DatabaseName(id, "team-runet-core"))
	assert.Equal(t, "b_a_0123456789_01234567_da1b528", DatabaseName(id, "a-0123456789-012345678-012345678-0123456789"))
	assert.Equal(t, "b__da1b528", DatabaseName(id, ""), "a slug that gives nothing leaves the hash alone")

	other := "0b9b8f3e-6a4d-4f4e-9a3b-2f1d0c5e7a12"
	assert.NotEqual(t, DatabaseName(id, "one"), DatabaseName(other, "one"), "the id decides the tail")
	assert.Equal(t, DatabaseName(id, "one"), DatabaseName(id, "one"), "and the same id gives the same name")

	shape := regexp.MustCompile(`^b_[a-z0-9_]{0,21}_[0-9a-f]{7}$`)
	for _, slug := range []string{"a", "team-runet-core", "a-0123456789-012345678-012345678-0123456789"} {
		assert.Regexp(t, shape, DatabaseName(id, slug))
	}
}

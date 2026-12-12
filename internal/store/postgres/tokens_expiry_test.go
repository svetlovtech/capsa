package postgres_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// A token's life is one more field of its data: written at the mint and read with the row, in UTC — by the hash,
// by the name and in the listing. A token made without one has none: the field is absent on the row, not empty.
func TestATokensLifeIsReadWithTheRow(t *testing.T) {
	s, db := storeWithItsDatabase(t)
	ctx := t.Context()
	at := time.Date(2030, time.January, 2, 3, 4, 5, 0, time.FixedZone("the zone of the test", 3*3600))
	made, err := s.CreateTokenWithExpiry(ctx, "brief", "hash-1", "mem_", []string{store.ScopeRead}, nil, nil, &at, nil)
	require.NoError(t, err)
	require.NotNil(t, made.ExpiresAt)
	assert.True(t, made.ExpiresAt.Equal(at), "the moment comes back as it was given")
	assert.Equal(t, time.UTC, made.ExpiresAt.Location(), "in UTC")

	var stored string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT data->>'expires_at' FROM tokens WHERE id = $1`, made.ID).Scan(&stored))
	onRow, err := time.Parse(time.RFC3339, stored)
	require.NoError(t, err, "the row keeps RFC 3339: %s", stored)
	assert.True(t, onRow.Equal(at), "the row keeps the moment")

	byHash, err := s.GetTokenByHash(ctx, "hash-1")
	require.NoError(t, err)
	byName, err := s.GetTokenByName(ctx, "brief")
	require.NoError(t, err)
	list, err := s.ListTokens(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	for name, read := range map[string]*store.Token{"by the hash": byHash, "by the name": byName, "in the listing": &list[0]} {
		t.Run(name, func(t *testing.T) {
			require.NotNil(t, read.ExpiresAt)
			assert.True(t, read.ExpiresAt.Equal(at))
			assert.Equal(t, time.UTC, read.ExpiresAt.Location())
			assert.True(t, read.Expired(at), "at its moment a token has run out")
			assert.False(t, read.Expired(at.Add(-time.Second)), "and a moment before it has not")
		})
	}

	_, err = s.CreateToken(ctx, "plain", "hash-2", "mem_", []string{store.ScopeRead}, nil, nil)
	require.NoError(t, err)
	plain, err := s.GetTokenByHash(ctx, "hash-2")
	require.NoError(t, err)
	assert.Nil(t, plain.ExpiresAt, "no expiry written, none read")
	assert.False(t, plain.Expired(time.Now().Add(100*365*24*time.Hour)), "and it never runs out")
	var absent *string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT data->>'expires_at' FROM tokens WHERE id = $1`, plain.ID).Scan(&absent))
	assert.Nil(t, absent, "the property is absent, not empty")
}

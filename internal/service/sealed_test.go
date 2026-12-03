package service

import (
	"crypto/sha256"
	"io"
	"log/slog"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
)

// sealedService is a service over a sealed repository: what goes in through
// a tool comes out through a tool, and nothing of it is in the database. The
// test ends with assertNoPlaintext(t, pool, marker).
func sealedService(t *testing.T, provider embed.Provider) (*Service, *store.Repo, *pgxpool.Pool) {
	t.Helper()
	key := sha256.Sum256([]byte("service sealed key"))
	box, err := store.NewBox(key[:])
	require.NoError(t, err)
	pool := testdb.New(t)
	repo := store.New(pool)
	repo.SetBox(box)
	svc := New(repo, provider, slog.New(slog.NewTextHandler(io.Discard, nil)), Config{})
	return svc, repo, pool
}

// memory_search on a sealed instance answers in plaintext: the chunk, and
// the concept's title and description that come from the sealed row.
func TestSealedSearchAnswersPlaintext(t *testing.T) {
	fake := embed.NewFake(1024)
	svc, _, pool := sealedService(t, fake)
	writer := token(t, svc, store.ScopeRead, store.ScopeWrite)
	_, _, err := svc.PutConcept(t.Context(), writer, "sealed", "conventions/deploy", `---
type: Playbook
title: SEALED-deploy-flow
description: SEALED-Как деплоится
---
## Deploy

SEALED-Прямой SSH запрещён, всё деплоится ansible'ом.
`)
	require.NoError(t, err)

	res, err := svc.Search(t.Context(), writer, &Query{Text: "деплой ansible", Bundle: "sealed"})
	require.NoError(t, err)
	require.Equal(t, "vector", res.Mode)
	require.Len(t, res.Hits, 1)
	assert.Equal(t, "SEALED-deploy-flow", res.Hits[0].Title)
	assert.Equal(t, "SEALED-Как деплоится", res.Hits[0].Description)
	assert.Contains(t, res.Hits[0].Text, "ansible")
	for _, v := range []string{res.Hits[0].Title, res.Hits[0].Description, res.Hits[0].Heading, res.Hits[0].Text} {
		assert.NotContains(t, v, "enc1:", "no ciphertext reaches a caller")
	}
	assertNoPlaintext(t, pool, "SEALED-")
}

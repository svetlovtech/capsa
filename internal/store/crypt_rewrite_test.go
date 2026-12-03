package store

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// rewrite is the single value's step of the two mass rewrites: a no-op for
// a value already in the target form.
func TestRewriteOneValue(t *testing.T) {
	plain := testRepo(t) // no key
	out, changed, err := plain.rewrite(true, "x", "aad")
	require.NoError(t, err)
	assert.Equal(t, "x", out)
	assert.True(t, changed, "without a key, sealing is the identity — but a change")

	out, changed, err = plain.rewrite(true, sealedPrefix+"12345678:x", "aad")
	require.NoError(t, err)
	assert.Equal(t, sealedPrefix+"12345678:x", out)
	assert.False(t, changed, "already sealed: left alone, so a re-run changes nothing")
	out, changed, err = plain.rewrite(false, "x", "aad")
	require.NoError(t, err)
	assert.Equal(t, "x", out)
	assert.False(t, changed, "already plaintext")
	_, changed, err = plain.rewrite(false, sealedPrefix+"12345678:x", "aad")
	require.Error(t, err, "opening a sealed value needs the key")
	assert.True(t, changed)

	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	sealed := testRepo(t)
	sealed.SetBox(box)
	secret, err := box.Seal("secret", "aad")
	require.NoError(t, err)

	out, changed, err = sealed.rewrite(false, secret, "aad")
	require.NoError(t, err)
	assert.Equal(t, "secret", out)
	assert.True(t, changed)
	_, changed, err = sealed.rewrite(false, secret, "another row")
	require.Error(t, err, "a value cannot be opened for another row")
	assert.True(t, changed)
}

// The jsonb column: the sealed form is a JSON string holding a sealed
// value; any other document is plaintext and stays what it is.
func TestRewriteJSON(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	sealed := testRepo(t)
	sealed.SetBox(box)
	doc := `{"type":"Note"}`
	lit, err := box.SealJSON([]byte(doc), "aad")
	require.NoError(t, err)

	out, changed, err := sealed.rewriteJSON(true, doc, "aad")
	require.NoError(t, err)
	assert.True(t, changed)
	opened, err := box.OpenJSON([]byte(out), "aad")
	require.NoError(t, err)
	assert.JSONEq(t, doc, string(opened), "sealed into a string that opens back to the document")

	tests := []struct {
		name    string
		seal    bool
		raw     string
		want    string
		changed bool
	}{
		{"already sealed", true, lit, lit, false},
		{"already plaintext", false, doc, doc, false},
		{"opened", false, lit, doc, true},
		{"a document whose string merely looks sealed", false, `{"a":"enc1:12345678:x"}`, `{"a":"enc1:12345678:x"}`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, changed, err := sealed.rewriteJSON(tt.seal, tt.raw, "aad")
			require.NoError(t, err)
			assert.Equal(t, tt.want, out)
			assert.Equal(t, tt.changed, changed)
		})
	}

	_, changed, err = sealed.rewriteJSON(false, lit, "another column")
	require.Error(t, err)
	assert.True(t, changed)
}

func TestEncryptAllNeedsAKey(t *testing.T) {
	_, err := testRepo(t).EncryptAll(t.Context())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no content key configured")
}

func TestB2I(t *testing.T) {
	assert.Equal(t, 1, b2i(true))
	assert.Equal(t, 0, b2i(false))
}

// The rewrite waits for a row another connection holds only as long as it
// is told to, then fails with the message that names the cause — a run when
// agents are idle — and changes nothing. The wait is shortened for the test;
// the database's clock ends it, not the test's.
func TestRewriteGivesUpOnAHeldRow(t *testing.T) {
	r := testRepo(t) // plaintext
	ctx := t.Context()
	b := seedBundle(t, r, "held")
	res, err := r.UpsertConcept(ctx, concept(b.ID, "ops/ssh", "текст"), "test")
	require.NoError(t, err)
	holder, err := r.db.Begin(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = holder.Rollback(context.Background()) })
	_, err = holder.Exec(ctx, `UPDATE memory_concepts SET content = 'новый текст' WHERE id = $1`, res.ID)
	require.NoError(t, err)
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	r.SetBox(box)
	r.rewriteWait = 20 * time.Millisecond

	n, err := r.EncryptAll(ctx)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "a connection holds content rows", err)
	assert.Zero(t, n, "nothing was rewritten")
	var stored string
	require.NoError(t, r.db.QueryRow(ctx, `SELECT content FROM memory_concepts WHERE id = $1`, res.ID).Scan(&stored))
	assert.False(t, hasPrefix(stored), "the row is as the holder left it")

	require.NoError(t, holder.Rollback(ctx))
	n, err = r.EncryptAll(ctx)
	require.NoError(t, err, "with the lock gone the rewrite goes through")
	assert.Positive(t, n)
}

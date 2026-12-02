package store

import (
	"bytes"
	"crypto/sha256"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testKey and otherKey are two distinct 32-byte keys (a repeated byte would be
// refused as a placeholder).
var (
	testKey  = sha256.Sum256([]byte("test key"))
	otherKey = sha256.Sum256([]byte("other key"))
)

func TestBoxRoundTrip(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	require.True(t, box.Enabled())

	sealed, err := box.Seal("Прямой доступ запрещён\n", "memory:concept:x:content")
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix([]byte(sealed), []byte(sealedPrefix)), "a sealed value carries the version prefix")
	assert.NotContains(t, sealed, "доступ")

	plain, err := box.Open(sealed, "memory:concept:x:content")
	require.NoError(t, err)
	assert.Equal(t, "Прямой доступ запрещён\n", plain)

	// the associated data names the row: a ciphertext moved elsewhere does not open
	_, err = box.Open(sealed, "memory:concept:y:content")
	require.Error(t, err)
}

func TestBoxFreshNonceAndLegacyPlaintext(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	a, err := box.Seal("same", "aad")
	require.NoError(t, err)
	b, err := box.Seal("same", "aad")
	require.NoError(t, err)
	assert.NotEqual(t, a, b, "two seals of one value differ: the nonce is random")

	// a value written before the key existed is read as is
	plain, err := box.Open("written before the key", "aad")
	require.NoError(t, err)
	assert.Equal(t, "written before the key", plain)

	// without a key everything is plaintext, and a sealed value is an error
	none, err := NewBox(nil)
	require.NoError(t, err)
	require.Nil(t, none)
	s, err := none.Seal("x", "aad")
	require.NoError(t, err)
	assert.Equal(t, "x", s)
	_, err = none.Open(a, "aad")
	require.Error(t, err)
}

func TestBoxJSON(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	raw := []byte(`{"type": "Playbook", "title": "deploy"}`)
	lit, err := box.SealJSON(raw, "memory:concept:x:frontmatter")
	require.NoError(t, err)
	assert.True(t, bytes.HasPrefix([]byte(lit), []byte(`"`)), "a JSON string literal, valid for jsonb")
	assert.NotContains(t, lit, "Playbook")

	back, err := box.OpenJSON([]byte(lit), "memory:concept:x:frontmatter")
	require.NoError(t, err)
	assert.JSONEq(t, string(raw), string(back))

	// a plain jsonb document passes through untouched
	through, err := box.OpenJSON(raw, "memory:concept:x:frontmatter")
	require.NoError(t, err)
	assert.Equal(t, string(raw), string(through))
}

func TestParseKey(t *testing.T) {
	enc := []byte("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=") // 32 zero bytes, std base64
	k, err := ParseKey(string(enc))
	require.NoError(t, err)
	assert.Len(t, k, 32)

	k, err = ParseKey("AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA") // raw std
	require.NoError(t, err)
	assert.Len(t, k, 32)

	k, err = ParseKey("  ")
	require.NoError(t, err)
	assert.Empty(t, k, "an empty key means plaintext")

	_, err = ParseKey("not base64!!")
	require.Error(t, err)

	_, err = NewBox([]byte("short"))
	require.ErrorIs(t, err, ErrKeySize)

	_, err = NewBox(bytes.Repeat([]byte{7}, 32))
	require.ErrorIs(t, err, ErrWeakKey, "a placeholder that passes the size check")

	a, err := NewBox(testKey[:])
	require.NoError(t, err)
	b, err := NewBox(otherKey[:])
	require.NoError(t, err)
	sealed, err := a.Seal("x", "aad")
	require.NoError(t, err)
	assert.Equal(t, "enc1:"+a.KeyID()+":", sealed[:len(sealedPrefix)+keyIDLen+1], "the sealed value names its key")
	_, err = b.Open(sealed, "aad")
	require.Error(t, err, "another key does not open what this one sealed")
	assert.Contains(t, err.Error(), "sealed with key "+a.KeyID())
	assert.Contains(t, err.Error(), "configured key is "+b.KeyID())
	assert.NotEqual(t, a.KeyID(), b.KeyID())
	assert.Len(t, a.KeyID(), keyIDLen)
	var none *Box
	assert.Empty(t, none.KeyID(), "no key, no fingerprint")
}

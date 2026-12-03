package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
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
	assert.True(t, strings.HasPrefix(sealed, sealedPrefix), "a sealed value carries the version prefix")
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
	assert.True(t, strings.HasPrefix(lit, `"`), "a JSON string literal, valid for jsonb")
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

// A sealed value that is not well formed, or that was sealed with another
// key or for another row, is an error — never a plaintext, never a panic.
func TestOpenRefusesWhatItCannotOpen(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	other, err := NewBox(otherKey[:])
	require.NoError(t, err)
	sealed, err := box.Seal("secret", "memory:concept:x:content")
	require.NoError(t, err)
	// A tampering that changes a byte whatever the nonce: one bit of the
	// tag. (Replacing the last base64 character with "A" changes nothing in
	// one run out of four: RawStdEncoding keeps no low bits in it, so the
	// character is "A" already whenever the tag's last byte allows.)
	id, raw, err := splitSealed(sealed)
	require.NoError(t, err)
	raw[len(raw)-1] ^= 0x01
	tampered := sealedPrefix + id + ":" + base64.RawStdEncoding.EncodeToString(raw)

	tests := []struct {
		name   string
		box    *Box
		sealed string
		aad    string
		want   string
	}{
		{"no key id", box, "enc1:abc:AAAA", "aad", "malformed (no key id)"},
		{"a key id of the wrong length", box, "enc1:123456789:AAAA", "aad", "malformed (no key id)"},
		{"not base64", box, "enc1:12345678:not!base64", "aad", "does not decode"},
		{"too short for a nonce", box, "enc1:" + box.KeyID() + ":AAAA", "aad", "too short"},
		{"another key", other, sealed, "memory:concept:x:content", "sealed with key " + box.KeyID()},
		{"moved to another row", box, sealed, "memory:concept:y:content", "does not open"},
		{"moved to another column", box, sealed, "memory:concept:x:title", "does not open"},
		{"tampered ciphertext", box, tampered, "memory:concept:x:content", "does not open"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plain, err := tt.box.Open(tt.sealed, tt.aad)
			assert.Empty(t, plain)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}

	// The right key and row still open it: the refusals above were about the value.
	plain, err := box.Open(sealed, "memory:concept:x:content")
	require.NoError(t, err)
	assert.Equal(t, "secret", plain)
}

// Without a box the JSON column helpers pass the document through.
func TestJSONWithoutABox(t *testing.T) {
	none, err := NewBox(nil)
	require.NoError(t, err)
	raw := []byte(`{"type":"Note"}`)
	out, err := none.SealJSON(raw, "aad")
	require.NoError(t, err)
	assert.Equal(t, string(raw), out)
	_, err = none.OpenJSON([]byte(`"enc1:12345678:not-a-sealed-value"`), "aad")
	require.Error(t, err, "a sealed document is refused without a key, not handed out as it is")
	through, err := none.OpenJSON([]byte(`{"type":"Note"}`), "aad")
	require.NoError(t, err)
	assert.Equal(t, `{"type":"Note"}`, string(through), "a plain document passes")
}

func TestParseKeySpellings(t *testing.T) {
	raw := testKey[:]
	for name, spelled := range map[string]string{
		"standard":          base64.StdEncoding.EncodeToString(raw),
		"raw standard":      base64.RawStdEncoding.EncodeToString(raw),
		"url":               base64.URLEncoding.EncodeToString(raw),
		"raw url":           base64.RawURLEncoding.EncodeToString(raw),
		"padded with space": "  " + base64.StdEncoding.EncodeToString(raw) + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			key, err := ParseKey(spelled)
			require.NoError(t, err)
			assert.Equal(t, raw, key)
		})
	}
	for _, bad := range []string{"not base64!!", "AAAA A", "A"} {
		_, err := ParseKey(bad)
		assert.Error(t, err, bad)
	}
	// The size is not ParseKey's to judge: it decodes, NewBox refuses.
	short, err := ParseKey("AAAA")
	require.NoError(t, err)
	assert.Len(t, short, 3)
	_, err = NewBox(short)
	assert.ErrorIs(t, err, ErrKeySize)
}

func TestKeyIDIsAFingerprint(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	sum := sha256.Sum256(testKey[:])
	assert.Equal(t, hex.EncodeToString(sum[:4]), box.KeyID(), "the first 8 hex characters of SHA-256(key)")
	assert.Len(t, box.KeyID(), keyIDLen)
}

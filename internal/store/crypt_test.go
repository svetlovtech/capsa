package store

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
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

// The sealing half of the Box 0.1.0 had, kept for tests alone. No production
// code seals (journal 020); a test that needs a legacy row — a value as 0.1.0
// stored it, before `capsa decrypt` — seals its fixture with these. They are
// the code of v0.1.0's crypt.go (blob 2cd3319), and TestOpenReadsWhat010Wrote
// pins today's Open to values that code wrote, not to these.

// Seal encrypts plain with the associated data aad (the row and column the
// value belongs to, so a ciphertext cannot be moved to another row). A nil Box
// returns plain unchanged.
func (b *Box) Seal(plain, aad string) (string, error) {
	if b == nil {
		return plain, nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("capsa: content nonce: %w", err)
	}
	sealed := b.aead.Seal(nonce, nonce, []byte(plain), []byte(aad))
	return sealedPrefix + b.keyID + ":" + base64.RawStdEncoding.EncodeToString(sealed), nil
}

// SealJSON seals a value stored in a jsonb column: the sealed text is wrapped
// as a JSON string literal, which jsonb accepts as a document.
func (b *Box) SealJSON(raw []byte, aad string) (string, error) {
	if b == nil {
		return string(raw), nil
	}
	sealed, err := b.Seal(string(raw), aad)
	if err != nil {
		return "", err
	}
	lit, err := json.Marshal(sealed) // "enc1..." — base64 needs no escaping
	if err != nil {
		return "", fmt.Errorf("capsa: seal frontmatter: %w", err)
	}
	return string(lit), nil
}

// golden010 is what v0.1.0's own Box (internal/store/crypt.go at the tag,
// blob 2cd3319) wrote for testKey on 2026-12-03: a concept's content and
// frontmatter for one row, and a short value under a bare aad. A database
// sealed by 0.1.0 holds exactly this form, and nothing in this repository
// writes it any more — which is why it is read from literals here.
const (
	golden010KeyID       = "3ffd7a39"
	golden010OtherKeyID  = "ff9a8423"
	golden010Row         = "memory:concept:11111111-2222-3333-4444-555555555555:ops/deploy:"
	golden010Frontmatter = `"enc1:3ffd7a39:dRwkxCY+tb2Ukl5OQi1mbIht0Pr6BZng8SQ979vI+iqhZeLP1qG9hQQ4i75MpMIb/WTRQX2j3E2k+QILG7Bo8WJIPA"`
	golden010Content     = "enc1:3ffd7a39:VXU1SSEaXCDo5ULGnoOhFx/ln7LCEOP+Q6zS3mMLd9rzLEXaAFzHw2fu/pM5jz6VTaKViEaAesHLIPi/Ys7hRGy6WPY2JNiNM976NYoqKQCm/GBQkk342iv/Wj6Bk7OrTAM"
	golden010Short       = "enc1:3ffd7a39:nxf+o2YFGe5deatTwInmAZrinynIyD20AZzP2mCBd5M"
)

// Open reads what 0.1.0 wrote: the fixed form, under the key that sealed it
// and for the row it was sealed for.
func TestOpenReadsWhat010Wrote(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	other, err := NewBox(otherKey[:])
	require.NoError(t, err)
	assert.Equal(t, golden010KeyID, box.KeyID(), "the key id 0.1.0 recorded in its values")
	assert.Equal(t, golden010OtherKeyID, other.KeyID())

	plain, err := box.Open(golden010Content, golden010Row+"content")
	require.NoError(t, err)
	assert.Equal(t, "Прямой доступ запрещён, всё через ansible\n", plain)
	plain, err = box.Open(golden010Short, "aad")
	require.NoError(t, err)
	assert.Equal(t, "same", plain)

	frontmatter, err := box.OpenJSON([]byte(golden010Frontmatter), golden010Row+"frontmatter")
	require.NoError(t, err)
	assert.JSONEq(t, `{"type": "Playbook", "title": "deploy"}`, string(frontmatter))
}

// The test-only seal is the form Open reads: a fixture it makes carries its
// key's id and opens under the row it was sealed for — so a test that seals
// with it stands on the same ground as a row 0.1.0 left.
func TestSealFixtureIsTheFormOpenReads(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	sealed, err := box.Seal("secret", "memory:concept:x:content")
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(sealed, "enc1:"+golden010KeyID+":"), "the prefix and the key's own id")
	assert.NotContains(t, sealed, "secret")

	plain, err := box.Open(sealed, "memory:concept:x:content")
	require.NoError(t, err)
	assert.Equal(t, "secret", plain)

	lit, err := box.SealJSON([]byte(`{"type":"Note"}`), "memory:concept:x:frontmatter")
	require.NoError(t, err)
	back, err := box.OpenJSON([]byte(lit), "memory:concept:x:frontmatter")
	require.NoError(t, err)
	assert.JSONEq(t, `{"type":"Note"}`, string(back))
}

// A sealed value that is not well formed, or that was sealed with another
// key or for another row, is an error — never a plaintext, never a panic.
// The sealed values are 0.1.0's.
func TestOpenRefusesWhatItCannotOpen(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	other, err := NewBox(otherKey[:])
	require.NoError(t, err)
	none, err := NewBox(nil)
	require.NoError(t, err)
	require.Nil(t, none)
	// A tampering that changes a byte whatever the nonce: one bit of the
	// tag. (Replacing the last base64 character with "A" changes nothing in
	// one run out of four: RawStdEncoding keeps no low bits in it, so the
	// character is "A" already whenever the tag's last byte allows.)
	id, raw, err := splitSealed(golden010Content)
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
		{"too short for a nonce", box, "enc1:" + golden010KeyID + ":AAAA", "aad", "too short"},
		{"another key", other, golden010Content, golden010Row + "content", "sealed with key " + golden010KeyID},
		{"moved to another row", box, golden010Content, "memory:concept:x:elsewhere:content", "does not open"},
		{"moved to another column", box, golden010Content, golden010Row + "title", "does not open"},
		{"tampered ciphertext", box, tampered, golden010Row + "content", "does not open"},
		{"no key at all", none, golden010Content, golden010Row + "content", "no content key is configured"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plain, err := tt.box.Open(tt.sealed, tt.aad)
			assert.Empty(t, plain)
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
	// Another key is named as such, both of them: an operator can tell
	// which key the database wants and which one it gave.
	_, err = other.Open(golden010Content, golden010Row+"content")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "configured key is "+golden010OtherKeyID)

	// The refusal without a key says the way out, and no content.
	_, err = none.Open(golden010Content, golden010Row+"content")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "`capsa decrypt --yes`")
	assert.NotContains(t, err.Error(), "ansible")
}

// A value without the prefix is plaintext and is read as it is — with a key
// and without one: every value written since 0.2.0 is one.
func TestOpenReadsPlaintextAsIs(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	none, err := NewBox(nil)
	require.NoError(t, err)
	for _, b := range []*Box{box, none} {
		plain, err := b.Open("written in plaintext", "aad")
		require.NoError(t, err)
		assert.Equal(t, "written in plaintext", plain)
	}
}

// The jsonb column: a JSON string holding a sealed value is opened (how
// 0.1.0 stored the frontmatter); a document is returned as it is — also one
// whose string merely looks sealed — and a sealed document without a key is
// an error, not a document handed out as it is.
func TestOpenJSON(t *testing.T) {
	box, err := NewBox(testKey[:])
	require.NoError(t, err)
	none, err := NewBox(nil)
	require.NoError(t, err)

	// a plain jsonb document passes through untouched
	raw := []byte(`{"type":"Playbook"}`)
	through, err := box.OpenJSON(raw, golden010Row+"frontmatter")
	require.NoError(t, err)
	assert.Equal(t, string(raw), string(through))

	looked := []byte(`{"a":"enc1:12345678:x"}`)
	through, err = box.OpenJSON(looked, "aad")
	require.NoError(t, err)
	assert.Equal(t, string(looked), string(through), "only a document that is a sealed string is opened")

	_, err = none.OpenJSON([]byte(golden010Frontmatter), golden010Row+"frontmatter")
	require.Error(t, err, "a sealed document is refused without a key, not handed out as it is")
	assert.Contains(t, err.Error(), "no content key is configured")
	through, err = none.OpenJSON(raw, "aad")
	require.NoError(t, err)
	assert.Equal(t, string(raw), string(through), "a plain document passes without a key")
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
	assert.Empty(t, k, "an empty key means no key")

	_, err = ParseKey("not base64!!")
	require.Error(t, err)

	_, err = NewBox([]byte("short"))
	require.ErrorIs(t, err, ErrKeySize)

	_, err = NewBox(bytes.Repeat([]byte{7}, 32))
	require.ErrorIs(t, err, ErrWeakKey, "a placeholder that passes the size check")

	var noKey *Box
	assert.Empty(t, noKey.KeyID(), "no key, no fingerprint")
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

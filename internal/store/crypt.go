package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// Box seals content at rest: AES-256-GCM with a random nonce per value. The
// stored form is the text "enc1:" + <key id> + ":" + base64(nonce ||
// ciphertext), so it fits the existing text columns without a schema change.
// The key id is 8 hex characters of the key's fingerprint: a value sealed with
// another key then reads as exactly that, not as "wrong key or moved row", and
// a key rotation can keep the old key alongside the new one. A nil Box stores
// plaintext.
//
// Values without the prefix are read as plaintext, so rows written before a key
// existed stay readable; the `encrypt` subcommand converts them in place.
//
// What is sealed: the text of concepts, chunks, versions, episodes and the
// query log. What stays open: the structural columns the filters and listings
// need (path, type, tags, status, bundle slug) and the vectors. The embedding
// provider still sees plaintext — a vector cannot be computed over ciphertext.
type Box struct {
	aead  cipher.AEAD
	keyID string
}

// sealedPrefix marks a sealed value; a second prefix would mean a key or
// algorithm change and a migration of the stored values. The prefix is what
// tells a sealed value from a legacy plaintext one, so it is not
// authenticated: tampering with it makes a read fail or return garbage, never
// plaintext.
const sealedPrefix = "enc1:"

// keyIDLen is the length of the key fingerprint recorded after the prefix.
const keyIDLen = 8

// ErrKeySize is returned for a key that is not 32 bytes.
var ErrKeySize = errors.New("capsa: content key must be 32 bytes (base64) after decoding")

// ErrWeakKey is returned for a key that is one byte repeated: a placeholder
// that passed the size check, not a key.
var ErrWeakKey = errors.New("capsa: content key is one repeated byte (a placeholder, not a key)")

// NewBox builds a Box over a 32-byte key. A nil or empty key means plaintext:
// the returned Box is nil.
func NewBox(key []byte) (*Box, error) {
	if len(key) == 0 {
		return nil, nil
	}
	if len(key) != 32 {
		return nil, ErrKeySize
	}
	if bytes.Equal(key, bytes.Repeat(key[:1], len(key))) {
		return nil, ErrWeakKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("capsa: content key: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("capsa: content cipher: %w", err)
	}
	sum := sha256.Sum256(key)
	return &Box{aead: aead, keyID: hex.EncodeToString(sum[:4])}, nil
}

// KeyID is the key's fingerprint as recorded in every value the Box seals
// ("" for no key). It is safe to log and to show an operator.
func (b *Box) KeyID() string {
	if b == nil {
		return ""
	}
	return b.keyID
}

// ParseKey decodes a key from the configuration: base64, standard or URL
// alphabet, padded or raw. Empty input is no key.
func ParseKey(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, fmt.Errorf("capsa: content key is not base64")
}

// Enabled tells whether content is sealed.
func (b *Box) Enabled() bool { return b != nil }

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

// splitSealed takes a sealed value apart into its key id and its bytes.
func splitSealed(sealed string) (id string, raw []byte, err error) {
	id, payload, found := strings.Cut(strings.TrimPrefix(sealed, sealedPrefix), ":")
	if !found || keyIDLen != len(id) {
		return "", nil, errors.New("capsa: sealed content is malformed (no key id)")
	}
	raw, err = base64.RawStdEncoding.DecodeString(payload)
	if err != nil {
		return "", nil, fmt.Errorf("capsa: sealed content does not decode: %w", err)
	}
	return id, raw, nil
}

// Open decrypts a sealed value; a value without the prefix is returned as is
// (written before the key existed).
func (b *Box) Open(sealed, aad string) (string, error) {
	if !strings.HasPrefix(sealed, sealedPrefix) {
		return sealed, nil
	}
	if b == nil {
		return "", errors.New("capsa: content is sealed but no content key is configured")
	}
	id, raw, err := splitSealed(sealed)
	if err != nil {
		return "", err
	}
	if id != b.keyID {
		return "", fmt.Errorf("capsa: sealed content was sealed with key %s; the configured key is %s", id, b.keyID)
	}
	n := b.aead.NonceSize()
	if len(raw) < n {
		return "", errors.New("capsa: sealed content is too short")
	}
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], []byte(aad))
	if err != nil {
		return "", fmt.Errorf("capsa: sealed content does not open (wrong key or moved row): %w", err)
	}
	return string(plain), nil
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

// OpenJSON reads a jsonb column written by SealJSON: a JSON string holding a
// sealed value is opened, anything else is returned as is.
func (b *Box) OpenJSON(raw []byte, aad string) ([]byte, error) {
	s := strings.TrimSpace(string(raw))
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var inner string
		if err := json.Unmarshal([]byte(s), &inner); err == nil && strings.HasPrefix(inner, sealedPrefix) {
			plain, err := b.Open(inner, aad)
			if err != nil {
				return nil, err
			}
			return []byte(plain), nil
		}
	}
	return raw, nil
}

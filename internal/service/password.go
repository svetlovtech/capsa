package service

// A password as it is stored and verified: PBKDF2-HMAC-SHA256 of itself, in a
// scheme string, within its bounds.

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
)

const (
	// passwordScheme names the format in the stored string: the scheme's name, not a credential.
	passwordScheme   = "pbkdf2-sha256" //nolint:gosec // a format's name
	saltBytes        = 16
	keyBytes         = 32
	minPasswordBytes = 8
	maxPasswordBytes = 1024
)

var (
	// ErrBadPassword marks a password outside the bounds.
	ErrBadPassword = errors.New("capsa: a password is 8 to 1024 bytes")

	// passwordIterations is PBKDF2's count: 600,000 for PBKDF2-HMAC-SHA256 — what the OWASP Password
	// Storage Cheat Sheet recommends (read 2026-12-05). A variable for the tests' sake alone: they hash
	// and verify by the hundred, so the TestMain lowers it through a setter that stands in a test file
	// (password_pin_test.go), and one test pins this value. No product file writes it, and no setting,
	// environment variable or flag reaches it.
	passwordIterations = 600_000
)

// hashPassword makes what the store holds for a password:
// `pbkdf2-sha256$<iterations>$<salt>$<key>`, salt and key base64url.
func hashPassword(password string) (string, error) {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("password salt: %w", err)
	}
	return pbkdf2Encoded(password, salt, passwordIterations)
}

func pbkdf2Encoded(password string, salt []byte, iter int) (string, error) {
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, keyBytes)
	if err != nil {
		return "", fmt.Errorf("password hash: %w", err)
	}
	return passwordScheme + "$" + strconv.Itoa(iter) + "$" +
		base64.RawURLEncoding.EncodeToString(salt) + "$" + base64.RawURLEncoding.EncodeToString(key), nil
}

// dummyHash is the hash an unknown login is checked against: the work of a wrong password is done for
// a login that does not exist, so the time of a refusal tells nothing. Empty when it could not be made.
var dummyHash = sync.OnceValue(func() string {
	salt := make([]byte, saltBytes)
	if _, err := rand.Read(salt); err != nil {
		return ""
	}
	h, _ := pbkdf2Encoded("", salt, passwordIterations)
	return h
})

// verifyPassword tells whether password is the one the stored string was made of. A stored string that
// is not the scheme's costs the same work and refuses; the count is read from the string and bounded.
func verifyPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 4 || parts[0] != passwordScheme {
		_, _ = pbkdf2.Key(sha256.New, password, []byte("capsa: no such hash"), passwordIterations, keyBytes)
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter < 1 || iter > 10_000_000 {
		_, _ = pbkdf2.Key(sha256.New, password, []byte("capsa: no such hash"), passwordIterations, keyBytes)
		return false
	}
	salt, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil || len(want) == 0 {
		return false
	}
	key, err := pbkdf2.Key(sha256.New, password, salt, iter, len(want))
	return err == nil && subtle.ConstantTimeCompare(key, want) == 1
}

// ValidPassword tells whether the password is inside the bounds.
func ValidPassword(password string) bool {
	return len(password) >= minPasswordBytes && len(password) <= maxPasswordBytes
}

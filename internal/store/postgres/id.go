package postgres

import (
	"crypto/rand"
	"encoding/hex"
)

// newUUID is an id for what keeps a uuid string — a bundle, a token, a user: version 4, lower-case, 8-4-4-4-12 — the
// form every API hands out.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand: since Go 1.24 it never fails; it crashes the program if it would
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8], out[13], out[18], out[23] = '-', '-', '-', '-'
	hex.Encode(out[9:13], b[4:6])
	hex.Encode(out[14:18], b[6:8])
	hex.Encode(out[19:23], b[8:10])
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}

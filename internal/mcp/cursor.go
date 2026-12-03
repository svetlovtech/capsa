package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
)

// A cursor is opaque and stable: the base64url of a JSON object that says
// which listing stopped and where. It names a position — the last path a page
// returned — never a row number, so rows added before it are seen on the next
// call from the start and nothing is returned twice; and because it carries
// the listing's own filters, a cursor sent with another bundle or filter is
// refused rather than reinterpreted. It is not signed: it grants nothing a
// token could not ask for itself — the service applies the token's bundle
// restriction on every call.
type cursor struct {
	Bundle string `json:"b"`
	Prefix string `json:"p"`
	Status string `json:"s"`
	All    bool   `json:"a"`
	After  string `json:"after"`
}

var errBadCursor = errors.New("not a cursor this server issued")

func encodeCursor(c cursor) string {
	raw, _ := json.Marshal(c) //nolint:errchkjson // strings and a bool
	return base64.RawURLEncoding.EncodeToString(raw)
}

func decodeCursor(s string) (cursor, error) {
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return cursor{}, errBadCursor
	}
	var c cursor
	if err := json.Unmarshal(raw, &c); err != nil || !json.Valid(bytes.TrimSpace(raw)) {
		return cursor{}, errBadCursor
	}
	return c, nil
}

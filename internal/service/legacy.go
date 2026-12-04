package service

import "context"

// The way out of a 0.1.0 database. capsa stores plaintext and seals
// nothing (journal 020); what 0.1.0 sealed is opened by one command,
// `capsa decrypt`, through these — the service's wrap of the store's legacy
// side (internal/store/crypt_rewrite.go, crypt_check.go). Nothing else sets
// a key: the server's repository never has one, and a sealed value is what
// its startup check refuses on.

// ProveContentKey opens the first sealed value of every table through the
// repository's key. A key that does not open what is stored is refused here,
// once, before the rewrite touches a row; nothing sealed proves nothing.
func (s *Service) ProveContentKey(ctx context.Context) error {
	return s.repo.ProveContentKey(ctx) //nolint:wrapcheck // worded by the store, the table's name first
}

// DecryptAll opens every sealed content value in place and returns how many
// values changed. The repository must hold the key that sealed them — the
// command proves it first (ProveContentKey). The rewrite is one transaction:
// a value it cannot open takes the whole run back, and the count says zero.
func (s *Service) DecryptAll(ctx context.Context) (int, error) {
	return s.repo.DecryptAll(ctx) //nolint:wrapcheck // worded by the store: "rewrite content: …"
}

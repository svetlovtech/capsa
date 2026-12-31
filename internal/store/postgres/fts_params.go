package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// BM25's two parameters as the engine keeps them when an index names neither: k1, how fast a term's count in a chunk
// stops mattering, and b, how much a chunk's length counts against the index's mean. The pair is the engine's
// documentation's, read on 2026-12-31, and the test holds it to the engine: an index built without the two scores as
// one built with them. At this pair an index leaves them unspoken — as the migration built the plain one — so a store
// opened at the default never rebuilds what stands.
//
// The parameters are an index's own: the operator names them per statement in no function of the engine, and a store
// asked of an index scores by the pair the index was built at. So a change of CAPSA_FTS_K1 or CAPSA_FTS_B is a change
// of the two word indexes — chunks_by_words and chunks_by_norm_words — and a store opened with the new pair builds
// an index at another pair again. A store opened without a pair (Options.WordK1, Options.WordB nil) never touches one:
// the store as it was.
const (
	engineK1 = 1.2
	engineB  = 0.75
)

// wordIndexDefinition is the statement that builds a word index — create is `CREATE INDEX <name>` or the same with
// IF NOT EXISTS — over a column, text or text_norm, at the store's pair. The engine's own pair is left unspoken.
func (s *Store) wordIndexDefinition(create, column string) string {
	def := create + ` ON chunks USING bm25 (` + column + `) WITH (text_config = 'simple'`
	if s.k1 != engineK1 || s.b != engineB {
		def += `, k1 = ` + strconv.FormatFloat(s.k1, 'f', -1, 64) + `, b = ` + strconv.FormatFloat(s.b, 'f', -1, 64)
	}
	return def + `)`
}

// wordIndexAt answers the pair an index stands at — the engine's own where its definition names neither — and whether
// the index stands. The definition is read from pg_class.reloptions, where the server keeps what the index was built
// with.
func (s *Store) wordIndexAt(ctx context.Context, index string) (k1, b float64, stands bool, err error) {
	var options []string
	err = s.db.QueryRowContext(ctx, `SELECT reloptions FROM pg_class WHERE relname = $1 AND relkind = 'i'`, index).Scan(&options)
	if errors.Is(err, sql.ErrNoRows) {
		return engineK1, engineB, false, nil
	}
	if err != nil {
		return 0, 0, false, fmt.Errorf("the index %s of the word search: %w", index, mapErr(err))
	}
	k1, b = engineK1, engineB
	for _, option := range options {
		name, value, found := strings.Cut(option, "=")
		if !found {
			continue
		}
		value = strings.Trim(value, "'") // the server keeps a value as written, in quotes: k1='1.2'
		switch name {
		case "k1":
			k1, err = strconv.ParseFloat(value, 64)
		case "b":
			b, err = strconv.ParseFloat(value, 64)
		}
		if err != nil {
			return 0, 0, true, fmt.Errorf("the index %s of the word search: its %s is not a number: %w", index, name, err)
		}
	}
	return k1, b, true, nil
}

// ensureWordIndex brings a word index that stands to the store's pair: at another pair it is dropped and built again,
// in two statements of their own — each lock ends with its statement — and at the store's pair nothing is written. An
// index that does not stand is not built here: the migration built the plain one, and the setting builds the
// normalised words'. A store opened without a pair asks nothing and writes nothing.
func (s *Store) ensureWordIndex(ctx context.Context, index, column string) error {
	if !s.kbNamed {
		return nil
	}
	k1, b, stands, err := s.wordIndexAt(ctx, index)
	if err != nil || !stands || (k1 == s.k1 && b == s.b) {
		return err
	}
	op := fmt.Sprintf("the index %s of the word search, at k1 %s and b %s", index,
		strconv.FormatFloat(k1, 'g', -1, 64), strconv.FormatFloat(b, 'g', -1, 64))
	if _, err := s.db.ExecContext(ctx, `DROP INDEX `+index); err != nil {
		return fmt.Errorf("%s: %w", op, mapErr(err))
	}
	if _, err := s.db.ExecContext(ctx, s.wordIndexDefinition(`CREATE INDEX `+index, column)); err != nil {
		return fmt.Errorf("%s: %w", op, mapErr(err))
	}
	return nil
}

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
// with, on the pool or inside the transaction of a round under the lock — on the transaction, there: a pool of one
// connection would wait for the connection the round holds.
func (s *Store) wordIndexAt(ctx context.Context, q querier, index string) (k1, b float64, stands bool, err error) {
	var options []string
	err = q.QueryRowContext(ctx, `SELECT reloptions FROM pg_class WHERE relname = $1 AND relkind = 'i'`, index).Scan(&options)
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
// and at the store's pair nothing is written. An index that does not stand is not built here: the migration built the
// plain one, and the setting builds the normalised words'. A store opened without a pair asks nothing and writes
// nothing.
func (s *Store) ensureWordIndex(ctx context.Context, index, column string) error {
	if !s.kbNamed {
		return nil
	}
	return s.bringWordIndex(ctx, index, "the index "+index+" of the word search",
		s.wordIndexDefinition(`CREATE INDEX `+index, column), false)
}

// bringWordIndex brings a word index to the store's pair of BM25's parameters in rounds under the lock of the builds
// (indexRound): two processes that open one database at once bring an index to the pair once, and the one beside a
// build waits for it and reads the index as it stands. The pair is asked of one only where the options name one: a
// store opened without a pair leaves an index that stands, whatever its pair. build is the statement that makes the
// index, and buildMissing says whether it makes one where none stands from the start — the normalised words', by the
// setting — or only where a round of this call dropped one: the plain one is a migration's, and is left. A round
// reads the pair the index stands at, under the lock. Where one stands at the store's pair, the round ends. Where one
// stands at another pair, the round drops it and ends there: the lock the drop takes on the table ends with the
// round, as it ended with its statement, and not with the build that follows. The round after it builds the index,
// or drops again what a process of another pair built in between; each process builds once, so the rounds end. op
// names the index in the error of a statement the round runs.
func (s *Store) bringWordIndex(ctx context.Context, index, op, build string, buildMissing bool) error {
	dropped := false // a round before dropped an index of another pair: where none stands now, this call builds
	for {
		done, err := s.indexRound(ctx, func(tx *sql.Tx) (bool, error) {
			k1, b, stands, err := s.wordIndexAt(ctx, tx, index)
			if err != nil || (stands && (!s.kbNamed || (k1 == s.k1 && b == s.b))) {
				return true, err
			}
			if !stands {
				if !buildMissing && !dropped {
					return true, nil
				}
				if _, err := tx.ExecContext(ctx, build); err != nil {
					return true, fmt.Errorf("%s: %w", op, mapErr(err))
				}
				return true, nil
			}
			at := fmt.Sprintf("%s, at k1 %s and b %s", op,
				strconv.FormatFloat(k1, 'g', -1, 64), strconv.FormatFloat(b, 'g', -1, 64))
			if _, err := tx.ExecContext(ctx, `DROP INDEX `+index); err != nil {
				return false, fmt.Errorf("%s: %w", at, mapErr(err))
			}
			dropped = true
			return false, nil
		})
		if err != nil || done {
			return err
		}
	}
}

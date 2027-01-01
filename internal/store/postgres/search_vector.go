package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/svetlovtech/capsa/internal/store"
)

// The index of the vector search.

// vectorIndex is the index of the vector search: HNSW over a chunk's vector cast to the configured width, by
// cosine distance. The column has no width, so the expression gives the index its own, and the predicate keeps out
// every vector of another width: the cast refuses it. The search names the same expression and the same predicate.
const vectorIndex = "chunks_by_vector"

// settingIndexBuildMem names the setting that gives a build its memory, in the line of a notice.
const settingIndexBuildMem = "CAPSA_INDEX_BUILD_MEM"

// vectorHalf is the type of the index's expression over half precision; vectorFull, over the vector as it stands.
const (
	vectorHalf = "halfvec"
	vectorFull = "vector"
)

// vectorKind is the type of the index's expression at the width given, over half precision or not: `halfvec` when
// the option is on at any width, or the width is above 2,000 — the index takes up to 4,000 dimensions over it
// (pgvector's README at v0.8.7, read 2026-12-30) — and `vector` below, where the full vectors are indexed.
func vectorKind(dim int, half bool) string {
	if half || dim > store.FullVectorDim {
		return vectorHalf
	}
	return vectorFull
}

// vectorCast is the expression given — a column's, a query's — cast to the type and width of the index's form.
// As it stands over `vector`; over `halfvec` a unit vector first: half precision takes no component above 65,504,
// and the cast of a vector as it stands refuses the row — the write of such a vector and a build over it (pgvector
// 0.8.7, 2026-12-31: `"70000" is out of range for type halfvec`) — while the store takes the vector, being finite and
// not zero. The cosine distance is the same for a vector and its unit vector, so the order is unchanged, and the
// stored vectors stay as the model made them. The search's and the near pass's order name the expression as it
// stands, so the index serves them.
func vectorCast(expr string, dim int, kind string) string {
	if kind == vectorHalf {
		return fmt.Sprintf("l2_normalize(%s)::halfvec(%d)", expr, dim)
	}
	return fmt.Sprintf("%s::vector(%d)", expr, dim)
}

// halfvecUnit is what the halfvec index holds before its cast: the column made a unit vector.
const halfvecUnit = "l2_normalize(embedding)"

// vectorIndexExpression is the expression the index holds at the width and the form given.
func vectorIndexExpression(dim int, kind string) string {
	return vectorCast("embedding", dim, kind)
}

// vectorIndexDefinition is the index at the width given, over half precision or not: built where a vector stands
// and is as wide.
func vectorIndexDefinition(dim int, half bool) string {
	kind := vectorKind(dim, half)
	return fmt.Sprintf(`CREATE INDEX IF NOT EXISTS %s ON chunks USING hnsw ((%s) %s_cosine_ops)
		WHERE embedding IS NOT NULL AND vector_dims(embedding) = %d`, vectorIndex, vectorIndexExpression(dim, kind), kind, dim)
}

// kind is the type of this store's index at its width: over half precision when the store was opened so
// (Options.VectorHalf) or the width is above 2,000.
func (s *Store) kind() string {
	return vectorKind(s.dim, s.half)
}

// ensureVectorIndex builds the index of the vector search when the database has none at the store's width and form:
// every process that opens the store passes here, and a second start changes nothing — one read of the catalogue.
// An index of another width or form is replaced — the model was switched, or the option was turned: the index is
// one, and its name is one, so the form the configuration names is built again over it; the stored vectors are not
// made again. With no width — no embeddings provider — nothing is built.
//
// The catalogue is read again and the index built in rounds under the lock of the builds (indexRound): two
// processes that open one database at once build it once, and the one beside a build waits for it and reads it
// built. A round reads the catalogue under the lock. The index at the store's width and form — another process
// built it — is the round's whole work. Where none stands, the round builds it. An index of another width or form
// is dropped, and the round ends with the drop: the lock the drop takes on the table ends with the round, as it
// ended with its statement, and not with the build that follows. The round after it builds, or drops again what a
// process of another width or form built in between; each process builds once, so the rounds end.
func (s *Store) ensureVectorIndex(ctx context.Context) error {
	if s.dim <= 0 {
		return nil
	}
	built, err := s.indexedAt(ctx)
	if err != nil || built {
		return err
	}
	for {
		done, err := s.indexRound(ctx, func(tx *sql.Tx) (bool, error) {
			def, err := indexDefinitionIn(ctx, tx)
			if err != nil {
				return false, err
			}
			if indexIsAtWidth(def, s.dim, s.kind()) {
				return true, nil
			}
			if def != "" {
				if _, err := tx.ExecContext(ctx, `DROP INDEX IF EXISTS chunks_by_vector`); err != nil {
					return false, mapErr(err)
				}
				return false, nil
			}
			return true, s.createVectorIndex(ctx, tx)
		})
		if err != nil {
			return fmt.Errorf("the index of the vector search: %w", err)
		}
		if done {
			return nil
		}
	}
}

// buildVectorIndex builds the index of the vector search again, whatever stands. The index that stood goes first,
// in a statement of its own: its lock ends with that statement, while in the transaction of the build it would be
// held to the build's end, over the reads too. The build is a transaction of its own (createVectorIndex). The open
// does not come here: under the lock of the builds it reads first (ensureVectorIndex).
func (s *Store) buildVectorIndex(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DROP INDEX IF EXISTS chunks_by_vector`); err != nil {
		return fmt.Errorf("the index of the vector search: %w", mapErr(err))
	}
	if err := s.transact(ctx, func(tx *sql.Tx) error { return s.createVectorIndex(ctx, tx) }); err != nil {
		return fmt.Errorf("the index of the vector search: %w", err)
	}
	return nil
}

// createVectorIndex is the build itself, in the transaction given. The memory Options names is the build's alone:
// set_config with is_local is SET LOCAL, and the value ends with the transaction — no other statement of the server
// is given it. Unset, the server's own value stands. The lock over the writes is the one CREATE INDEX holds — from
// the statement to the commit, which follows at once. A notice of the build — the graph that no longer fits the
// memory — is logged as the server says it (logBuildNotice).
func (s *Store) createVectorIndex(ctx context.Context, tx *sql.Tx) error {
	if s.buildMem != "" {
		if _, err := tx.ExecContext(ctx, `SELECT set_config('maintenance_work_mem', $1, true)`, s.buildMem); err != nil {
			return mapErr(err)
		}
	}
	_, err := tx.ExecContext(ctx, vectorIndexDefinition(s.dim, s.half))
	return mapErr(err)
}

// noFitPrefix is how the engine begins the notice that the graph of an HNSW index outgrew the memory of its build;
// the count of the tuples follows it.
const noFitPrefix = "hnsw graph no longer fits into maintenance_work_mem after "

// logBuildNotice is the pool's reader of the server's notices, over logger — none given, slog's default: the one
// of a build whose graph no longer fits is one line — the count of its tuples, the engine's own message and hint,
// and the setting to raise. Every other notice is dropped here: a server's text reaches a log line in this one
// notice alone, and it carries no content of the database.
func logBuildNotice(logger *slog.Logger) pgconn.NoticeHandler {
	if logger == nil {
		logger = slog.Default()
	}
	return func(_ *pgconn.PgConn, notice *pgconn.Notice) {
		if !strings.HasPrefix(notice.Message, noFitPrefix) {
			return
		}
		attrs := []any{"setting", settingIndexBuildMem, "notice", notice.Message, "hint", notice.Hint}
		if count, ok := strings.CutSuffix(strings.TrimPrefix(notice.Message, noFitPrefix), " tuples"); ok {
			attrs = append(attrs, "tuples", count)
		}
		logger.Warn("the index of the vector search: its graph no longer fits the memory of the build; raise the setting", attrs...)
	}
}

// indexedAt says whether the index stands at the store's width and form.
func (s *Store) indexedAt(ctx context.Context) (bool, error) {
	def, err := s.IndexDefinition(ctx)
	if err != nil {
		return false, err
	}
	return indexIsAtWidth(def, s.dim, s.kind()), nil
}

// IndexDefinition is the catalogue's definition of the index of the vector search: "" when none stands. The store
// asks it at its open; the doctor's check is the one read a door makes, to say which index stands.
func (s *Store) IndexDefinition(ctx context.Context) (string, error) {
	return indexDefinitionIn(ctx, s.db)
}

// indexDefinitionIn is IndexDefinition read on the pool or inside the transaction of a round under the lock — on
// the transaction, there: a pool of one connection would wait for the connection the round holds.
func indexDefinitionIn(ctx context.Context, q querier) (string, error) {
	var def sql.NullString
	err := q.QueryRowContext(ctx, `SELECT indexdef FROM pg_indexes WHERE indexname = $1`, vectorIndex).Scan(&def)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("the index of the vector search: %w", mapErr(err))
	}
	return def.String, nil
}

// indexIsAtWidth says whether a definition the catalogue gives is the index's at the width and form given: it
// carries the cast to the form's own type and width and the operator class of that type — `vector` to 2,000
// dimensions, `halfvec` above and wherever the option is on — and over halfvec the unit vector before the cast.
// The catalogue prints the cast with the expression in brackets — `((l2_normalize(embedding))::halfvec(2048)) halfvec_cosine_ops` —
// so the two are read apart, and the one's cast is never read as the other's. One of another form or width is not
// the one asked for, and is built again — as one of another width was.
func indexIsAtWidth(definition string, dim int, kind string) bool {
	if !strings.Contains(definition, fmt.Sprintf("::%s(%d)", kind, dim)) || !strings.Contains(definition, kind+"_cosine_ops") {
		return false
	}
	return kind != vectorHalf || strings.Contains(definition, halfvecUnit)
}

package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/pgvector/pgvector-go"
	"github.com/svetlovtech/capsa/internal/store"
)

// The indexer's own write and the sidecar's. A vector is stored under the version of the concept it was cut from,
// and only on a chunk pending for the model: never over the model's own. No audit row and no number: a vector is
// not knowledge.

// The subject of the two writes' errors: the indexer's and the sidecar's.
const (
	opEmbeddings = "store embeddings"
	opVectors    = "store vectors"
)

// usableVector says whether a vector can be stored: the configured width, finite, not all zero. With no width — no
// embeddings provider — nothing is stored.
func (s *Store) usableVector(v []float32) bool {
	if len(v) != s.dim || s.dim <= 0 {
		return false
	}
	var norm float64
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
		norm += float64(x) * float64(x)
	}
	return norm > 0
}

// usableAll is the check before anything is sent: as many vectors as ords, and every one usable. The error names
// the operation and the chunk; of names the concept its chunks are of, "" when the operation is one concept's own.
func (s *Store) usableAll(subject, of string, ords []int, vecs [][]float32) error {
	if len(ords) != len(vecs) {
		return fmt.Errorf("%s: %s%d ords for %d vectors", subject, scoped(of, ": "), len(ords), len(vecs))
	}
	for i, ord := range ords {
		if !s.usableVector(vecs[i]) {
			return fmt.Errorf("%s: %schunk %d has an unusable vector (length %d, NaN, Inf or all zero; the width is %d)",
				subject, scoped(of, " "), ord, len(vecs[i]), s.dim)
		}
	}
	return nil
}

// scoped is a concept's name before what is said of its chunks, and nothing when of is "".
func scoped(of, sep string) string {
	if of == "" {
		return ""
	}
	return of + sep
}

// SetChunkEmbeddings stores the vectors of a concept's chunks — ords[i] takes vecs[i] — under the concept's
// version: a late answer, for a concept rewritten meanwhile, sets nothing. A chunk takes a vector only while it is
// pending for the model, and only while no adoption replaced the model. One transaction of its own, under the
// adoption's lock (lockAdoption). Every vector is checked before anything is sent; one unusable refuses the call
// and nothing is written. The count is the chunks set.
func (s *Store) SetChunkEmbeddings(ctx context.Context, conceptID int64, version int, model string, ords []int, vecs [][]float32) (int, error) {
	if err := s.usableAll(opEmbeddings, "", ords, vecs); err != nil {
		return 0, err
	}
	stored := 0
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if err := lockAdoption(ctx, tx, opEmbeddings); err != nil {
			return err
		}
		n, err := setVectors(ctx, tx, conceptID, version, model, ords, vecs)
		stored = n
		if err != nil {
			return fmt.Errorf("%s: %w", opEmbeddings, err)
		}
		return nil
	})
	return stored, err
}

// adoptedOnly is setVectors' guard on the marker of the adoption: the write stands while the marker is absent or
// names the model the vectors were made by. The statement reads the marker in its own snapshot, so a write that
// stands after an adoption sees the model the adoption wrote and stores nothing under the one it replaced.
const adoptedOnly = ` AND NOT EXISTS (SELECT 1 FROM meta WHERE name = '` + embeddingModelMarker + `' AND value <> $%d)`

// setVectors is one statement of a transaction that holds the adoption's lock: each chunk named takes its vector
// and the model that made it, and leaves the page of the pending — only while the concept stands at the version,
// the chunk is pending for the model — by the rule or by its flag: an adoption flags a vector of another width
// whatever its recorded model, which the rule alone leaves out — and no adoption replaced the model (adoptedOnly). A chunk that takes
// nothing here is the adopted model's to make again, and the next pass lists it. The count is the chunks it set.
func setVectors(ctx context.Context, tx *sql.Tx, conceptID int64, version int, model string, ords []int, vecs [][]float32) (int, error) {
	if len(ords) == 0 {
		return 0, nil
	}
	// The parameters in the statement's order: the concept and its version, then the model the rule names —
	// which the guard reads too — then the ords and the vectors.
	rule, args := pendingRule(model, []any{conceptID, version}, false)
	guard := fmt.Sprintf(adoptedOnly, len(args))
	args = append(args, ords, vectorArray(vecs))
	//nolint:gosec // G202: the statement is the package's own text; a value travels as a parameter
	res, err := tx.ExecContext(ctx, `UPDATE chunks k SET embedding = v.vec, embedding_model = $3, pending = false, queued = NULL
		FROM unnest($4::int[], $5::vector[]) AS v(ord, vec)
		WHERE k.concept_id = $1 AND k.ord = v.ord AND $2 = (SELECT c.version FROM concepts c WHERE c.id = $1)
			AND (`+rule+` OR k.pending)`+guard, args...)
	if err != nil {
		return 0, mapErr(err)
	}
	n, err := rowsMoved(res, nil)
	return int(n), err
}

// vectorArray is vectors as the text of a vector[]: each in pgvector's own form, quoted, in braces.
func vectorArray(vecs [][]float32) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, v := range vecs {
		if i > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('"')
		b.WriteString(pgvector.NewVector(v).String())
		b.WriteByte('"')
	}
	b.WriteByte('}')
	return b.String()
}

// vectorOf is a vector the database answered as text.
func vectorOf(text string) ([]float32, error) {
	var v pgvector.Vector
	if err := v.Parse(text); err != nil {
		return nil, fmt.Errorf("a stored vector: %w", err)
	}
	return v.Slice(), nil
}

// StoreChunkVectors stores the vectors of concepts' chunks as the indexer does, each under its concept's version:
// the sidecar of an import, whose identity is the configured model's. One transaction holds everything the caller
// gives it, so it stands whole or none of it does, under the adoption's lock as every write of a vector is
// (lockAdoption): a record is taken while its chunk is pending for the identity and no adoption replaced it;
// under a model an adoption replaced nothing is taken and the chunks wait for the indexer. awaited has nothing to
// decide here, a call that returns has committed. No audit row. Every vector is checked before anything is
// written; one unusable refuses the page.
func (s *Store) StoreChunkVectors(ctx context.Context, identity string, in []store.ConceptVectorsIn, _ bool) (int, error) {
	if len(in) == 0 {
		return 0, nil
	}
	if identity == "" {
		return 0, errors.New(opVectors + ": no identity")
	}
	for _, c := range in {
		if err := s.usableAll(opVectors, fmt.Sprintf("concept %d", c.ID), c.Ords, c.Vectors); err != nil {
			return 0, err
		}
	}
	stored := 0
	err := s.transact(ctx, func(tx *sql.Tx) error {
		if err := lockAdoption(ctx, tx, opVectors); err != nil {
			return err
		}
		for _, c := range in {
			n, err := setVectors(ctx, tx, c.ID, c.Version, identity, c.Ords, c.Vectors)
			stored += n
			if err != nil {
				return fmt.Errorf("%s: %w", opVectors, err)
			}
		}
		return nil
	})
	return stored, err
}

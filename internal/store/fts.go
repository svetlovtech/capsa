package store

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// The full-text vector names no language. Its three legs — the heading (A),
// the text (B) and the text with its identifier separators split (C) — are
// built with one text-search configuration for every script: `simple`, the
// one PostgreSQL ships without a dictionary, unless the installation names
// another (CAPSA_FTS_CONFIG). A fourth leg (D) holds the character bigrams of
// every run written without spaces: in such scripts the parser sees a whole
// clause as one token, so a word inside it can be found only by its
// characters. Which characters form such a run is decided by Unicode script
// ranges, never by a language.

// DefaultFTSConfig is PostgreSQL's configuration without a dictionary — the
// one every database has: it lowercases a word and keeps it whole.
const DefaultFTSConfig = "simple"

// noDictionary is the configuration a prefix is cut under.
const noDictionary = DefaultFTSConfig

// ValidFTSConfig says whether name can be a text-search configuration's name:
// a PostgreSQL name, unquoted and lowercased, as `\\dF` lists them. A name
// that passes is safe to write into the store's SQL as a literal; whether the
// database has it is SetFTSConfig's question.
func ValidFTSConfig(name string) bool { return ftsConfigName.MatchString(name) }

// tsvShape is the shape of the full-text vector the store writes: 1 is the
// three legs and the bigram one. A row of an older shape — written before the
// bigram leg, or under another configuration — is rebuilt by BackfillFTS.
const tsvShape = 1

// unspaced are the scripts whose writing puts no space between words: a word
// is a run of two or more of their characters inside a longer run.
var unspaced = []*unicode.RangeTable{
	unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul,
	unicode.Thai, unicode.Lao, unicode.Khmer, unicode.Myanmar,
}

// unspacedMarks are characters that write inside a word of an unspaced
// script although Unicode's script data files them under Common: the
// prolonged sound mark, full- and half-width.
var unspacedMarks = &unicode.RangeTable{
	R16: []unicode.Range16{{Lo: 0x30FC, Hi: 0x30FC, Stride: 1}, {Lo: 0xFF70, Hi: 0xFF70, Stride: 1}}, LatinOffset: 2}

// ftsConfigName is what a configuration may be called.
var ftsConfigName = regexp.MustCompile(`^[a-z0-9_]{1,63}$`)

// SetFTSConfig names the text-search configuration the three legs of a
// vector are built with and matched against, and checks it is one of the
// database's — the configuration is the database's, not capsa's. Without it
// the repository uses simple. The error names the setting.
func (r *Repo) SetFTSConfig(ctx context.Context, name string) error {
	if !ValidFTSConfig(name) {
		return fmt.Errorf("CAPSA_FTS_CONFIG: %q is not a text-search configuration's name", name)
	}
	var there int
	if err := r.db.QueryRow(ctx, `SELECT 1 FROM pg_ts_config WHERE cfgname = $1`, name).Scan(&there); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("CAPSA_FTS_CONFIG: %q is not a text-search configuration of this database (\\dF lists them)", name)
		}
		return fmt.Errorf("CAPSA_FTS_CONFIG: look up %q: %w", name, err)
	}
	r.ftsConfig = name
	return nil
}

// chunkTSVAt is the full-text vector of a chunk as SQL: $base is the
// heading, $base+1 the text and $base+2 the bigram leg, a tsvector literal
// the store builds (bigramVector): its lexemes are the bigrams as they are,
// whatever the parser and the locale make of their characters, and each
// carries its place in the text, so that a phrase — bigrams next to each
// other — ranks above the same bigrams apart. It is written for every chunk:
// a vector is never withheld. (Until 0.2.0 a first parameter said whether the
// row was sealed, and a sealed row got NULL — journal 020.)
func (r *Repo) chunkTSVAt(base int) string {
	cfg := `'` + r.configName() + `'::regconfig`
	return fmt.Sprintf(`setweight(to_tsvector(%s, coalesce($%d, '')), 'A') ||
	setweight(to_tsvector(%s, $%d), 'B') ||
	setweight(to_tsvector('simple', regexp_replace($%d, '[_.\-/]+', ' ', 'g')), 'C') ||
	setweight($%d::tsvector, 'D')`,
		cfg, base, cfg, base+1, base+1, base+2)
}

// configName is the configuration in force: simple unless another was set.
func (r *Repo) configName() string {
	if r.ftsConfig == "" {
		return noDictionary
	}
	return r.ftsConfig
}

// ftsRow is a stored chunk as BackfillFTS reads it.
type ftsRow struct {
	ID        int64   `db:"id"`
	ConceptID int64   `db:"concept_id"`
	Ord       int     `db:"ord"`
	Heading   string  `db:"heading"`
	Text      string  `db:"text"`
	Version   int     `db:"tsv_version"`
	Config    *string `db:"tsv_config"`
}

// BackfillFTS brings up to limit stored vectors to the shape the store
// writes now, oldest row first, and returns how many it changed. A row is
// due when its shape is older (written before the bigram leg) or when it was
// built under another configuration (the setting changed). The first case
// appends the bigram leg to three legs that are already right; the second
// rebuilds the vector as a write would. A row with no vector is not due
// here: only `capsa decrypt` writes one whole (a row capsa 0.1.0 sealed).
func (r *Repo) BackfillFTS(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 256
	}
	rows, err := r.conn().Query(ctx, `SELECT k.id, k.concept_id, k.ord, k.heading, k.text, k.tsv_version, k.tsv_config
		FROM memory_chunks k
		WHERE k.tsv IS NOT NULL AND (k.tsv_version < $1 OR k.tsv_config IS DISTINCT FROM $2)
		ORDER BY k.id LIMIT $3`, tsvShape, r.configName(), limit)
	if err != nil {
		return 0, fmt.Errorf("list the full-text vectors to rebuild: %w", err)
	}
	due, err := pgx.CollectRows(rows, pgx.RowToStructByName[ftsRow])
	if err != nil {
		return 0, opErr("list the full-text vectors to rebuild", err)
	}
	if len(due) == 0 {
		return 0, nil
	}
	batch := &pgx.Batch{}
	n := 0
	for i := range due {
		row := due[i]
		chunk := chunkAAD(row.ConceptID, row.Ord)
		heading, err := r.open(row.Heading, chunk+"heading")
		if err != nil {
			return n, err
		}
		text, err := r.open(row.Text, chunk+"text")
		if err != nil {
			return n, err
		}
		bigrams := bigramVector(heading, text)
		if row.Config != nil && *row.Config == r.configName() {
			// Three legs under the configured configuration (what the
			// migration left): only the bigram leg is missing.
			if bigrams == "" {
				batch.Queue(`UPDATE memory_chunks SET tsv_version = $2 WHERE id = $1`, row.ID, tsvShape)
			} else {
				batch.Queue(`UPDATE memory_chunks SET tsv = tsv || setweight($2::tsvector, 'D'), tsv_version = $3 WHERE id = $1`,
					row.ID, bigrams, tsvShape)
			}
		} else {
			batch.Queue(`UPDATE memory_chunks SET tsv = `+r.chunkTSVAt(2)+`, tsv_version = $5, tsv_config = $6 WHERE id = $1`,
				row.ID, heading, text, bigrams, tsvShape, r.configName())
		}
		n++
	}
	if err := r.conn().SendBatch(ctx, batch).Close(); err != nil {
		return n, mapErr(err)
	}
	return n, nil
}

// isUnspaced says whether r belongs to a script written without spaces.
func isUnspaced(r rune) bool {
	for _, table := range unspaced {
		if unicode.Is(table, r) {
			return true
		}
	}
	return unicode.Is(unspacedMarks, r)
}

// bigrams returns the character bigrams of a run of two or more characters,
// lowercased.
func bigrams(run string) []string {
	rs := []rune(strings.ToLower(run))
	out := make([]string, 0, len(rs)-1)
	for i := 0; i+1 < len(rs); i++ {
		out = append(out, string(rs[i:i+2]))
	}
	return out
}

// bigramVector is the bigram leg of the texts as a tsvector literal: every
// bigram of every unspaced run, each once, at the place of its first
// character in the texts (counted over all of them, one text after another);
// the empty literal when there is none. No dictionary and no parser see it:
// a tsvector literal is lexemes and places, as written.
func bigramVector(texts ...string) string {
	var b strings.Builder
	seen := map[string]bool{}
	base := 0
	for _, text := range texts {
		rs := []rune(text)
		for i := 0; i+1 < len(rs); i++ {
			if !isUnspaced(rs[i]) || !isUnspaced(rs[i+1]) {
				continue
			}
			pair := string([]rune{unicode.ToLower(rs[i]), unicode.ToLower(rs[i+1])})
			if seen[pair] {
				continue
			}
			seen[pair] = true
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteString(tsLiteral(pair))
			b.WriteString(":")
			b.WriteString(strconv.Itoa(base + i + 1))
		}
		base += len(rs)
	}
	return b.String()
}

// tsLiteral quotes a lexeme the way a tsvector or tsquery literal wants it.
func tsLiteral(s string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, "'", `\'`).Replace(s) + "'"
}

// ftsQuery splits the terms of a query for the full-text search. A term made
// only of unspaced-script characters is matched by its bigrams, all of them
// — the term is a phrase to find inside a longer run — and comes back as a
// tsquery fragment. Any other term is a word for the configuration, cut to
// its first five characters under simple when it has six or more: with no
// dictionary to take the endings off, the prefix stands in for them. A
// configuration with a stemmer gets the whole word — stemming a prefix is
// worse than stemming the word. A single unspaced character matches nothing:
// it has no bigram, and alone it is not a word to find.
func ftsQuery(terms []string, cut bool) (words, fragments []string) {
	for _, t := range terms {
		if pureUnspaced(t) {
			bs := bigrams(t)
			if len(bs) == 0 {
				continue
			}
			quoted := make([]string, len(bs))
			for i, b := range bs {
				quoted[i] = "'" + strings.ReplaceAll(b, "'", "''") + "'"
			}
			fragments = append(fragments, strings.Join(quoted, " & "))
			continue
		}
		if cut && utf8.RuneCountInString(t) >= 6 {
			t = string([]rune(t)[:5])
		}
		words = append(words, t)
	}
	return words, fragments
}

// pureUnspaced says whether every character of the term belongs to an
// unspaced script.
func pureUnspaced(term string) bool {
	if term == "" {
		return false
	}
	for _, r := range term {
		if !isUnspaced(r) {
			return false
		}
	}
	return true
}

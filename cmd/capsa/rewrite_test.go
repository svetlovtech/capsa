package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// contentKey is a base64 content key of the bytes of s.
func contentKey(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base64.StdEncoding.EncodeToString(sum[:])
}

// seal010 seals plain the way capsa 0.1.0 did — AES-256-GCM under key, with
// the associated data naming the row — in the fixed form
// `enc1:<key id>:<base64(nonce||ciphertext)>` (AGENTS.md, rule 5). It is
// written here from the standard library on purpose: `capsa decrypt` is
// tested against a producer that shares no code with the store's Open.
func seal010(t *testing.T, key []byte, plain, aad string) string {
	t.Helper()
	block, err := aes.NewCipher(key)
	require.NoError(t, err)
	aead, err := cipher.NewGCM(block)
	require.NoError(t, err)
	nonce := make([]byte, aead.NonceSize())
	_, err = rand.Read(nonce)
	require.NoError(t, err)
	sum := sha256.Sum256(key)
	return "enc1:" + hex.EncodeToString(sum[:4]) + ":" + base64.RawStdEncoding.EncodeToString(aead.Seal(nonce, nonce, []byte(plain), []byte(aad)))
}

// sealDatabaseAs010 seals every content value of the database the way
// `capsa encrypt --yes` left a 0.1.0 database: every column, the empty
// values included, the full-text vector dropped from a sealed chunk. It
// returns how many values it sealed — what `capsa decrypt` must open back.
func sealDatabaseAs010(t *testing.T, pool *pgxpool.Pool, key []byte) int {
	t.Helper()
	ctx := t.Context()
	n := 0
	seal := func(plain, aad string) string {
		n++
		return seal010(t, key, plain, aad)
	}

	rows, err := pool.Query(ctx, `SELECT id, bundle_id::text, path, title, description, frontmatter::text, body, content FROM memory_concepts ORDER BY id`)
	require.NoError(t, err)
	concepts, err := pgx.CollectRows(rows, pgx.RowToStructByName[struct {
		ID          int64  `db:"id"`
		BundleID    string `db:"bundle_id"`
		Path        string `db:"path"`
		Title       string `db:"title"`
		Description string `db:"description"`
		Frontmatter string `db:"frontmatter"`
		Body        string `db:"body"`
		Content     string `db:"content"`
	}])
	require.NoError(t, err)
	for _, c := range concepts {
		aad := func(col string) string { return fmt.Sprintf("memory:concept:%s:%s:%s", c.BundleID, c.Path, col) }
		frontmatter, err := json.Marshal(seal(c.Frontmatter, aad("frontmatter")))
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `UPDATE memory_concepts SET title = $2, description = $3, frontmatter = $4::jsonb, body = $5, content = $6 WHERE id = $1`,
			c.ID, seal(c.Title, aad("title")), seal(c.Description, aad("description")), string(frontmatter), seal(c.Body, aad("body")), seal(c.Content, aad("content")))
		require.NoError(t, err)
	}

	rows, err = pool.Query(ctx, `SELECT concept_id, version, content FROM memory_concept_versions ORDER BY concept_id, version`)
	require.NoError(t, err)
	versions, err := pgx.CollectRows(rows, pgx.RowToStructByName[struct {
		ConceptID int64  `db:"concept_id"`
		Version   int    `db:"version"`
		Content   string `db:"content"`
	}])
	require.NoError(t, err)
	for _, v := range versions {
		aad := fmt.Sprintf("memory:version:%d:%d:content", v.ConceptID, v.Version)
		_, err = pool.Exec(ctx, `UPDATE memory_concept_versions SET content = $3 WHERE concept_id = $1 AND version = $2`, v.ConceptID, v.Version, seal(v.Content, aad))
		require.NoError(t, err)
	}

	rows, err = pool.Query(ctx, `SELECT concept_id, ord, heading, text FROM memory_chunks ORDER BY concept_id, ord`)
	require.NoError(t, err)
	chunks, err := pgx.CollectRows(rows, pgx.RowToStructByName[struct {
		ConceptID int64  `db:"concept_id"`
		Ord       int    `db:"ord"`
		Heading   string `db:"heading"`
		Text      string `db:"text"`
	}])
	require.NoError(t, err)
	for _, k := range chunks {
		heading := seal(k.Heading, fmt.Sprintf("memory:chunk:%d:%d:heading", k.ConceptID, k.Ord))
		text := seal(k.Text, fmt.Sprintf("memory:chunk:%d:%d:text", k.ConceptID, k.Ord))
		_, err = pool.Exec(ctx, `UPDATE memory_chunks SET heading = $3, text = $4, tsv = NULL, tsv_version = 0, tsv_config = NULL
			WHERE concept_id = $1 AND ord = $2`, k.ConceptID, k.Ord, heading, text)
		require.NoError(t, err)
	}

	rows, err = pool.Query(ctx, `SELECT id, bundle_id::text, content FROM memory_episodes ORDER BY id`)
	require.NoError(t, err)
	episodes, err := pgx.CollectRows(rows, pgx.RowToStructByName[struct {
		ID       int64  `db:"id"`
		BundleID string `db:"bundle_id"`
		Content  string `db:"content"`
	}])
	require.NoError(t, err)
	for _, e := range episodes {
		_, err = pool.Exec(ctx, `UPDATE memory_episodes SET content = $2 WHERE id = $1`, e.ID, seal(e.Content, "memory:episode:"+e.BundleID+":"))
		require.NoError(t, err)
	}

	rows, err = pool.Query(ctx, `SELECT id, query FROM memory_query_log ORDER BY id`)
	require.NoError(t, err)
	queries, err := pgx.CollectRows(rows, pgx.RowToStructByName[struct {
		ID    int64  `db:"id"`
		Query string `db:"query"`
	}])
	require.NoError(t, err)
	for _, q := range queries {
		_, err = pool.Exec(ctx, `UPDATE memory_query_log SET query = $2 WHERE id = $1`, q.ID, seal(q.Query, "memory:query_log:"))
		require.NoError(t, err)
	}

	rows, err = pool.Query(ctx, `SELECT id, concept_id, path, content FROM memory_skill_files ORDER BY id`)
	require.NoError(t, err)
	files, err := pgx.CollectRows(rows, pgx.RowToStructByName[struct {
		ID        int64  `db:"id"`
		ConceptID int64  `db:"concept_id"`
		Path      string `db:"path"`
		Content   string `db:"content"`
	}])
	require.NoError(t, err)
	for _, f := range files {
		_, err = pool.Exec(ctx, `UPDATE memory_skill_files SET content = $2 WHERE id = $1`, f.ID, seal(f.Content, fmt.Sprintf("memory:skill_file:%d:%s:content", f.ConceptID, f.Path)))
		require.NoError(t, err)
	}
	return n
}

// sealedLeft counts the values that still carry the sealed prefix in the
// content columns — a value per column, as the command counts — read from
// the database and not from any list of the code: zero is a database
// `capsa decrypt` has opened whole.
func sealedLeft(t *testing.T, pool *pgxpool.Pool) int64 {
	t.Helper()
	var n int64
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT
		(SELECT count(*) FROM memory_concepts WHERE title LIKE 'enc1:%')
		+ (SELECT count(*) FROM memory_concepts WHERE description LIKE 'enc1:%')
		+ (SELECT count(*) FROM memory_concepts WHERE frontmatter::text LIKE '"enc1:%')
		+ (SELECT count(*) FROM memory_concepts WHERE body LIKE 'enc1:%')
		+ (SELECT count(*) FROM memory_concepts WHERE content LIKE 'enc1:%')
		+ (SELECT count(*) FROM memory_concept_versions WHERE content LIKE 'enc1:%')
		+ (SELECT count(*) FROM memory_chunks WHERE heading LIKE 'enc1:%')
		+ (SELECT count(*) FROM memory_chunks WHERE text LIKE 'enc1:%')
		+ (SELECT count(*) FROM memory_episodes WHERE content LIKE 'enc1:%')
		+ (SELECT count(*) FROM memory_query_log WHERE query LIKE 'enc1:%')
		+ (SELECT count(*) FROM memory_skill_files WHERE content LIKE 'enc1:%')`).Scan(&n))
	return n
}

// A database that capsa 0.1.0 sealed comes back through `capsa decrypt`:
// nothing is touched without the key, a wrong key is refused before a row,
// without --yes the command only counts and exits 1, and --yes opens every
// value and rebuilds the full-text vector. Then the key has to go: every
// other command refuses while it is set.
func TestDecryptCommand(t *testing.T) {
	clearSettings(t)
	smoke := smokeBundle(t)
	dsn := scratch(t)
	code, out := runArgs(t, "import", "--dir", smoke, "--slug", "smoke", "--index=false")
	require.Equal(t, exitOK, code, out.stderr)
	pool, err := pgxpool.New(t.Context(), dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	var body string
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT content FROM memory_concepts WHERE path = $1 ORDER BY version DESC LIMIT 1`, "concepts/harbor-lighthouse").Scan(&body))
	require.NotEmpty(t, body)

	// Plaintext rows, no key: nothing to do.
	code, out = runArgs(t, "decrypt", "--dry-run")
	require.Equal(t, exitOK, code, out.stderr)
	got := mustJSON(t, out)
	assert.Equal(t, true, got["dry_run"])
	assert.Equal(t, "decrypt", got["operation"])
	assert.EqualValues(t, 0, got["values_to_change"])
	assert.EqualValues(t, 0, got["sealed_values"])
	assert.Greater(t, got["plaintext_values"], float64(0))
	code, out = runArgs(t, "decrypt", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 0, mustJSON(t, out)["values_changed"], "nothing is sealed: nothing to open")

	// What 0.1.0 left.
	key := contentKey("the key that sealed it")
	raw, err := base64.StdEncoding.DecodeString(key)
	require.NoError(t, err)
	sealed := sealDatabaseAs010(t, pool, raw)
	require.Positive(t, sealed)
	assert.EqualValues(t, sealed, sealedLeft(t, pool))
	var tsvNull bool
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT tsv IS NULL FROM memory_chunks LIMIT 1`).Scan(&tsvNull))
	require.True(t, tsvNull, "a sealed chunk had no full-text vector")

	// Without the key: refused with the way out, and nothing is touched.
	code, out = runArgs(t, "decrypt", "--yes")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "decrypt refused:")
	assert.Contains(t, out.stderr, fmt.Sprintf("%d content values are sealed", sealed))
	assert.Contains(t, out.stderr, "capsa 0.2.0 and later store plaintext only")
	assert.Contains(t, out.stderr, "`capsa decrypt --yes`")
	assert.Contains(t, out.stderr, "CAPSA_CONTENT_KEY")
	assert.Empty(t, out.stdout)
	assert.EqualValues(t, sealed, sealedLeft(t, pool))

	// Another key: refused before a row, by the proof.
	t.Setenv("CAPSA_CONTENT_KEY", contentKey("another key"))
	code, out = runArgs(t, "decrypt", "--yes")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "decrypt refused:")
	assert.Contains(t, out.stderr, "does not open the stored content")
	assert.Empty(t, out.stdout)
	assert.EqualValues(t, sealed, sealedLeft(t, pool), "the refused run changed nothing")

	// A key that is not one: refused as such.
	t.Setenv("CAPSA_CONTENT_KEY", "not base64!!")
	code, out = runArgs(t, "decrypt", "--yes")
	assert.Equal(t, exitFail, code)
	assert.Contains(t, out.stderr, "CAPSA_CONTENT_KEY")
	assert.Contains(t, out.stderr, "not base64")
	assert.EqualValues(t, sealed, sealedLeft(t, pool))

	// The key: --dry-run counts, and without --yes the command counts and
	// exits 1 — a script must notice that nothing was written.
	t.Setenv("CAPSA_CONTENT_KEY", key)
	code, out = runArgs(t, "decrypt", "--dry-run")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["dry_run"])
	assert.EqualValues(t, sealed, got["values_to_change"])
	assert.EqualValues(t, sealed, got["sealed_values"])
	assert.EqualValues(t, 0, got["plaintext_values"])
	assert.Contains(t, got["note"], "rerun with --yes to "+decryptVerb)
	code, out = runArgs(t, "decrypt")
	assert.Equal(t, exitFail, code, "asked for a rewrite without --yes")
	assert.Equal(t, true, mustJSON(t, out)["dry_run"], "the count is still printed")
	assert.Contains(t, out.stderr, "decrypt changed nothing: rerun with --yes to "+decryptVerb)
	assert.EqualValues(t, sealed, sealedLeft(t, pool), "nothing was written")

	// --yes: every value opened, the full-text vector rebuilt, and the
	// answer says what is left to do.
	code, out = runArgs(t, "decrypt", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, "decrypt", got["operation"])
	assert.EqualValues(t, sealed, got["values_changed"], "one change per sealed value")
	assert.Contains(t, got["next"], "remove CAPSA_CONTENT_KEY and CAPSA_CONTENT_KEY_FILE")
	assert.Contains(t, got["next"], "every other command refuses while a key is set")
	assert.NotContains(t, out.stdout, key, "the key never reaches an output")
	assert.Zero(t, sealedLeft(t, pool), "no content column holds a sealed value")
	var opened string
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT content FROM memory_concepts WHERE path = $1`, "concepts/harbor-lighthouse").Scan(&opened))
	assert.Equal(t, body, opened, "byte for byte what was sealed")
	var withoutVector int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM memory_chunks WHERE tsv IS NULL`).Scan(&withoutVector))
	assert.Zero(t, withoutVector, "every chunk has its full-text vector again")
	assertShape(t, pool)
	code, out = runArgs(t, "decrypt", "--dry-run")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 0, mustJSON(t, out)["values_to_change"], "re-running finds nothing left")

	// While the key is set, every other command refuses and names the way
	// out — and decrypt, the one that reads it, still runs.
	for _, args := range [][]string{
		{"stats"}, {"doctor"}, {"config", "show"}, {"config", "check"}, {"token", "create", "--name", "x", "--scopes", "read"},
		{"lint", "--slug", "smoke"}, {"export", "--slug", "smoke", "--dir", filepath.Join(t.TempDir(), "export")},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			code, out := runArgs(t, args...)
			assert.Equal(t, exitFail, code)
			assert.Empty(t, out.stdout, "nothing is written")
			assert.Contains(t, out.stderr, "CAPSA_CONTENT_KEY is set")
			assert.Contains(t, out.stderr, "`capsa decrypt --yes`")
			assert.Contains(t, out.stderr, "remove CAPSA_CONTENT_KEY and CAPSA_CONTENT_KEY_FILE")
		})
	}
	code, out = runArgs(t, "decrypt", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, 0, mustJSON(t, out)["values_changed"])

	// The key gone: the commands run, and the check finds no sealed value.
	t.Setenv("CAPSA_CONTENT_KEY", "")
	code, out = runArgs(t, "config", "check")
	require.Equal(t, exitOK, code, out.stderr)
	got = mustJSON(t, out)
	assert.Equal(t, true, got["ok"])
	assert.Equal(t, "plaintext", got["content"])
	assert.EqualValues(t, 0, got["sealed_values"])
	_, hasKey := got["key"]
	assert.False(t, hasKey, "a content key is no longer a setting the check reports")
	_, hasKey = got["content_key_configured"]
	assert.False(t, hasKey)
	code, out = runArgs(t, "export", "--slug", "smoke", "--dir", filepath.Join(t.TempDir(), "export"))
	require.Equal(t, exitOK, code, out.stderr)

	// A sealed database the check names without a key: the server would
	// refuse to start on it, and the check says the way out.
	sealed = sealDatabaseAs010(t, pool, raw)
	t.Setenv("CAPSA_CONTENT_KEY", "")
	code, out = runArgs(t, "config", "check")
	assert.Equal(t, exitFail, code)
	got = mustJSON(t, out)
	assert.Equal(t, false, got["ok"])
	assert.Equal(t, "sealed", got["content"])
	assert.EqualValues(t, sealed, got["sealed_values"])
	assert.Contains(t, got["error"], "`capsa decrypt --yes`")
	assert.Contains(t, got["error"], "CAPSA_CONTENT_KEY")
	t.Setenv("CAPSA_CONTENT_KEY", key)
	code, out = runArgs(t, "decrypt", "--yes")
	require.Equal(t, exitOK, code, out.stderr)
	assert.EqualValues(t, sealed, mustJSON(t, out)["values_changed"])
	assert.Zero(t, sealedLeft(t, pool))
}

// assertShape says every stored full-text vector is in the current shape:
// what `capsa decrypt` rebuilt is what a write would have stored.
func assertShape(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	var due int
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT count(*) FROM memory_chunks WHERE tsv_version <> 1 OR tsv_config IS DISTINCT FROM 'simple'`).Scan(&due))
	assert.Zero(t, due, "no chunk is due for a rebuild")
}

// The key comes from the variable, or from the file when
// CAPSA_CONTENT_KEY_FILE is set — the file wins, must be private and must
// not be empty; a placeholder key is refused. These are the last reader of
// the key in the binary.
func TestReadContentKey(t *testing.T) {
	clearSettings(t)
	key := contentKey("the key")
	other := contentKey("the other key")
	raw, err := base64.StdEncoding.DecodeString(key)
	require.NoError(t, err)

	got, err := readContentKey()
	require.NoError(t, err)
	assert.Empty(t, got, "no key is \"\"")
	assert.False(t, contentKeyConfigured())
	box, err := contentKeyBox()
	require.NoError(t, err)
	assert.Nil(t, box, "and no box")

	t.Setenv("CAPSA_CONTENT_KEY", " "+key+"\n")
	got, err = readContentKey()
	require.NoError(t, err)
	assert.Equal(t, key, got, "trimmed")
	assert.True(t, contentKeyConfigured())
	box, err = contentKeyBox()
	require.NoError(t, err)
	require.NotNil(t, box)
	assert.Len(t, box.KeyID(), 8, "the fingerprint is 8 hex characters")

	file := filepath.Join(t.TempDir(), "content.key")
	require.NoError(t, os.WriteFile(file, []byte(other+"\n"), 0o600))
	t.Setenv("CAPSA_CONTENT_KEY_FILE", file)
	got, err = readContentKey()
	require.NoError(t, err)
	assert.Equal(t, other, got, "the file wins over the variable")

	require.NoError(t, os.WriteFile(file, []byte(other), 0o600))
	require.NoError(t, os.Chmod(file, 0o644)) // WriteFile keeps the mode of an existing file
	_, err = readContentKey()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "chmod 600")
	_, err = contentKeyBox()
	require.Error(t, err, "the box is not built from a file anyone can read")

	t.Setenv("CAPSA_CONTENT_KEY_FILE", filepath.Join(t.TempDir(), "missing.key"))
	_, err = readContentKey()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CAPSA_CONTENT_KEY_FILE")
	t.Setenv("CAPSA_CONTENT_KEY_FILE", t.TempDir()) // a directory: not a key file
	_, err = readContentKey()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "CAPSA_CONTENT_KEY_FILE")

	t.Setenv("CAPSA_CONTENT_KEY_FILE", file)
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	require.NoError(t, os.Chmod(file, 0o600))
	_, err = readContentKey()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "is empty")

	t.Setenv("CAPSA_CONTENT_KEY", base64.StdEncoding.EncodeToString([]byte{7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7, 7}))
	t.Setenv("CAPSA_CONTENT_KEY_FILE", "")
	_, err = contentKeyBox()
	require.Error(t, err, "a repeated byte is a placeholder, not a key")
	assert.Contains(t, err.Error(), "repeated byte")

	// The key of the file is taken as spelled (any base64 alphabet).
	t.Setenv("CAPSA_CONTENT_KEY_FILE", file)
	require.NoError(t, os.WriteFile(file, []byte(base64.RawURLEncoding.EncodeToString(raw)+"  \n"), 0o600))
	require.NoError(t, os.Chmod(file, 0o600))
	box, err = contentKeyBox()
	require.NoError(t, err)
	require.NotNil(t, box)
	// It is the key it says: it opens what the same bytes sealed.
	sealed := seal010(t, raw, "secret", "memory:query_log:")
	plain, err := box.Open(sealed, "memory:query_log:")
	require.NoError(t, err)
	assert.Equal(t, "secret", plain)
}

// A command that reads no configuration is untouched by a key: `capsa
// version` needs no database and no settings.
func TestVersionIgnoresTheContentKey(t *testing.T) {
	clearSettings(t)
	t.Setenv("CAPSA_CONTENT_KEY", contentKey("a key"))
	code, out := runArgs(t, "version")
	require.Equal(t, exitOK, code, out.stderr)
	assert.Equal(t, version, strings.TrimSpace(out.stdout))
}

// keygen and encrypt are gone: the commands of 0.1.0 that sealed.
func TestSealingCommandsAreGone(t *testing.T) {
	clearSettings(t)
	scratch(t)
	for _, name := range []string{"keygen", "encrypt"} {
		code, out := runArgs(t, name)
		assert.Equal(t, exitUsage, code, name)
		assert.Contains(t, out.stderr, "unknown command", name)
	}
	code, out := runArgs(t, "help")
	require.Equal(t, exitOK, code, out.stderr)
	assert.NotContains(t, out.stdout, "keygen")
	assert.NotContains(t, out.stdout, "encrypt")
	assert.Contains(t, out.stdout, "decrypt")
	assert.Contains(t, out.stdout, "It stores plaintext")
}

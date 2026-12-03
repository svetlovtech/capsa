-- The full-text vector names no language. From now on its three legs — the
-- heading (A), the text (B) and the text with its identifier separators split
-- (C) — are built with one text-search configuration for every script:
-- `simple`, the one PostgreSQL ships without a dictionary, unless the
-- installation names another (CAPSA_FTS_CONFIG). A fourth leg (D), written by
-- the store only, holds the character bigrams of every run written without
-- spaces — decided by Unicode script ranges, never by a language — because in
-- such scripts the parser sees a whole clause as one token and a word inside
-- it could not be found at all. Until this migration the text leg was built
-- with a configuration chosen for one language, which cut every word of every
-- other language by that language's rules.
--
-- Plaintext rows only: a sealed row holds ciphertext and a NULL tsv, and
-- nothing sealed is indexed in any leg. The bigram leg cannot be built here
-- (it is the store's, in Go), so the rows this leaves are completed by the
-- backfill at the server's start and by `capsa index`. To let that backfill
-- know what each row holds, the shape is recorded per row from now on:
-- `tsv_config` is the configuration the three legs were built with, and
-- `tsv_version` the shape of the legs (1: with the bigram leg; 0: without).

ALTER TABLE memory_chunks
	ADD COLUMN tsv_version smallint NOT NULL DEFAULT 0,
	ADD COLUMN tsv_config text;
COMMENT ON COLUMN memory_chunks.tsv_version IS
	'The shape of the stored full-text vector: 1 is the three legs and the bigram leg (D); a row of an older shape is rebuilt by the backfill';
COMMENT ON COLUMN memory_chunks.tsv_config IS
	'The text-search configuration the three legs of tsv were built with; NULL: not recorded';

UPDATE memory_chunks SET
	tsv = setweight(to_tsvector('simple', coalesce(heading, '')), 'A') ||
	     setweight(to_tsvector('simple', text), 'B') ||
	     setweight(to_tsvector('simple', regexp_replace(text, '[_.\-/]+', ' ', 'g')), 'C'),
	tsv_config = 'simple'
WHERE tsv IS NOT NULL;

REINDEX INDEX memory_chunks_tsv_idx;

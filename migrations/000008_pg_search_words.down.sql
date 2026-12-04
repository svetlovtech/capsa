-- Back to what 000006 left: the tsvector column the store writes, the record
-- of its shape and the GIN index. Every row is built here as 000006 built
-- it — the three legs under simple, no bigram leg, version 0 — and the
-- previous binary's backfill completes it at its start. A row capsa 0.1.0
-- sealed (its text is `enc1:…`) keeps no vector, as it did then.
ALTER TABLE memory_chunks
	ADD COLUMN tsv tsvector,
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
WHERE left(text, 5) <> 'enc1:';

CREATE INDEX memory_chunks_tsv_idx ON memory_chunks USING gin (tsv);

-- The ParadeDB index (000008 up) is left as it is: the previous binary does
-- not know it, and its own start takes nothing away.

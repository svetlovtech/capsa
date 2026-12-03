-- Back to what 000002 wrote: the three legs as its expression built them,
-- for plaintext rows only (the bigram leg goes with them, since the vector is
-- rebuilt whole), and no record of a shape.
UPDATE memory_chunks SET tsv =
	setweight(to_tsvector('simple', coalesce(heading, '')), 'A') ||
	setweight(to_tsvector('russian', text), 'B') ||
	setweight(to_tsvector('simple', regexp_replace(text, '[_.\-/]+', ' ', 'g')), 'C')
WHERE tsv IS NOT NULL;
REINDEX INDEX memory_chunks_tsv_idx;

ALTER TABLE memory_chunks
	DROP COLUMN tsv_config,
	DROP COLUMN tsv_version;

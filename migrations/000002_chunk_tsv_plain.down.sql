-- Restore the generated column. Sealed rows (enc1: text) would get a tsv of
-- ciphertext: run `service decrypt` before rolling back.
ALTER TABLE memory_chunks DROP COLUMN tsv;
ALTER TABLE memory_chunks ADD COLUMN tsv tsvector GENERATED ALWAYS AS (
	setweight(to_tsvector('simple', coalesce(heading, '')), 'A') ||
	setweight(to_tsvector('russian', text), 'B') ||
	setweight(to_tsvector('simple', regexp_replace(text, '[_.\-/]+', ' ', 'g')), 'C')
) STORED;

CREATE INDEX memory_chunks_tsv_idx ON memory_chunks USING gin (tsv);

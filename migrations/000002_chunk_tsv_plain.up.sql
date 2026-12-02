-- Content sealing (issue #1508, follow-up): memory_chunks.tsv was GENERATED
-- from the chunk text, so it could only exist over plaintext — and it stored
-- the words of every chunk as lexemes, which is content. The store now writes
-- tsv itself: from the plaintext before sealing, or NULL when content is
-- sealed, in which case the full-text search is off and answers come from the
-- vector index only.
--
-- At migration time every row is still plaintext (rows are sealed afterwards
-- with `service encrypt`), so the backfill below rebuilds each tsv from its
-- text exactly as the generated column did.

ALTER TABLE memory_chunks DROP COLUMN tsv;
ALTER TABLE memory_chunks ADD COLUMN tsv tsvector;

UPDATE memory_chunks SET tsv =
	setweight(to_tsvector('simple', coalesce(heading, '')), 'A') ||
	setweight(to_tsvector('russian', text), 'B') ||
	setweight(to_tsvector('simple', regexp_replace(text, '[_.\-/]+', ' ', 'g')), 'C');

CREATE INDEX memory_chunks_tsv_idx ON memory_chunks USING gin (tsv);

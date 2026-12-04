-- Word search is BM25 through pg_search (ParadeDB), an extension beside
-- pgvector (journal 023). The tsvector the store built is gone: its three
-- legs under one text-search configuration, its leg of character bigrams, the
-- record of its shape (tsv_config, tsv_version) and its GIN index.
--
-- What replaces it is not in this ledger: the ParadeDB index over
-- (id, concept_id, heading, text) is built by the binary at every start
-- (database.ensureSearchIndex), because CREATE INDEX CONCURRENTLY cannot run
-- in the transaction a migration file is, and a build that blocks no write is
-- the point. A search by words needs that index: without it the operator is
-- an error, not a scan.
--
-- Every row is plaintext here. A database capsa 0.1.0 sealed is opened by
-- `capsa decrypt` under this schema too: this runs first, the index is built
-- over the ciphertext as it finds it, and the decrypt's rewrite of a chunk
-- puts its words into the index with the text.

DROP INDEX memory_chunks_tsv_idx;

ALTER TABLE memory_chunks
	DROP COLUMN tsv,
	DROP COLUMN tsv_config,
	DROP COLUMN tsv_version;

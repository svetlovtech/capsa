-- The similar-words fallback of the search: when the word search answers no row, the chunks nearest to the query by
-- trigram similarity answer, and the answer says so. The column is the normalised one alone (CAPSA_FTS_NORM): with the
-- setting off the fallback answers nothing, and no second index is built over a chunk's text.

-- pg_trgm is PostgreSQL's own. A database that has it not gets it here: a role that may create in the database —
-- the owner of one capsa init makes — installs it, and a database whose administrator keeps the extensions to
-- themselves gets it from them before the upgrade, as pg_textsearch. Without it the index below is refused, and
-- the start stops on its message.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

-- Built at the upgrade, in the ledger's transaction. A plain CREATE INDEX holds the writes of the table for its
-- duration, and a read of the old index goes on: on the corpus of the benchmark (5,758 chunks) the build took
-- 1.77 s (2026-12-12, docs/benchmark.md). The search uses it through the <% operator, the nearest extent of a chunk
-- to the query; an order by a similarity computed on every row is not the index's and is not asked.
CREATE INDEX chunks_by_trgm ON chunks USING gin (text_norm gin_trgm_ops);

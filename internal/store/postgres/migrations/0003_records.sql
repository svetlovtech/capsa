-- The installation's own records: the audit log and its reads, the query log, the usage and the tokens.
-- The ledger applies a file whatever number was applied last, so a file here changes a table of an earlier one.

-- The pulse's walk of the feed over a window of time: the rows at or since a time, newest first. The seek by
-- a time reads the primary key and never this index.
CREATE INDEX audit_log_by_at ON audit_log (at, seq);

-- The query log's pages by time: the prune's, the oldest rows first; the pulse's walk, the newest.
CREATE INDEX query_log_by_at ON query_log (at, id);

-- The tokens are listed newest first: by their creation and by their id where two share an instant.
ALTER TABLE tokens ALTER COLUMN created_at TYPE timestamptz(6);
CREATE INDEX tokens_newest_first ON tokens (created_at DESC, id DESC);

-- The two unique indexes carry the names the graph gave them: a refused create answers the index by its name, and
-- the store tells a taken name from a taken hash by it.
DROP INDEX tokens_by_name;
DROP INDEX tokens_by_hash;
CREATE UNIQUE INDEX "token.name" ON tokens (name);
CREATE UNIQUE INDEX "token.hash" ON tokens (hash);

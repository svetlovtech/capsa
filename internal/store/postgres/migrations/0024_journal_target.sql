-- A call that reads one concept keeps the key it named: memory_get over MCP, and the GET of one concept's file
-- on either door of the API — the slug, a slash and the path, as the query log's hit keys spell a concept's key.
-- Every other call's is NULL: a search is the query log's, a write is the change feed's. An identifier alone,
-- never an argument's free text: the slug is a slug and the path is one a concept may have, or the column stays
-- empty. A concept that is not stored keeps its key — the row's status says the answer. The retention deletes it
-- with its row, and no page filters or orders by it.
ALTER TABLE journal ADD COLUMN target text COLLATE "C";
COMMENT ON TABLE journal IS 'One row a call of an MCP tool or of a route of /api/v1 or /api/admin: the token''s id and name, the tool''s name or the method and the route''s pattern, the slug the call names, the key of the one concept a call reads, the outcome and the wall time. Identifiers alone: never a query, a body, a token''s value or a password, and never an argument''s text; a concept''s key stands in target alone, where a call reads that one concept. The worker deletes the rows older than CAPSA_JOURNAL_RETENTION_DAYS.';
COMMENT ON COLUMN journal.target IS 'The key of the concept a call named — slug/path — for a tool or a route that reads one concept: memory_get, and the GET of one concept''s file on either door. NULL for every other call. An identifier, never an argument''s free text: kept only when the slug is a slug and the path is one a concept may have.';

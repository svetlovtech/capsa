-- A read of several documents — memory_get with paths or sections — keeps every key its answer holds: targets,
-- in the order the documents were answered, and target the first of them, so that a reader of target alone finds
-- what it found before this file. Each is an identifier, as target is: never an argument's text. A row written
-- before this file keeps its one key in target alone; a page answers such a row one target. No page filters or
-- orders by the column, and the retention deletes it with its row.
ALTER TABLE journal ADD COLUMN targets text[] COLLATE "C" NOT NULL DEFAULT '{}';

COMMENT ON TABLE journal IS 'One row a call of an MCP tool or of a route of /api/v1 or /api/admin: the token''s id and name, the tool''s name or the method and the route''s pattern, the slug the call names, the key of the concept a call reads, every key a read of several documents answers, the outcome and the wall time. Identifiers alone: never a query, a body, a token''s value or a password, and never an argument''s text; a concept''s key stands in target and in targets, where a call reads a concept. The worker deletes the rows older than CAPSA_JOURNAL_RETENTION_DAYS.';
COMMENT ON COLUMN journal.target IS 'The key of the concept a call named — slug/path — for a tool or a route that reads a concept: memory_get, and the GET of one concept''s file on either door. For a read of several documents, the first key it answered. NULL for every other call. An identifier, never an argument''s free text: kept only when the slug is a slug and the path is one a concept may have.';
COMMENT ON COLUMN journal.targets IS 'Every key of the concepts a read answered — slug/path each, in the order the documents were answered, the first of them target: one for a read of one document, each for a read of several. Empty for every other call. A row with a target and none here — one written before this column, or by the HTTP door, which reads one concept per route — answers one target on a page.';

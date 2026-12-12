-- The journal: one row a call — every call of an MCP tool and every call of a route of /api/v1 or /api/admin —
-- with identifiers alone: the token's id and name, the tool's name or the method and the route's pattern, the
-- slug a call names, the outcome and the wall time. A row is written outside the call's own transaction and is
-- no audit row: it grows no counter and is in no change feed. The worker deletes the rows older than the retention.
-- Its number is an identity's: a row that could not be written leaves a gap, and nothing reads the journal by
-- what its numbers skip.
CREATE TABLE journal (
    seq      bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at       timestamptz(3) NOT NULL,
    token_id text        COLLATE "C" NOT NULL,
    actor    text        COLLATE "C" NOT NULL,
    kind     text        COLLATE "C" NOT NULL,
    name     text        COLLATE "C" NOT NULL,
    bundle   text        COLLATE "C",
    status   text        COLLATE "C" NOT NULL,
    ms       integer     NOT NULL,
    CONSTRAINT journal_kind_check CHECK (kind IN ('tool', 'api'))
);
COMMENT ON TABLE journal IS 'One row a call of an MCP tool or of a route of /api/v1 or /api/admin: the token''s id and name, the tool''s name or the method and the route''s pattern, the slug the call names, the outcome and the wall time. Identifiers alone: never an argument, a query, a body, a concept''s path, a token''s value or a password. The worker deletes the rows older than CAPSA_JOURNAL_RETENTION_DAYS.';
COMMENT ON COLUMN journal.actor IS 'The token''s name as the audit log carries it: admin:<name> or api:<name> on the API, user:<login> for a session, the name alone over MCP.';
COMMENT ON COLUMN journal.kind IS 'tool: a call of an MCP tool. api: a call of a route of /api/v1 or /api/admin.';
COMMENT ON COLUMN journal.name IS 'A tool''s name; on the API the method and the route''s pattern as the table of routes names it, a space between — never the raw path.';
COMMENT ON COLUMN journal.status IS 'A tool: answered, is_error or refused. A route: the three digits of its status.';
-- The retention's pass walks the oldest rows.
CREATE INDEX journal_by_at ON journal (at);
-- The calls of one token, the newest first.
CREATE INDEX journal_of_token ON journal (token_id, at);
-- The calls that name one bundle.
CREATE INDEX journal_of_bundle ON journal (bundle, at);

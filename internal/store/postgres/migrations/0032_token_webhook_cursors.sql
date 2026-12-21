-- A token's webhook, a cursor a log. The columns of tokens (0027) hold the delivery's cursor and its per-change state
-- for the home's feed. With CAPSA_DATABASE_PER_BASE=on the audit log of a base lives in the database of its own, and
-- the delivery reads every base the token may read: the log of each keeps its cursor and its state in a row of its own,
-- in the home — where the tokens stand. A row is made by the worker's pass at a base's first turn, and no row is a
-- cursor not yet placed at the head of that base's feed. The home's feed is never a row: its columns stay on the token.
-- A base's backoff is its own: one base failing holds no other, and each is posted in the order of its own feed.
CREATE TABLE token_webhook_cursors (
    token_id        text COLLATE "C" NOT NULL,
    database        text COLLATE "C" NOT NULL,
    cursor          bigint,
    attempts        integer      NOT NULL DEFAULT 0,
    next_attempt_at timestamptz(3),
    last_status     integer,
    failing_since   timestamptz(3),
    given_up        bigint       NOT NULL DEFAULT 0,
    PRIMARY KEY (token_id, database)
);

COMMENT ON TABLE token_webhook_cursors IS 'The delivery''s cursor and per-change state of a token''s webhook on the log of a base that lives in a database of its own: a row a token and a database. The home''s feed is never a row — its state is the token''s own columns.';
COMMENT ON COLUMN token_webhook_cursors.token_id IS 'The token whose webhook the cursor belongs to. A token cleared of its webhook has no rows.';
COMMENT ON COLUMN token_webhook_cursors.database IS 'The database of the base whose log the cursor reads, as the registry names it.';
COMMENT ON COLUMN token_webhook_cursors.cursor IS 'The number of the last change of that log delivered or given up. NULL: the webhook waits for its first pass on that log to be placed at the head of the feed.';
COMMENT ON COLUMN token_webhook_cursors.attempts IS 'The attempts made of the change at the cursor: at most five, and the fifth gives the change up.';
COMMENT ON COLUMN token_webhook_cursors.next_attempt_at IS 'When the next attempt of the change at the cursor is due; NULL when none waits or the change was given up.';
COMMENT ON COLUMN token_webhook_cursors.last_status IS 'The status the receiver last answered on that log, or 0 when it answered none; NULL before the first post.';
COMMENT ON COLUMN token_webhook_cursors.failing_since IS 'When the delivery on that log began to fail; cleared by a change delivered. NULL while it does not fail.';
COMMENT ON COLUMN token_webhook_cursors.given_up IS 'How many changes of that log were given up, five attempts each. A set of the webhook starts the delivery over and keeps the count, as the token''s column does.';

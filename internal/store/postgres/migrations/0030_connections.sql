-- A connection's cursor and its pass: the tables stand since 0028_assets.sql, and this file gives the pass what
-- it asks by. cursor_at is when the cursor last moved — the age of what the last pass saw, answered where the
-- row is; NULL until a pass kept a cursor. The partial index serves the page of the connections due: active, and
-- the next pass at or before now.
ALTER TABLE connections
    ADD COLUMN cursor_at timestamptz(3);

COMMENT ON COLUMN connections.cursor_at IS 'When the cursor last moved: the age of what the last pass saw. NULL until the first pass kept a cursor.';

CREATE INDEX connections_due ON connections (next_pass_at, id) WHERE state = 'active';

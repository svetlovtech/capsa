-- A token's webhook: the address a change is posted to, the secret the post is signed with, and the delivery's
-- state. A token made before this file has none: every column is NULL or its default, and nothing is backfilled.
-- The address and the secret are the token's own — minted beside the token, never a server's — and no answer but
-- the one at the making and the one at a change carries the secret; the store decodes it and no view serializes it.
-- The cursor is the last change delivered or given up; NULL is a webhook not yet placed at the head of the feed,
-- which the worker's first pass does. The delivery's columns are the worker's pass's alone to write: no request of
-- a write reads or writes them, so a write never waits for a post.
ALTER TABLE tokens
    ADD COLUMN webhook_url             text COLLATE "C",
    ADD COLUMN webhook_secret          text COLLATE "C",
    ADD COLUMN webhook_cursor          bigint,
    ADD COLUMN webhook_attempts        integer      NOT NULL DEFAULT 0,
    ADD COLUMN webhook_next_attempt_at timestamptz(3),
    ADD COLUMN webhook_last_status     integer,
    ADD COLUMN webhook_failing_since   timestamptz(3),
    ADD COLUMN webhook_given_up        bigint       NOT NULL DEFAULT 0;

COMMENT ON COLUMN tokens.webhook_url IS 'The address a change the token may read is posted to: https, a public host, 443 or no port. NULL: the token names no webhook.';
COMMENT ON COLUMN tokens.webhook_secret IS 'The secret the post is signed with (HMAC-SHA256), the token''s own, shown once and never in an answer again. Stands beside the address, cleared with it.';
COMMENT ON COLUMN tokens.webhook_cursor IS 'The number of the last change delivered or given up. NULL: the webhook waits for its first pass to be placed at the head of the feed.';
COMMENT ON COLUMN tokens.webhook_attempts IS 'The attempts made of the change at the cursor: at most five, and the fifth gives the change up.';
COMMENT ON COLUMN tokens.webhook_next_attempt_at IS 'When the next attempt of the change at the cursor is due; NULL when none waits or the change was given up.';
COMMENT ON COLUMN tokens.webhook_last_status IS 'The status the receiver last answered, or 0 when it answered none; NULL before the first post.';
COMMENT ON COLUMN tokens.webhook_failing_since IS 'When the delivery began to fail; cleared by a change delivered. NULL while it does not fail.';
COMMENT ON COLUMN tokens.webhook_given_up IS 'How many changes were given up on this token, five attempts each; a count, never reset by a change of address.';

COMMENT ON TABLE tokens IS 'An agent''s bearer token. hash is the SHA-256 of the plaintext; the plaintext is never stored. A revoked token''s name is made a form no creation takes, so the name is free again. data holds prefix, scopes, bundle_ids, tool_groups and called. The webhook_* columns hold the token''s webhook and its delivery''s state.';

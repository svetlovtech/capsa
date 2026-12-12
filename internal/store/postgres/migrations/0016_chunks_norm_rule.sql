-- The rule a chunk's normalised words were made by (CAPSA_FTS_NORM): the normaliser's number. A chunk made before
-- this column stood was made by the first rule, and the default says so — no row is rewritten here. A pass makes
-- a chunk's words again under another rule, and the word search reads a chunk's text until no chunk waits.
ALTER TABLE chunks ADD COLUMN norm_rule smallint NOT NULL DEFAULT 1;
COMMENT ON COLUMN chunks.norm_rule IS 'The rule text_norm was made by, a number of the normaliser. 1: a base made before this column stood.';

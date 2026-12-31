-- The ledger of the answers' bytes: what the agents are answered, counted while no row of the journal stands to
-- be counted. A call's row of the journal carries the encoded bytes of its answer (journal.bytes); the fold
-- sums the rows a day, a tool, a token and a bundle into this table, and the retention's pass sums the rows it
-- deletes before it deletes them, so no row leaves unfolded. A row is counts alone — calls and bytes, by the day
-- in UTC — never a text: it is grown by the fold and read by the window of days asked; it is in no feed and
-- grows no counter.
ALTER TABLE journal ADD COLUMN bytes integer NOT NULL DEFAULT 0;

COMMENT ON COLUMN journal.bytes IS 'The encoded bytes of the answer the call read — the JSON of a tool''s result as it went out, a refusal''s text for a call that was refused; 0 for a row of a route and for a row written before the column. A count, never a text.';

CREATE TABLE answer_ledger (
    day      date   NOT NULL,
    tool     text   COLLATE "C" NOT NULL,
    token_id text   COLLATE "C" NOT NULL,
    bundle   text   COLLATE "C" NOT NULL,
    calls    bigint NOT NULL DEFAULT 0,
    bytes    bigint NOT NULL DEFAULT 0,
    PRIMARY KEY (day, tool, token_id, bundle)
);
COMMENT ON TABLE answer_ledger IS 'The ledger of the answers'' bytes: one row a day, a tool, a token''s id and the slug a call names (empty when it names none) — the calls and their encoded bytes, summed from the journal''s rows by the fold and by the retention''s pass. Counts alone, no text. The primary key serves the window of days asked: the day leads.';
COMMENT ON COLUMN answer_ledger.bundle IS 'The slug the call named in its bundle argument, empty when it named none: the bundle of a call, never the bundle of a document a search answered.';

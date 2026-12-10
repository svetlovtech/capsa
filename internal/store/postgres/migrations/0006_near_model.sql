-- The identity that made a concept's near edges. It is empty until the pass made them: an absent property is the
-- default, so nothing is written back. The pass sets it beside the edges, and a read of a concept's edges judges
-- by it whether they are the configured identity's.
ALTER TABLE concepts ADD COLUMN near_model text COLLATE "C";
COMMENT ON COLUMN concepts.near_model IS 'The identity that made the concept''s near edges: empty until the pass that makes them has run for it.';

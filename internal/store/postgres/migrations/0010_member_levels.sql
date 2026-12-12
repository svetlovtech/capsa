-- A member's grant on a base carries a level: read, write or owner. A grant made before the level was recorded
-- is at write — the column's default is the absence of the property — so a grant that stands gives what it
-- gave: reads and writes. The level is one of the three, and the check is where it is named.
ALTER TABLE user_bundles ADD COLUMN level text COLLATE "C" NOT NULL DEFAULT 'write';
COMMENT ON COLUMN user_bundles.level IS 'read: the base is read. write: read, and stored in. owner: write, and the management of the base.';
ALTER TABLE user_bundles ADD CONSTRAINT user_bundles_level_check CHECK (level IN ('read', 'write', 'owner'));

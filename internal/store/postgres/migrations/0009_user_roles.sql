-- A user of the console has a role — admin or user — and the bundles they may see. A user made before the role
-- was recorded is an admin: the column's default is the absence of the property, and the upgrade locks nobody out.
-- A role is one of the two, and the check is where it is named: nothing else is written.
ALTER TABLE users ADD COLUMN role text COLLATE "C" NOT NULL DEFAULT 'admin';
COMMENT ON COLUMN users.role IS 'admin: the whole installation. user: the bundles of user_bundles alone, and no route of the whole installation.';
ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('admin', 'user'));

-- The bundles a user is given: the grants of role user, idle under admin. A row stands under a foreign key to its
-- user and to its bundle, and goes when either goes: a bundle deleted takes its grants with it, a user deleted
-- takes theirs. The pair is the key, and it is the index of the one read that filters by it — a user's bundles.
-- No text stands here and no audit row of its own: a grant is audited by the write that made it.
CREATE TABLE user_bundles (
    user_id   text COLLATE "C" NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    bundle_id text COLLATE "C" NOT NULL REFERENCES bundles (id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, bundle_id)
);
COMMENT ON TABLE user_bundles IS 'The bundles a console user may see: the grants of role user, idle under admin. Ids alone, no text.';

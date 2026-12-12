-- A member's grant on a base carries the tool groups they may use there: the installation's groups by name, or
-- none — the column's default is the absence of the property — which is every group of the installation. A grant
-- made before the groups were recorded keeps what it gave: no group is left out of it, and no row is written for
-- it. A name is one of the five, and the check is where they are named.
ALTER TABLE user_bundles ADD COLUMN tool_groups text[] NOT NULL DEFAULT '{}';
COMMENT ON COLUMN user_bundles.tool_groups IS 'The tool groups a grant names: memory, tasks, lint, literal or core. Empty: every group of the installation.';
ALTER TABLE user_bundles ADD CONSTRAINT user_bundles_tool_groups_check CHECK (tool_groups <@ ARRAY['memory', 'tasks', 'lint', 'literal', 'core']::text[]);

-- The plugins' state: one row for each plugin the console has set, by its id — the registry's, lower case.
-- A plugin never set stands in no row and is in its default; where CAPSA_PLUGINS is set it is the whole truth and
-- the table counts for nothing. A row is written in one transaction with its audit row, last: a row that cannot be
-- written takes the state back with it. The table holds identifiers, a boolean and a time — never a text.
CREATE TABLE plugins (
    id         text        COLLATE "C" PRIMARY KEY,
    enabled    boolean     NOT NULL,
    changed_at timestamptz(3) NOT NULL,
    changed_by text        COLLATE "C" NOT NULL
);
COMMENT ON TABLE plugins IS 'The state of each plugin the console has set, by the id of its registry entry. A plugin with no row is in its default; where CAPSA_PLUGINS is set the table counts for nothing.';
COMMENT ON COLUMN plugins.enabled IS 'Whether the plugin is on.';
COMMENT ON COLUMN plugins.changed_at IS 'When the row was last written.';
COMMENT ON COLUMN plugins.changed_by IS 'The audit actor of the hand that wrote the row: admin:<name>, api:<name>, user:<login>, cli:<command>.';

-- The installation's own records: the audit log and its reads, the query log, the usage and the tokens.
-- The ledger applies a file whatever number was applied last, so a file here changes a table of an earlier one.

-- The seek by a time: the smallest number among the rows at or after it, in one statement.
CREATE INDEX audit_log_by_at ON audit_log (at, seq);

-- The query log's pages by time, oldest first: the fold's page, the prune's; newest first: the pulse's walk.
CREATE INDEX query_log_by_at ON query_log (at, id);

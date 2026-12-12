package postgres

import "github.com/svetlovtech/capsa/internal/metrics"

// auditWritten counts the audit rows this process inserted, on the process's registry (internal/metrics): a count
// alone, never a row's content. It is no audit row and grows no counter of the feed.
var auditWritten = metrics.Default().Counters("capsa_audit_rows_total", "The audit rows this process inserted.")

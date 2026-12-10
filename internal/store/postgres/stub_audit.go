package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
	usage "github.com/svetlovtech/capsa/internal/usage"
)

// Not built on PostgreSQL yet: the audit log's reads, the feed, the pulse, the seek, the query log, the usage and the tokens.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) Audit(_ context.Context, _, _, _, _, _ string, _ json.RawMessage) error {
	return notBuilt("Audit")
}

func (s *Store) AuditAfter(_ context.Context, _ int64, _ int) ([]store.AuditEntry, error) {
	return nil, notBuilt("AuditAfter")
}

func (s *Store) AuditHead(_ context.Context) (int64, error) {
	return 0, notBuilt("AuditHead")
}

func (s *Store) ChangeTicks(_ context.Context, _ time.Time, _ []string, _ int) ([]store.ChangeTick, bool, error) {
	return nil, false, notBuilt("ChangeTicks")
}

func (s *Store) Changes(_ context.Context, _ int64, _ int, _ []string) ([]store.Change, int64, error) {
	return nil, 0, notBuilt("Changes")
}

func (s *Store) ChangesOf(_ context.Context, _ int64, _ int, _ []string, _ string) ([]store.Change, int64, error) {
	return nil, 0, notBuilt("ChangesOf")
}

func (s *Store) CreateToken(_ context.Context, _, _, _ string, _, _ []string, _ *store.AuditRow) (*store.Token, error) {
	return nil, notBuilt("CreateToken")
}

func (s *Store) CreateTokenWithGroups(_ context.Context, _, _, _ string, _, _, _ []string, _ *store.AuditRow) (*store.Token, error) {
	return nil, notBuilt("CreateTokenWithGroups")
}

func (s *Store) FirstChangeSince(_ context.Context, _ time.Time) (int64, bool, error) {
	return 0, false, notBuilt("FirstChangeSince")
}

func (s *Store) FoldQueryLog(_ context.Context, _ int, _ time.Time) (int, error) {
	return 0, notBuilt("FoldQueryLog")
}

func (s *Store) GetTokenByHash(_ context.Context, _ string) (*store.Token, error) {
	return nil, notBuilt("GetTokenByHash")
}

func (s *Store) GetTokenByName(_ context.Context, _ string) (*store.Token, error) {
	return nil, notBuilt("GetTokenByName")
}

func (s *Store) GrowUsage(_ context.Context, _ []usage.Delta, _ ...store.SendOption) error {
	return notBuilt("GrowUsage")
}

func (s *Store) ListTokens(_ context.Context) ([]store.Token, error) {
	return nil, notBuilt("ListTokens")
}

func (s *Store) PruneQueryLog(_ context.Context, _ time.Time, _ int) (int, error) {
	return 0, notBuilt("PruneQueryLog")
}

func (s *Store) QueriesBefore(_ context.Context, _ int64, _, _ string, _ int) ([]store.QueryLogEntry, error) {
	return nil, notBuilt("QueriesBefore")
}

func (s *Store) QueryByID(_ context.Context, _ int64) (store.QueryLogEntry, error) {
	return store.QueryLogEntry{}, notBuilt("QueryByID")
}

func (s *Store) QueryLog(_ context.Context, _, _, _, _, _ string, _ time.Duration, _ int, _ *float32, _ []string, _ ...store.SendOption) error {
	return notBuilt("QueryLog")
}

func (s *Store) QueryStats(_ context.Context) ([]store.QueryStats, error) {
	return nil, notBuilt("QueryStats")
}

func (s *Store) QueryTicks(_ context.Context, _ time.Time, _ []string, _ int) ([]store.QueryTick, bool, error) {
	return nil, false, notBuilt("QueryTicks")
}

func (s *Store) RecentAudit(_ context.Context, _ int) ([]store.AuditEntry, error) {
	return nil, notBuilt("RecentAudit")
}

func (s *Store) RecentChanges(_ context.Context, _ int, _ []string) ([]store.Change, int64, error) {
	return nil, 0, notBuilt("RecentChanges")
}

func (s *Store) RecentQueries(_ context.Context, _ int) ([]store.QueryLogEntry, error) {
	return nil, notBuilt("RecentQueries")
}

func (s *Store) ReleaseTokenName(_ context.Context, _ string) (bool, error) {
	return false, notBuilt("ReleaseTokenName")
}

func (s *Store) RevokeToken(_ context.Context, _ string, _ *store.AuditRow) error {
	return notBuilt("RevokeToken")
}

func (s *Store) TouchToken(_ context.Context, _ string) error {
	return notBuilt("TouchToken")
}

func (s *Store) UsageRows(_ context.Context, _ time.Time, _ int) ([]store.UsageRow, error) {
	return nil, notBuilt("UsageRows")
}

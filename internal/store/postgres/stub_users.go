package postgres

import (
	"context"
	"time"

	"github.com/svetlovtech/capsa/internal/store"
)

// Not built on PostgreSQL yet: the users and the sessions.
// Every method in this file answers ErrNotBuilt. The family's port takes its methods
// off, and deletes the file with its test.

func (s *Store) CreateSession(_ context.Context, _, _ string, _ time.Duration, _ *store.AuditRow) (*store.Session, error) {
	return nil, notBuilt("CreateSession")
}

func (s *Store) CreateUser(_ context.Context, _, _ string, _ *store.AuditRow) (*store.User, error) {
	return nil, notBuilt("CreateUser")
}

func (s *Store) DeleteSession(_ context.Context, _ string, _ *store.AuditRow) error {
	return notBuilt("DeleteSession")
}

func (s *Store) DeleteUserSessions(_ context.Context, _ string, _ *store.AuditRow) (int, error) {
	return 0, notBuilt("DeleteUserSessions")
}

func (s *Store) ExpireSessions(_ context.Context, _ int) (int, error) {
	return 0, notBuilt("ExpireSessions")
}

func (s *Store) GetSession(_ context.Context, _ string) (*store.Session, error) {
	return nil, notBuilt("GetSession")
}

func (s *Store) GetUser(_ context.Context, _ string) (*store.User, error) {
	return nil, notBuilt("GetUser")
}

func (s *Store) GetUserByLogin(_ context.Context, _ string) (*store.User, error) {
	return nil, notBuilt("GetUserByLogin")
}

func (s *Store) ListUsers(_ context.Context) ([]store.User, error) {
	return nil, notBuilt("ListUsers")
}

func (s *Store) SetUserDisabled(_ context.Context, _ string, _ bool, _ *store.AuditRow) error {
	return notBuilt("SetUserDisabled")
}

func (s *Store) SetUserPassword(_ context.Context, _, _ string, _ *store.AuditRow) error {
	return notBuilt("SetUserPassword")
}

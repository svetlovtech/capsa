package postgres

import "testing"

// The methods of this family that are not built on PostgreSQL: the users and the sessions.
// Each answers ErrNotBuilt; the few that answer nothing are here for their file to be whole.
// The list only shrinks: a port takes names off it.
func TestUsersStubs(t *testing.T) {
	familyStubs(t, "users", []string{
		"CreateSession",
		"CreateUser",
		"DeleteSession",
		"DeleteUserSessions",
		"ExpireSessions",
		"GetSession",
		"GetUser",
		"GetUserByLogin",
		"ListUsers",
		"SetUserDisabled",
		"SetUserPassword",
	})
}

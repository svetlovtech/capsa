package store

import (
	"errors"
	"time"
)

// User is one account of the console's login. PasswordHash is what the
// service made of the password; it is held and never read, and never JSON.
type User struct {
	ID           string     `json:"id"`
	Login        string     `json:"login"`
	PasswordHash string     `json:"-"`
	CreatedAt    time.Time  `json:"created_at"`
	DisabledAt   *time.Time `json:"disabled_at,omitempty"`
}

// Session is one login of a user. Hash is the SHA-256 hex of the token its
// holder carries, and never JSON. UserLogin is the login of its user as it
// stood when the session was made, copied from the user by the request that
// made it; a Session without it — the absence is the default — has a token
// named by the user's id.
type Session struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	UserLogin  string     `json:"user_login,omitempty"`
	Hash       string     `json:"-"`
	CreatedAt  time.Time  `json:"created_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
}

// ErrLoginTaken marks a user that was not created: the login is another
// user's already — read so before the write, or refused by the unique
// index when two creators raced.
var ErrLoginTaken = errors.New("capsa: the login is taken")

// ErrUserDisabled marks a session that was refused because its user is
// disabled: the session is there and has not run out, and answers nobody.
var ErrUserDisabled = errors.New("capsa: the user is disabled")

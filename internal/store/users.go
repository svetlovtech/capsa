package store

import (
	"errors"
	"time"
)

// The two roles of a user of the console. An admin sees the whole installation. A user is a worker in the bundles
// they are given: reads and writes there, no other, and no route of the whole installation. A user made before
// the role was recorded is an admin — the absence of the property is the default.
const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// User is one account of the console's login. PasswordHash is what the
// service made of the password; it is held and never read, and never JSON.
type User struct {
	ID           string     `json:"id"`
	Login        string     `json:"login"`
	PasswordHash string     `json:"-"`
	CreatedAt    time.Time  `json:"created_at"`
	DisabledAt   *time.Time `json:"disabled_at,omitempty"`
	// Role is one of RoleAdmin and RoleUser.
	Role string `json:"role"`
	// Bundles is what the user is given, in slug order: what a user sees, and
	// what an admin holds ready for the day the role changes.
	Bundles []UserBundle `json:"bundles,omitempty"`
}

// UserBundle is one bundle a user is given.
type UserBundle struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
}

// Session is one login of a user. Hash is the SHA-256 hex of the token its
// holder carries, and never JSON. UserLogin is the login of its user as it
// stood when the session was made, copied from the user by the request that
// made it; a Session without it — the absence is the default — has a token
// named by the user's id. Role and BundleIDs are the user's grants as they
// stand where the session is read, at every request: a bundle given or taken
// is seen at the next one.
type Session struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	UserLogin  string     `json:"user_login,omitempty"`
	Role       string     `json:"role,omitempty"`
	BundleIDs  []string   `json:"bundle_ids,omitempty"`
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
// disabled: the session is there and has not run out, and answers nobody. A
// user of role user who holds no bundle — the cascade took the last one — is
// refused the same way: closed out, and answered as a disabled user's is.
var ErrUserDisabled = errors.New("capsa: the user is disabled")

// ErrUserNoBundle marks a write that would leave a user of role user with no
// bundle: making one, setting the role, or replacing the list with none.
var ErrUserNoBundle = errors.New("capsa: a user is given at least one bundle")

// ErrLastAdmin marks a role change refused because it would leave no admin:
// the last one is never demoted.
var ErrLastAdmin = errors.New("capsa: the last admin is not demoted")

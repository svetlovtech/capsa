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

// The three levels of a member's grant on a base — the two scopes' names, and the owner's. A member at read
// searches and reads the base; at write they store in it too; at owner they write and manage the base itself.
// A grant that stands with no level recorded is at write: reads and writes, what a grant gave before levels
// were — the absence of the property is the default.
const (
	LevelRead  = "read"
	LevelWrite = "write"
	LevelOwner = "owner"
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
	// Bundles is what the user is given, in slug order, each with its level:
	// what a user sees, and what an admin holds ready for the day the role
	// changes.
	Bundles []Grant `json:"bundles,omitempty"`
}

// Grant is one base a member is given, the level on it and the tool groups
// they may use there: the bundle by its id and its slug. Groups is empty —
// nil — when the grant names none, which is every group of the installation:
// a grant made before the groups were recorded keeps what it gave. A user's
// grants are as they are stored; a session's are read again at every request,
// the level and the groups on each. A store's write takes the id, the level
// and the groups alone.
type Grant struct {
	ID     string   `json:"id"`
	Slug   string   `json:"slug"`
	Level  string   `json:"level"`
	Groups []string `json:"groups,omitempty"`
}

// Member is one user's grant on a base, as the listing of a base's members answers it: the account by its id and
// its login, and the grant's level and tool groups. CreatedAt is the account's: a grant keeps no time of its own.
type Member struct {
	UserID    string    `json:"-"`
	Login     string    `json:"login"`
	Level     string    `json:"level"`
	Groups    []string  `json:"groups,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Hand is whose hand writes one grant of a user. An owner's hand gives read and write and touches no grant that
// stands at owner; an administrator's hand gives owner too, and moves or takes off a grant at owner.
type Hand int

const (
	OwnersHand Hand = iota
	AdministratorsHand
)

// ErrOwnerGrant marks a write of one grant refused because the grant it would move or take off stands at owner: an
// owner's hand changes no owner's grant and removes no owner. Nothing is written.
var ErrOwnerGrant = errors.New("capsa: a grant at owner is an administrator's to change")

// Session is one login of a user. Hash is the SHA-256 hex of the token its
// holder carries, and never JSON. UserLogin is the login of its user as it
// stood when the session was made, copied from the user by the request that
// made it; a Session without it — the absence is the default — has a token
// named by the user's id. Role and Grants are the user's grants as they stand
// where the session is read, at every request — each with the bundle's slug
// and the level on it: a bundle given, taken or moved to another level is
// seen at the next one. None is nil, never an empty list: an empty list is
// every bundle.
type Session struct {
	ID         string     `json:"id"`
	UserID     string     `json:"user_id"`
	UserLogin  string     `json:"user_login,omitempty"`
	Role       string     `json:"role,omitempty"`
	Grants     []Grant    `json:"grants,omitempty"`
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

// ErrLastAdmin marks a change refused because it would leave no admin who
// can sign in: the last enabled one is never demoted and never disabled. A
// disabled admin does not count. Nothing is written.
var ErrLastAdmin = errors.New("capsa: the last admin who can sign in is not demoted or disabled")

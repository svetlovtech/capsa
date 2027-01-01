package service

import "github.com/svetlovtech/capsa/internal/store"

// The store's sentinels the doors ask, named by the service: each is the store's own value under the
// service's name — one value under two names, so errors.Is holds on both. A door asks these names and no
// store.Err*: on some paths the service answers the store's error as it is, where a value of its own is not found.
var (
	// ErrNotFound marks a missing row: a bundle, a concept, a token, a session or a user that is not there.
	ErrNotFound = store.ErrNotFound
	// ErrExists marks a thing another already holds — a bundle's slug, a concept at a task's path, or a
	// token's name; the maker's tail says which of the three it was. It is the store's sentinel, the one for
	// the refusal: a slug the store refuses — another request's write landed first — is answered as the
	// refusal that came before the write.
	ErrExists = store.ErrExists
	// ErrVersionConflict marks a write refused because the concept is at another version than the caller expected, or does not exist yet.
	ErrVersionConflict = store.ErrVersionConflict
	// ErrLeaseHeld marks a task's write refused because another token held the lease when the write ran.
	ErrLeaseHeld = store.ErrLeaseHeld
	// ErrBadTaskAssign marks a Task whose file carries its addressee (x-capsa-assign) in another form than one login as the accounts are named: the write refuses it, as the linter warns.
	ErrBadTaskAssign = store.ErrBadTaskAssign
	// ErrBlobTooLarge marks a file refused whole because it is over the bound the setting names; the error says the size and the bound.
	ErrBlobTooLarge = store.ErrBlobTooLarge
	// ErrBlobHash marks a file's write refused whole: the bytes are not the ones their hash names, or the stream ended before its size.
	ErrBlobHash = store.ErrBlobHash
	// ErrBlobInvalid marks a hash or a media type no row takes; nothing is read of the stream.
	ErrBlobInvalid = store.ErrBlobInvalid
	// ErrInvalidConnection marks a connection whose facts are not well-formed.
	ErrInvalidConnection = store.ErrInvalidConnection
	// ErrLoginTaken marks a user that was not created: the login is another user's already.
	ErrLoginTaken = store.ErrLoginTaken
	// ErrLastAdmin marks a change refused because it would leave no admin who can sign in: the last enabled one is never demoted and never disabled.
	ErrLastAdmin = store.ErrLastAdmin
	// ErrUserNoBundle marks a write that would leave a user of role user with no bundle.
	ErrUserNoBundle = store.ErrUserNoBundle
	// ErrUserDisabled marks a session refused because its user is disabled, or holds no bundle.
	ErrUserDisabled = store.ErrUserDisabled
	// ErrAnalyzeDenied marks a refresh of the search statistics the database's role may not run; what the command wrote stands.
	ErrAnalyzeDenied = store.ErrAnalyzeDenied
)

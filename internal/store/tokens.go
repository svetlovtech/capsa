package store

import "errors"

// RevokedMark separates a revoked token's node name from what it was named.
const RevokedMark = "#revoked-"

// ErrTokenNameTaken marks a token that was not created: its name is another
// token's already. The name's unique index refused the write — nothing
// committed, no audit row — and the store answers it typed, naming the name.
// Only that refusal is: a hash that is taken (no minted token shares one), a
// conflict that outlived its sends and a server that did not answer each
// stay the error it is.
var ErrTokenNameTaken = errors.New("capsa: the token name is taken")

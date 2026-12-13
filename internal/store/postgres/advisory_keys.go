package postgres

// Every advisory lock of the store takes its key from one table, lockKeys. Two locks on one key are one lock,
// and what each was to keep apart stands behind the other: a run that moves bases took the adoption's key once, and
// a vector's write at the home waited for a move, a dry run's alike.
//
// How a key is chosen: a row of the table, with the next number of its family. The ledger's lock is a number of its
// own; every other lock takes the next of the family beside it. The code reads a row through keyOf, by the name the
// row declares. TestAdvisoryLockKeysAreApart refuses two rows on one number, a number outside its family's range, a
// row whose key no lock operation takes, and a key declared in another form, whatever the form: an identifier
// ending in Lock that is no row's name. One row is a lock by hash, the blob's: lockBlob takes its key and the hash.

// lockFamily is a family of keys: the range a number of it is taken from.
type lockFamily struct {
	name   string
	lo, hi int64
}

// The two families. The ledger's number stands alone; the family beside it is that number and two digits, 01 to 99.
var (
	ledgerKeys = lockFamily{name: "ledger", lo: 52110377, hi: 52110377}
	storeKeys  = lockFamily{name: "store", lo: 5211037701, hi: 5211037799}
)

// lockRow is one advisory lock of the table: the name the code takes it by, its key, the family the key is taken
// from and what the lock keeps apart.
type lockRow struct {
	name   string
	key    int64
	family lockFamily
	holds  string
}

// lockKeys is every advisory lock of the package.
var lockKeys = []lockRow{
	{name: "ledgerLock", key: 52110377, family: ledgerKeys,
		holds: "the schema's ledger: the processes that apply it wait for one another"},
	{name: "auditLock", key: 5211037701, family: storeKeys,
		holds: "a row's number in a log: two writers take their numbers in the order they commit"},
	{name: "adoptLock", key: 5211037702, family: storeKeys,
		holds: "an adoption: two at once take the marker in order, and no vector is written beside one"},
	{name: "movesLock", key: 5211037703, family: storeKeys,
		holds: "the bases' move: one run at a time in an installation, a dry run's alike"},
	{name: "blobLock", key: 5211037704, family: storeKeys,
		holds: "two writes of one hash into one base: the second sees the row the first made — a lock by hash, on this key's low word"},
}

// keyOf answers the key of the row a name names. A name that is no row's is a mistake of the code, and panics
// when the package starts.
func keyOf(name string) int64 {
	for _, row := range lockKeys {
		if row.name == name {
			return row.key
		}
	}
	panic("capsa: no advisory lock is named " + name)
}

// The keys the code takes, each read from its row of lockKeys.
var (
	ledgerLock = keyOf("ledgerLock")
	auditLock  = keyOf("auditLock")
	adoptLock  = keyOf("adoptLock")
	movesLock  = keyOf("movesLock")
	blobLock   = keyOf("blobLock")
)

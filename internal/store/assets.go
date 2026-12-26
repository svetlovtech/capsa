package store

import (
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"time"
)

// The asset: a file of a bundle whose facts stand in the table of the assets, beside its concept of the type
// Asset (okf.AssetType). The row rides the concept's write — WriteOptions.Asset — in the concept's own request,
// under its guards and before the audit row: a refused write leaves no half an asset. The bytes are never in the
// database: a file store holds them under the row's SHA-256 (docs/files.md).

// AssetState is an asset's state, as the table of the assets keeps it.
const (
	// AssetPending: the bytes or the text are not read.
	AssetPending = "pending"
	// AssetRead: the text is the concept's and its chunks wait for their vectors, or no reader took the file
	// and there is no chunk.
	AssetRead = "read"
	// AssetEmbedded: every chunk has its vector — or a picture's has none and the indexing pass judged it, the
	// reason in Unembedded: nothing waits for the pass on its behalf, and a model that takes pictures lists it again
	// unless it is the model that judged it refused, of a type it takes not or without bytes.
	AssetEmbedded = "embedded"
	// AssetFailed: a read failed and an attempt waits.
	AssetFailed = "failed"
	// AssetGone: the source lost the file.
	AssetGone = "gone"
)

// AssetKind says who wrote an asset's row: an upload, or the pass of a connection.
const (
	AssetUpload     = "upload"
	AssetConnection = "connection"
)

// ErrInvalidAsset marks an asset a concept's write refuses before anything is sent: one carried by a concept of
// another type, or whose facts are not well-formed — a kind or a state not of the two and the five, a media
// type not written as one is, a hash that is not 64 lower-case hex characters (never empty for an upload), a
// negative size, a name or a path that is empty or over MaxAssetText.
var ErrInvalidAsset = errors.New("capsa: the asset's facts are not well-formed")

// MaxAssetText is the bound of an asset's external id, name, path and link, in bytes.
const MaxAssetText = 1024

// AssetInput is the row of the assets a concept's write carries (WriteOptions.Asset). ConnectionID is 0 for an
// upload; ExternalID the connection's id of the file and an upload's path; SourceHash the hash as the source
// gives it, empty where it gives none; SHA256 the hash capsa computed of the bytes a file store holds — empty
// only before a connection's file is fetched, never for an upload, whose bytes are stored before this row is.
// A changed write sets every fact anew: the attempts, the next attempt and the stamps of a read and of an
// embedding start over, and fetched_at moves only when the hash did.
type AssetInput struct {
	ConnectionID int64
	ExternalID   string
	Kind         string
	Name         string
	Path         string
	MediaType    string
	Size         int64
	SourceHash   string
	SHA256       string
	ModifiedAt   *time.Time
	Link         string
	State        string
	// Listed, when positive, is the number of the connection's listing the change that wrote the row was read
	// under: the row is marked with it in this write — a file a live change names under a listing is not absent
	// from it. A write that carries none leaves the mark as it stands. A page's live writes carry it; the
	// reconciliation's gone-writes and an upload's row carry none.
	Listed int
	// UnderListing, when positive, is the number of the connection's listing the write was decided under: the
	// row lands only while the connection stands at it, and the request holds the connection to it — another
	// number answers ErrListingMoved and nothing of the write lands, the concept with it — and while the asset's
	// own row carries no mark of that number: one a live change named under the listing since the selection
	// answers ErrAssetNamed, and nothing lands either. The reconciliation's gone-writes carry it; a page's
	// writes carry none.
	UnderListing int
	// BringBack, when set, says the write brings a file back from a row it read gone with this write's SourceHash:
	// the row lands only where it still stands so under the concept — gone, with that hash — so a write that set
	// it since the read is never written over with the hash read before it; another state, another hash or no row
	// of the connection under the concept answers ErrAssetMoved, and nothing lands. The reconciliation's
	// bring-backs carry it; a page's writes carry none.
	BringBack bool
}

// Asset is an asset's row as it stands. The nullable columns are pointers: nil where the row holds NULL.
type Asset struct {
	ID           int64      `json:"id"`
	ConceptID    int64      `json:"concept_id"`
	ConnectionID *int64     `json:"connection_id"`
	ExternalID   string     `json:"external_id"`
	Kind         string     `json:"kind"`
	Name         string     `json:"name"`
	Path         string     `json:"path"`
	MediaType    string     `json:"media_type"`
	Size         int64      `json:"size"`
	SourceHash   string     `json:"source_hash"`
	SHA256       string     `json:"sha256"`
	ModifiedAt   *time.Time `json:"modified_at"`
	Link         string     `json:"link"`
	State        string     `json:"state"`
	Attempts     int        `json:"attempts"`
	// NextAttemptAt is when the next attempt of a waiting row is due; nil where none waits.
	NextAttemptAt *time.Time `json:"next_attempt_at"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	FetchedAt     *time.Time `json:"fetched_at"`
	ReadAt        *time.Time `json:"read_at"`
	EmbeddedAt    *time.Time `json:"embedded_at"`
	// Unembedded is why a picture's asset stands at embedded with no vector — one of the AssetUnembedded
	// reasons — and "" for every other asset. The indexing pass writes it; the state alone cannot say it. The
	// model whose pass wrote it is a column of the store's alone (assets.unembedded_model): it decides whether the
	// model's page lists the picture again.
	Unembedded string `json:"unembedded,omitempty"`
}

// The reasons a picture stands without a vector, as the indexing pass judges it. Each is the model's or the
// store's to answer, never a person's to set: a model that takes pictures lists the asset again whatever
// the reason was.
const (
	// AssetUnembeddedNoCapability: the configured model takes no pictures.
	AssetUnembeddedNoCapability = "no_capability"
	// AssetUnembeddedType: a type the model does not take.
	AssetUnembeddedType = "type"
	// AssetUnembeddedLarge: the bytes are over CAPSA_FILE_MAX_MB.
	AssetUnembeddedLarge = "large"
	// AssetUnembeddedNoBytes: the file store holds nothing under the asset's hash.
	AssetUnembeddedNoBytes = "no_bytes"
	// AssetUnembeddedRefused: the provider refused the picture.
	AssetUnembeddedRefused = "refused"
)

// AssetUnembeddedReasons is the vocabulary, whole: a reason the store is given is one of them. An array, so
// nothing appends to it.
var AssetUnembeddedReasons = [...]string{AssetUnembeddedNoCapability, AssetUnembeddedType, AssetUnembeddedLarge, AssetUnembeddedNoBytes, AssetUnembeddedRefused}

// PendingImage is a stored chunk of a picture — of an empty text — pending for the model: with the asset's hash and
// media type, by which the indexing pass reads the bytes and asks for the vector. The chunk's text is empty and is
// not carried.
type PendingImage struct {
	ConceptID int64
	Ord       int
	Version   int
	// Path is the concept's: what a log line may name.
	Path      string
	SHA256    string
	MediaType string
	Size      int64
}

// AssetCursor is where a page of the waiting assets stopped: the next attempt and the id of its last row.
type AssetCursor struct {
	NextAttemptAt time.Time
	ID            int64
}

// AssetPageLimit is the most rows one page of the waiting assets answers.
const AssetPageLimit = 100

// Check refuses an asset whose facts are not well-formed. The concept's type is the store on PostgreSQL's to
// ask, where the vocabulary stands (okf.AssetType).
func (a *AssetInput) Check() error {
	text := func(s string) bool { return s != "" && len(s) <= MaxAssetText }
	hash := func(s string) bool {
		if len(s) != 64 || s != strings.ToLower(s) {
			return false
		}
		_, err := hex.DecodeString(s)
		return err == nil
	}
	switch {
	case a.Kind != AssetUpload && a.Kind != AssetConnection, a.ConnectionID < 0:
		return ErrInvalidAsset
	case a.Kind == AssetUpload && (a.ConnectionID != 0 || !hash(a.SHA256)):
		return ErrInvalidAsset
	case a.SourceHash != "" && len(a.SourceHash) > MaxAssetText:
		return ErrInvalidAsset
	case !text(a.ExternalID) || !text(a.Name) || !text(a.Path), a.Size < 0, len(a.Link) > MaxAssetText:
		return ErrInvalidAsset
	case !mediaTypeWellFormed(a.MediaType):
		return ErrInvalidAsset
	case a.State != AssetPending && a.State != AssetRead && a.State != AssetEmbedded && a.State != AssetFailed && a.State != AssetGone:
		return ErrInvalidAsset
	}
	return nil
}

// mediaTypeRune says whether a character is one a media type's tokens take.
func mediaTypeRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~/", r)
}

// mediaTypeWellFormed says whether a media type is written as one is: a type, a slash, a subtype, each of the
// characters a token of a media type takes.
func mediaTypeWellFormed(mt string) bool {
	i := strings.IndexByte(mt, '/')
	if i <= 0 || i == len(mt)-1 || strings.IndexByte(mt[i+1:], '/') >= 0 {
		return false
	}
	for _, r := range mt {
		if !mediaTypeRune(r) {
			return false
		}
	}
	return true
}

// AssetListQuery is what the listing of a base's assets asks: a state, a connection, both or neither — each
// empty names none.
type AssetListQuery struct {
	State        string
	ConnectionID int64
}

// AssetListed is a row of the listing of a base's assets: the row of the assets beside its concept's path —
// the way to the concept, which is not the file's path as its source knows it.
type AssetListed struct {
	Asset
	ConceptPath string `json:"concept_path"`
}

// AssetListCursor is where a page of the listing stopped: the id of its last row.
type AssetListCursor struct {
	ID int64 `json:"id"`
}

// AssetListPage is one page of a base's assets, the newest row first: Next is zero when no row stands after it.
type AssetListPage struct {
	Assets []AssetListed
	Next   AssetListCursor
}

// AssetStates is every state an asset's row stands at, as the listing's filter takes them.
var AssetStates = []string{AssetPending, AssetRead, AssetEmbedded, AssetFailed, AssetGone}

// KnownAssetState says whether a state is one of the five the table keeps.
func KnownAssetState(state string) bool {
	return slices.Contains(AssetStates, state)
}

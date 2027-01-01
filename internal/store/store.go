package store

import (
	"context"
	"encoding/json"
	"io"
	"time"

	"github.com/svetlovtech/capsa/internal/feedsignal"
	"github.com/svetlovtech/capsa/internal/usage"
)

// Store is the whole of the store on PostgreSQL: the families' interfaces together, every method of the store that a
// package outside it calls. A method that only the store itself calls stays out of it. A consumer that opens a
// database and hands the store on takes Store; one that calls the methods of one family takes that family alone.
type Store interface {
	AuditLog
	Bundles
	Databases
	Chunks
	Concepts
	Listings
	Links
	Search
	Near
	Pulse
	QueryLog
	statistics
	Journal
	Versions
	life
	Tasks
	Files
	Connections
	Tokens
	Usage
	ReadCounts
	Users
	Plugins
	Review
	EvalCases
	Acronyms
}

// AuditLog is the audit log and the change feed read from it: a write's row, the head, the pages. Its types: types.go (AuditEntry, Change).
type AuditLog interface {
	Audit(ctx context.Context, tokenID, actor, action, bundleID, path string, detail json.RawMessage) error
	RecentAudit(ctx context.Context, limit int) ([]AuditEntry, error)
	AuditAfter(ctx context.Context, since int64, limit int) ([]AuditEntry, error)
	AuditHead(ctx context.Context) (int64, error)
	// BundleAuditHead is the greatest number of the audit log's rows of one bundle — zero when it has none. Every
	// write of a bundle carries its row, so the number moves with a write of that bundle and with nothing else: it is
	// the key a read of the bundle's lint is answered under. One statement, read from an index at any size.
	BundleAuditHead(ctx context.Context, bundleID string) (int64, error)
	FirstChangeSince(ctx context.Context, at time.Time) (seq int64, ok bool, err error)
	Changes(ctx context.Context, since int64, limit int, bundleIDs []string) ([]Change, int64, error)
	ChangesOf(ctx context.Context, since int64, limit int, bundleIDs []string, path string) ([]Change, int64, error)
	RecentChanges(ctx context.Context, limit int, bundleIDs []string) ([]Change, int64, error)
	// ChangesPending counts the changes of the feed after the cursor, of the given bundles alone (none: every
	// bundle) — what a webhook with that cursor still has to post.
	ChangesPending(ctx context.Context, after int64, bundleIDs []string) (int64, error)
}

// Bundles is the registry of the bases: a bundle's row made, read, changed and deleted, by slug, by id and by database. Its types: types.go (Bundle, BundleWithCount, BundleDatabase).
type Bundles interface {
	UpsertBundle(ctx context.Context, slug, title, description, version string, settings json.RawMessage, opts ...SendOption) (*Bundle, error)
	CreateBundle(ctx context.Context, slug, title, description, version string, settings json.RawMessage, audit *AuditRow) (*Bundle, error)
	// StoreBundle stores a bundle as it is given, its id included — the registry's row of a base in the home,
	// naming its database, and the base's row in that database — and never updates.
	StoreBundle(ctx context.Context, b *Bundle, audit *AuditRow) (*Bundle, error)
	GetBundle(ctx context.Context, slug string) (*Bundle, error)
	// BundleSlugs answers the slugs of the bundles of the given ids — the names of bases a row carries as ids. An id
	// no bundle has is left out; none asked is none answered.
	BundleSlugs(ctx context.Context, ids []string) (map[string]string, error)
	ListBundles(ctx context.Context, model string) ([]BundleWithCount, error)
	// BundleDatabases reads the registry by its databases, a page at a time: one row a database a base of the
	// caller's lives in, with that base — the first by slug —, by name from the cursor; "" is the home's row, and
	// an empty cursor is the beginning. The name answered is where the page that follows begins: empty, no row
	// does. bundleIDs is the caller's restriction, and none named is every base's. No count is computed and no
	// listing's bound is met: a registry of any size is read, a page at a time.
	BundleDatabases(ctx context.Context, bundleIDs []string, after string, limit int) ([]BundleDatabase, string, error)
	// BundlesAfter reads the registry's rows by slug, a page at a time: the rows after the cursor — a slug; "" is
	// the beginning — at most limit. The slug answered is the page's last row, and the page that follows begins
	// after it; empty, no row does.
	// No count is computed and no listing's bound is met: a registry of any size is read, a page at a time. The
	// rows are as each page reads them: what must not change under the read is held by the caller.
	BundlesAfter(ctx context.Context, after string, limit int) ([]Bundle, string, error)
	DeleteBundle(ctx context.Context, slug string, audit *AuditRow) error
	// UpdateBundle changes the title and the description of a stored bundle, the rest of its record as it stands,
	// and its audit row in the same transaction. The slug never changes; an unknown slug is ErrNotFound.
	UpdateBundle(ctx context.Context, slug, title, description string, audit *AuditRow) (*Bundle, error)
	// BundleByID is a bundle's row by its id — the pass of the connections reads it to write into the bundle a
	// connection is bound to. An unknown id is ErrNotFound.
	BundleByID(ctx context.Context, id string) (*Bundle, error)
}

// Databases is the databases of the installation from the home's own pool, and a base moved to a database of its own. Its types: migrate.go (OpenDatabase, BaseMigration).
type Databases interface {
	// A database of the instance, from the home's own pool: whether the role may make one (and its name, for
	// the grant), whether one stands, and a database made from a template or dropped.
	CreateDatabaseRight(ctx context.Context) (role string, may bool, err error)
	HasDatabase(ctx context.Context, name string) (bool, error)
	CreateDatabase(ctx context.Context, name, template string) error
	DropDatabase(ctx context.Context, name string) error
	// CountBaseRows answers how many rows of a base stand in each table that holds a base's rows, where the
	// statement runs: in the home before a move, in the base's database after it. Identifiers and counts alone.
	CountBaseRows(ctx context.Context, bundleID string) (map[string]int64, error)
	// MigrateBase moves the base — in the home, the database of this store — into a database of its own, made
	// from the template, and answers what moved: the counts by table and the number of the move's audit row,
	// which stands in both logs. homeURL is the home's connection string, read by the template's standing alone;
	// open opens the new database as the base's requests will. A base that names a database already is
	// ErrMoved; a role that may not make one is ErrNoCreatedB; a template that does not stand and cannot be
	// stood is ErrNoTemplate. A database of the planned name that no move of this base made is ErrDatabaseTaken
	// and is never dropped. The caller holds LockBaseMoves.
	MigrateBase(ctx context.Context, b *Bundle, homeURL string, open OpenDatabase, audit AuditRow) (*BaseMigration, error)
	// LockBaseMoves takes the home's lock under which bases are moved — one run at a time in an installation,
	// the dry run's alike — and answers what releases it. A second run waits for the first to end, then reads the
	// registry as it stands.
	LockBaseMoves(ctx context.Context) (release func(), err error)
	// StartOwnBase makes a base stand in the database of its own — own, its store — and starts its log above the
	// home's head. b is the base's row as the registry answered it, naming the database. In the base's database,
	// from one commit, stand the base's own row — naming no database — and the audit row a, with detail, under the
	// base's slug as the path; in the home, in the commit that ends the making, the same row. Both stand under ONE
	// number, the home's next: no cursor of the home's stands above a row of the base's, and the base's next
	// number is one past it. own is the store on PostgreSQL, or a wrapper over it (Unwrapper).
	StartOwnBase(ctx context.Context, own Store, b *Bundle, a AuditRow, detail map[string]any) error
}

// Chunks is a concept's chunks: counted, listed, their vectors made and kept, their words normalised. Its types: types.go (ChunkInput, PendingChunk, ChunkKey), chunk_sidecar.go, chunks.go.
type Chunks interface {
	CountPendingChunks(ctx context.Context, bundleID, model string) (int, error)
	CountChunks(ctx context.Context) (int64, error)
	CountStaleEmbeddings(ctx context.Context, bundleID, model string) (int, error)
	CountVectorIdentities(ctx context.Context, bundleID string) (map[string]int64, error)
	ListConceptChunks(ctx context.Context, p *ChunkPage) (out []ConceptChunks, last string, more bool, err error)
	ConceptFilesByKeys(ctx context.Context, keys []string) ([]ConceptContent, error)
	StoreChunkVectors(ctx context.Context, identity string, in []ConceptVectorsIn, awaited bool) (int, error)
	SetChunkEmbeddings(ctx context.Context, conceptID int64, version int, model string, ords []int, vecs [][]float32) (int, error)
	ListPendingChunks(ctx context.Context, limit int, model string) ([]PendingChunk, error)
	ListPendingChunksAfter(ctx context.Context, limit int, model string, after ChunkKey) ([]PendingChunk, error)
	ListPendingChunksOf(ctx context.Context, conceptID int64, model string) ([]PendingChunk, error)
	ListChunksOf(ctx context.Context, conceptID int64, after, limit int, model string) ([]ChunkSummary, error)
	FillTextNorm(ctx context.Context, after string, limit int, opts ...SendOption) (made int, last string, more bool, err error)
	CountChunksWithoutNorm(ctx context.Context) (int, error)
}

// Concepts is a concept's row: read, written under its options, taken to the trash and brought back, and the hashes an import compares. Its types: types.go (Concept, ConceptWrite, WriteOptions, UpsertConceptResult), trash.go.
type Concepts interface {
	GetConcept(ctx context.Context, bundleID, path string) (*Concept, error)
	GetConceptOf(ctx context.Context, b *Bundle, path string) (*Concept, error)
	// StoredConceptOf is the concept as it stands under its path, live or in the trash — the pre-read of a write
	// alone, since a write of a path in the trash makes it live again. No other read sees a concept in the trash:
	// everywhere else it answers as an unknown one, as here when nothing stands under the key.
	StoredConceptOf(ctx context.Context, b *Bundle, path string) (*Concept, error)
	// NearestPaths answers the paths of a bundle's concepts nearest to a path, most similar first and then by
	// path, at most n. Every concept of the bundle is a candidate, a deprecated one and a Task among them, and
	// nothing of a concept is read but its path, as it is stored. A path unlike any answers none (nil): the
	// similarity must stand above a floor. n at or below zero, and an empty path, answer none.
	NearestPaths(ctx context.Context, bundleID, path string, n int) ([]NearPath, error)
	// NearestPrefixes answers the folders of the bundle nearest to a prefix, most similar first and then by
	// count and by the folder, at most n, each with the number of the bundle's concepts under it — every
	// concept counts, a deprecated one and a Task among them, and nothing is read but paths. A folder is a
	// path's beginning up to a slash, at every depth. A prefix at least one concept's path starts with answers
	// none (nil): it is no wrong prefix. A prefix unlike any folder answers none: the similarity must stand
	// above a floor. n at or below zero, and an empty prefix, answer none.
	NearestPrefixes(ctx context.Context, bundleID, prefix string, n int) ([]NearPrefix, error)
	DeleteConceptsNotIn(ctx context.Context, bundleID string, paths []string, audit *AuditRow) (gone, kept int64, err error)
	// RestoreConcept brings a concept back from the trash: deleted_at is cleared, the version grows by one, and
	// the audit row is the request's last entry. A path that is not in the trash — an unknown one — is
	// ErrNotFound; a path that is live again answers VersionConflictError; a live lease on it, ErrLeaseHeld. An
	// unknown bundle is ErrNotFound too.
	RestoreConcept(ctx context.Context, bundleID, path string, audit AuditRow) (*Concept, error)
	// TrashConcept puts a concept in the trash — a door's delete: deleted_at is set to the server's clock and
	// the audit row is the request's last entry. ExpectedVersion, when positive, must be the stored version or
	// VersionConflictError answers; a live lease on it refuses, whoever holds it (ErrLeaseHeld). A path that is
	// not there, or is in the trash already, is ErrNotFound, as an unknown one. An unknown bundle is the same.
	TrashConcept(ctx context.Context, bundleID, path string, o WriteOptions, audit AuditRow) (*Concept, error)
	// ListTrash lists a base's trash — the concepts in it, the newest deletion first — after the cursor, at most
	// limit rows (TrashPageLimit when none is named); Next is empty when no row stands after the page. An unknown
	// bundle has none.
	ListTrash(ctx context.Context, bundleID string, after TrashCursor, limit int) (TrashPage, error)
	// PurgeTrash purges for good, in the database, at most limit concepts in the trash whose delete is older than
	// before (TrashPurgePage when none is named), the oldest first: their chunks, their links and their versions go
	// with them, and each writes its audit row — the action, the bundle, its path and its version — in the same
	// request, so a refused row takes the purge back with it. A concept a live lease sits on is never purged,
	// whoever holds it: it is counted held and waits for the pass after the lease runs out. A base moved to a
	// database of its own is left to that database. The audit log, the journal and the query log keep their rows.
	// more says the page came back full: concepts older than before may still stand. freed names the hashes in
	// the file store the gone concepts' assets cited, read in the same request: the bytes go after the row, by the
	// service, once no database cites them (TrashPurge).
	PurgeTrash(ctx context.Context, before time.Time, limit int, audit AuditRow) (TrashPurge, error)
	MissingConcepts(ctx context.Context, bundleID string, paths []string) (missing, native []string, total int, err error)
	UpsertConcept(ctx context.Context, c *Concept, actor string) (UpsertConceptResult, error)
	UpsertConceptIn(ctx context.Context, c *Concept, b *Bundle, actor string, o WriteOptions) (UpsertConceptResult, error)
	// UpsertConceptsIn is UpsertConceptIn for a list: every concept in ONE transaction, each under the options of
	// its own write. refused is the place in the list of the write whose answer the error is (−1 when none).
	UpsertConceptsIn(ctx context.Context, ws []ConceptWrite, b *Bundle, actor string) (res []UpsertConceptResult, refused int, err error)
	ImportBases(ctx context.Context, conceptIDs []int64) (map[int64]ImportBase, error)
	StoredHashes(ctx context.Context, bundleID string) (map[string]StoredConcept, error)
	UpsertConceptInSeq(ctx context.Context, c *Concept, b *Bundle, actor string, o WriteOptions, opts ...SendOption) (UpsertConceptResult, error)
}

// Listings is the listings of a base: its concepts by slug, by prefix, by type and by a filter, its tree. Its types: listings.go (ConceptSummary), tree.go.
type Listings interface {
	ListConcepts(ctx context.Context, slug, prefix string, includeNotCurrent bool) ([]ConceptSummary, error)
	ListConceptsPage(ctx context.Context, slug, prefix, after string, where map[string]string, limit int, includeNotCurrent bool) ([]ConceptSummary, error)
	// ListConceptPaths names the live concepts a filter keeps, in path order, and how many it keeps in all: rows are the
	// first limit of them (under one, every one), count every one — each with the version it stands at, its status and
	// its type, what a write of the listing carries and checks. The filter is the searches' own statement on the
	// concept's row, the stale filter included; Statuses asks it for concepts by status, under IncludeNotCurrent the
	// deprecated ones. A Task is never among the rows. The bundle asked for and the token's restriction hold as in
	// every search mode: a bundle outside it keeps nothing.
	ListConceptPaths(ctx context.Context, f *Filter, limit int) (rows []PathRow, count int, err error)
	// BundleTree is one read of a bundle's tree: for the folder prefix of the query — and the levels under it, up to
	// its depth — every path prefix a document stands under, with the count of those documents and the sum of their
	// bytes, the first page of them in path order and the cursor of the page after. A document is what the default
	// listing shows: a live concept of a current status, never a Task. A document's bytes are its content's, as the
	// database holds it; an asset's are its row's size. One statement over the bundle's own keys: a bundle that is
	// not there answers no row. The bundle asked for and the token's restriction hold as on every read by a slug —
	// the service's one check before the store is asked.
	BundleTree(ctx context.Context, slug string, q TreeQuery) (*Tree, error)
	// BundleMap is one read of a bundle's map: the root and the folders under it, down to the depth asked
	// (MapDepth by the service; 1 to TreeMaxDepth), each with the count of the documents under it, their
	// types and the day of the last write among them — the rows by depth, then in path order, at most
	// TreeLimit of them. A document is counted as the tree counts one. One statement over the bundle's own
	// keys: a bundle that is not there answers no row. The restriction by base holds as on BundleTree.
	BundleMap(ctx context.Context, slug string, depth int) (*Map, error)
	ListConceptsByType(ctx context.Context, slug, typ string, q TypedQuery) ([]TypedConcept, error)
	ListConceptContents(ctx context.Context, slug string) ([]ConceptContent, error)
}

// Links is the links between concepts: the graph, a concept's neighbours, the relink of a bundle, the counts and the meta of a listing's row. Its types: graph.go, linkers.go, listing_meta.go, relink.go, types.go (LinkInput, Neighbor, LinkDirection, LinkPos, DependencyEdge).
type Links interface {
	BundleGraph(ctx context.Context, bundleID string, opts GraphOptions) (nodes []GraphNode, links []GraphLink, near []GraphNearEdge, err error)
	ListNeighbors(ctx context.Context, conceptID int64) ([]Neighbor, error)
	// ListLinks is one page of a concept's links after a position, with how many the direction names
	// before the page.
	ListLinks(ctx context.Context, conceptID int64, dir LinkDirection, after *LinkPos, limit int) (rows []Neighbor, total int, err error)
	// LinkersTo lists the live concepts whose edges reach the concept — each once by the kind of its edge, in path order
	// then by kind — with their files: who names it, for a rename that carries every link to it.
	LinkersTo(ctx context.Context, conceptID int64) ([]Inbound, error)
	ListDependsOn(ctx context.Context, conceptIDs []int64) ([]DependencyEdge, error)
	RelinkBundle(ctx context.Context, slug, path string, linksOf func(RelinkSource) ([]LinkInput, error), opts ...SendOption) (edges int, err error)
	CountLinks(ctx context.Context, bundleID string) (int, error)
	// ConceptMeta reads the tags and the time of the last change of the concepts named by their keys (`slug/path`):
	// one row for each that stands and is not in the trash. One request for a whole page, whatever its size.
	// No keys is no statement: an empty answer.
	ConceptMeta(ctx context.Context, keys []string) ([]ConceptMeta, error)
	// LinkCounts reads how many links each concept named by its keys has, both ways — an edge that leaves it and one
	// that reaches it, to a concept that is not in the trash —; a concept without links is a row of zero, and a key
	// that is not there answers no row. One request. No keys is no statement: an empty answer.
	LinkCounts(ctx context.Context, keys []string) ([]LinkCount, error)
}

// Search is the searches over one filter (the vectors', the words', the similar, the literal, the grep) and the switch of the words' normalisation. Its types: types.go (Filter, StaleFilter, Hit), literal.go.
type Search interface {
	SearchGrep(ctx context.Context, needle string, f *Filter, limit int) ([]Hit, error)
	EnsureSubstring(ctx context.Context) error
	// The dual index of the words — the arm `dual-token` of `capsa eval run --arm` alone makes it and reads it;
	// no search of the product does. EnsureDualWords makes the column and the index where the database has
	// none; FillDualWords makes every chunk's dual words, page by page, and answers how many it set;
	// SearchFTSDual ranks the chunks by the dual words of the query, BM25 over the same filter — the token's
	// restriction holds as on every read. Each is refused where the normalisation (CAPSA_FTS_NORM) is off.
	EnsureDualWords(ctx context.Context) error
	FillDualWords(ctx context.Context) (int, error)
	SearchFTSDual(ctx context.Context, text string, f *Filter, limit int) ([]Hit, error)
	// TermDocs answers how many chunks the word search's index holds and how many of them hold each term asked —
	// the terms as the index's normaliser made them; a term of nobody is absent. Refused where the normalisation
	// is off.
	TermDocs(ctx context.Context, terms []string) (int, map[string]int, error)
	// IndexWords is a text as the index's words: normalised by the store's normaliser, apart by spaces. Nil where
	// the normalisation is off.
	IndexWords(text string) []string
	SearchLiteral(ctx context.Context, slug string, q LiteralQuery, f *Filter, skip LiteralPos, limit int) (*LiteralPage, error)
	SetNormalisedWords(on bool)
	SearchVector(ctx context.Context, query []float32, f *Filter, limit int) ([]Hit, error)
	SearchFTS(ctx context.Context, text string, f *Filter, limit int) ([]Hit, error)
	// SearchSimilar answers when the word search answers no row: the chunks nearest to the text by trigram
	// similarity, over the normalised words and the same filter. Nil when the normalisation (CAPSA_FTS_NORM) is
	// off, when the text names no term, or for a bundle outside the token's restriction. No row is nil, not an
	// error: the caller answers that nothing was found.
	SearchSimilar(ctx context.Context, text string, f *Filter) ([]Hit, error)
	// SearchFTSAsWritten is the word search's standby, asked when SearchFTS answers no row: BM25 over a chunk's text
	// as written — the plain index — with the text as written, over the same filter. A word the normaliser cannot cut is
	// found here alone. Nil without a statement when the normalisation (CAPSA_FTS_NORM) is off — the plain index is
	// the search itself then —, when the word search read the text (a chunk waits for its normalised words), when the
	// text names no term, or for a bundle outside the token's restriction. No row is nil, not an error. The score is
	// the plain index's own: it is never merged with the normalised words' — the two are not one measure.
	SearchFTSAsWritten(ctx context.Context, text string, f *Filter, limit int) ([]Hit, error)
	// RefreshSearchStatistics runs ANALYZE of the tables whose statistics the plans of the two searches read:
	// one statement a table, awaited. A role that owns no table and is no member of pg_maintain is answered
	// as ErrAnalyzeDenied: the caller says so and does not fail what it had done.
	RefreshSearchStatistics(ctx context.Context) error
}

// Near is the near edges made from the stored vectors: the pass, a concept's edges, how many wait, and the pairs of near
// documents of a base by pages. Its types: near.go (NearEdge, NearPair).
type Near interface {
	NearPass(ctx context.Context, model, after string, limit int) (made int, next string, err error)
	NearOf(ctx context.Context, conceptID int64, model string, limit int) (edges []NearEdge, pending bool, err error)
	CountNearWaiting(ctx context.Context) (int64, error)
	NearPairs(ctx context.Context, q NearPairsQuery) (*NearPairsPage, error)
}

// Pulse is the ticks of the change feed and of the query log over a window. Its types: pulse.go (ChangeTick, QueryTick).
type Pulse interface {
	ChangeTicks(ctx context.Context, since time.Time, bundleIDs []string, atRows int) (out []ChangeTick, cut bool, err error)
	QueryTicks(ctx context.Context, since time.Time, bundleIDs []string, atRows int) (out []QueryTick, cut bool, err error)
}

// QueryLog is the query log: a search written, read, folded and pruned. Its types: types.go (QueryLogEntry, QueryStats), querylog_misses.go, querylog_pages.go.
type QueryLog interface {
	QueryLog(ctx context.Context, tokenID, tool, query, bundleID, mode string, latency time.Duration, results int, topScore *float32, hits []string, marks *QueryLogMarks, opts ...SendOption) error
	// BestScores is, by base, the best scores of the logged searches of one mode over [since, the read): the
	// rows that answered a row and not by the nearest words. A base is the key — "" the searches of every
	// base, a base of its own — and the scores stand in no order of their own. The rows are read and never
	// the fold's counters, which keep sums and no score: a folded row is still a row, until the prune takes it.
	BestScores(ctx context.Context, since time.Time, mode string) (map[string][]float32, error)
	// QueryMisses is the list of what the agents asked and did not find over the window [from, until), in the
	// given bundles — none given, every bundle — after a cursor (the zero one: from the first row), at most
	// limit rows: the empty lines first, then the most asked, the newest asked, by the query. Both ends bound
	// the counts and the page alike: the window is the first page's read's on every page.
	QueryMisses(ctx context.Context, from, until time.Time, bundleIDs []string, after *QueryMissCursor, limit int) (*QueryMisses, error)
	RecentQueries(ctx context.Context, limit int) ([]QueryLogEntry, error)
	QueriesBefore(ctx context.Context, before int64, tool, mode string, limit int) ([]QueryLogEntry, error)
	QueryByID(ctx context.Context, id int64) (QueryLogEntry, error)
	QueryStats(ctx context.Context) ([]QueryStats, error)
	FoldQueryLog(ctx context.Context, limit int, now time.Time) (int, error)
	PruneQueryLog(ctx context.Context, before time.Time, limit int) (int, error)
}

// statistics is the counts of the days the console reads: the recent documents, the trends, the freshness. Its types: recent.go, trends.go, freshness.go.
type statistics interface {
	// RecentConcepts is the documents first written since the time, over the live concepts of the given bundles —
	// none given, every bundle: the count by bundle, and the newest limit of them, the newest first. A Task is
	// not a document, and a concept in the trash is not counted.
	RecentConcepts(ctx context.Context, since time.Time, bundleIDs []string, limit int) (*RecentConcepts, error)
	// Trends counts, over two windows back to back, the events of each — the documents first written, the change
	// feed's rows, the searches that found nothing — and reads the states at each window's end — the live documents
	// and the live bundles —, over the given bundles, none given every bundle. One statement answers every count,
	// each from a column that carries its time.
	Trends(ctx context.Context, w TrendWindow, bundleIDs []string) (*TrendsCounts, error)
	// Freshness counts, by base, the live documents of the given bundles — none given, every bundle — as they stand
	// at now: every one, those past their stale_after and those whose stale_after is malformed, apart. One
	// statement answers every count.
	Freshness(ctx context.Context, now time.Time, bundleIDs []string) ([]FreshnessCounts, error)
}

// Journal is the journal of the calls: one row written, a page read, the oldest pruned — and one page of a base's reads, grouped by the callers that read its documents or by the documents and their readers. Its types: journal.go (JournalEntry, JournalFilter, JournalReadsQuery, JournalReadsPage).
type Journal interface {
	// Journal writes one call of the journal: identifiers alone, no counter and no audit row. JournalPage reads
	// the rows after a cursor, oldest first, of the kind, the token and the bundle named, and the head;
	// PruneJournal deletes the oldest rows before a time.
	Journal(ctx context.Context, e JournalEntry, opts ...SendOption) error
	JournalPage(ctx context.Context, since int64, limit int, kind, tokenID, bundle string) (rows []JournalEntry, head int64, hasMore bool, err error)
	// JournalPageIn is JournalPage narrowed besides by a JournalFilter — the calls of one account and of the bases
	// named, a session's own rows and the rows of the bases it owns — in the one statement.
	JournalPageIn(ctx context.Context, since int64, limit int, f *JournalFilter) (rows []JournalEntry, head int64, hasMore bool, err error)
	PruneJournal(ctx context.Context, before time.Time, limit int) (int, error)
	// FoldJournal sums at most limit of the journal's rows a tool wrote — the oldest after the fold's watermark, and
	// older than the grace — into the ledger of the answers' bytes, a row a day, a tool, a token and a bundle, and
	// answers how many it took. The retention's pass sums what it deletes before it deletes it, so no row leaves
	// unfolded. AnswerLedger is the ledger's rows of the days asked, the journal's unfolded rows summed with them.
	FoldJournal(ctx context.Context, limit int, now time.Time) (int, error)
	AnswerLedger(ctx context.Context, since time.Time, tokenID, bundle string) ([]AnswerRow, error)
	// JournalReads is one page of a base's reads from the journal: the callers that read its documents — or, by
	// ReadsByDocument, the documents and their readers — a row a group, the most reads first, then the latest,
	// then the id; one with no read is last. Only a call that named the base, carries a concept's key and was
	// answered counts — as the journal screen classes an answer. One statement; no content is read.
	JournalReads(ctx context.Context, q JournalReadsQuery) (*JournalReadsPage, error)
}

// Versions is a concept's versions listed, read and pruned, and the bases of the concepts an import reads. Its types: versions.go (VersionSummary, ImportBase, StoredConcept), types.go (Version).
type Versions interface {
	// PruneVersions deletes at most limit versions that stand under keep — every concept's newest keep versions
	// stay — and answers how many it took. keep under 1 deletes nothing.
	PruneVersions(ctx context.Context, keep, limit int) (int, error)
	ListVersions(ctx context.Context, conceptID int64) ([]Version, error)
	ListVersionsPage(ctx context.Context, conceptID int64, before, limit int) ([]VersionSummary, error)
	GetVersion(ctx context.Context, conceptID int64, n int) (*Version, error)
}

// life is the store's life in a process: the wake it answers a write with, its connections closed, its database asked, the sends it kept. Its types: send.go (ResendStats).
type life interface {
	SetWake(s *feedsignal.Signal)
	// Close releases the store's connections to the database: a process's end.
	Close() error
	// Ping asks the store's database for one answer: the door's own probe, /readyz and a start's wait answer it.
	Ping(ctx context.Context) error
	Resends() ResendStats
}

// Tasks is a task's lease, its notes and its rank. Its types: types.go (TaskLease, ClaimedTaskRow, StaleTask, AnnouncedLease), task_notes.go, task_rank.go, tasks.go.
type Tasks interface {
	ExpireTaskLeases(ctx context.Context, limit int) ([]StaleTask, error)
	// AnnounceTaskLeases is the janitor's announcement: up to limit live leases — in_progress, not ran out — with a
	// third of the lease's length or less left and not announced get their stamp, and the audit row audit names — its
	// action ActionTaskLeaseSoon — in the same transaction, one row a lease. third is a third of the lease's length:
	// of the setting a claim is made under (CAPSA_TASK_LEASE_SECONDS), the service's to pass — never a third of the
	// time since the claim, which a renewal leaves behind while it moves the lease's end. The stamp and the row
	// stand or fall together: a row that cannot be written leaves every stamp of the request unset. A lease
	// renewed or taken again since the read is not announced. Answers the leases announced.
	AnnounceTaskLeases(ctx context.Context, limit int, third time.Duration, audit AuditRow) ([]AnnouncedLease, error)
	GetTaskLease(ctx context.Context, conceptID int64) (TaskLease, bool, error)
	ListTaskLeases(ctx context.Context, bundleID string) ([]TaskLease, error)
	// AddTaskNote appends a note to the task's journal and writes its audit row, in one transaction, under the lease rule of a put: the holder
	// notes freely, and a lease of another token, ran out or not, refuses the note with ErrLeaseHeld. A note by the holder of a live
	// lease renews it in that transaction, to now + lease — a worker that notes is alive — and answers the lease with renewed; a lease
	// of 0, or a writer that holds no live lease of the task, renews nothing. No version is written.
	AddTaskNote(ctx context.Context, conceptID int64, tokenID, text string, lease time.Duration, audit AuditRow, b *Bundle, path string) (TaskNote, TaskLease, bool, error)
	ListTaskNotes(ctx context.Context, conceptID, before int64, limit int) ([]TaskNote, error)
	CountTaskNotes(ctx context.Context, conceptIDs []int64) (map[int64]int, error)
	TaskNoteHeads(ctx context.Context, conceptIDs []int64) (counts map[int64]int, heads map[int64]TaskNote, err error)
	ClaimNextReadyTaskIn(ctx context.Context, b *Bundle, prefix, account, tokenID string, who Claimant, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error)
	// CountReadyTasksIn counts the ready tasks of the bundle under the prefix by the queue's rule — what ClaimNextReadyTaskIn
	// hands out, a task whose lease is live aside. A read of its own, in no transaction: the count of a moment.
	CountReadyTasksIn(ctx context.Context, b *Bundle, prefix, account string) (int, error)
	FillTaskRanks(ctx context.Context) (filled int, err error)
	SetTaskRank(ctx context.Context, conceptID, rank int64, tokenID string, audit AuditRow, b *Bundle, path string) error
	// RenumberTaskRanks spreads ranks as the token that calls it: the rows are taken FOR UPDATE first and the lease rule
	// of a put is judged on them, so a task another token's lease holds, ran out or not, refuses the renumber whole with
	// ErrLeaseHeld naming the holder and the task, and nothing is written.
	RenumberTaskRanks(ctx context.Context, tokenID string, ranks []TaskRank) (written int, err error)
	ClaimTaskRowBy(ctx context.Context, conceptID int64, tokenID string, who Claimant, lease time.Duration, opts ...SendOption) (ClaimedTaskRow, bool, error)
	// RenewTaskLease and ReleaseTaskLease hold the base's registry row, found by the base's id, for their
	// transaction: one whose base moved answers ErrMoved and writes nothing, for the caller to send it to the
	// base's database.
	RenewTaskLease(ctx context.Context, baseID string, conceptID int64, tokenID string, lease time.Duration) (TaskLease, bool, error)
	ReleaseTaskLease(ctx context.Context, baseID string, conceptID int64, tokenID string) (bool, error)
}

// Files is a base's files, the blobs and the assets: stored, read, counted, fetched on demand, stamped by a picture's pass, and the bound of a blob's write. Its types: blobs.go, assets.go, types.go (ConceptContent).
type Files interface {
	// PutBlob stores a file of a base as it is given: the next size bytes of r, under their SHA-256 — 64
	// lower-case hex characters — and the media type the client gives them with. One write, one transaction,
	// with its audit row (nil: none). Nothing of the blob is held whole, whatever its size. The bound
	// (SetFileMax) is asked of the size before a byte is written, and a blob over it is refused whole
	// (ErrBlobTooLarge); bytes that are not what their hash names, or a stream that ends before its size,
	// are refused whole too (ErrBlobHash). The same bytes of the same base again answer the row that stands and
	// read nothing of r. A base whose row does not stand is ErrNotFound; one that moved is ErrMoved.
	PutBlob(ctx context.Context, b *Bundle, sha256 string, size int64, mediaType string, r io.Reader, audit *AuditRow) (*BlobMeta, error)
	// BlobMeta answers a blob's row without its bytes. An unknown blob of the base is ErrNotFound.
	// PutBlobConcept is PutBlob and one concept's write in ONE transaction: the file, the concept with what hangs
	// under it and its own audit row land together, or nothing of them does — a concept its options refuse takes
	// the file back with it, its audit row among it. The blob is PutBlob's (the same bytes again answer the row
	// that stands and read nothing of r) and the concept is UpsertConceptIn's, under the options of its own
	// write. One round: a concept that moved on under an unchecked write answers VersionConflictError, and the
	// caller sends the whole write again. The write's handoff is asked before a byte is read.
	PutBlobConcept(ctx context.Context, b *Bundle, sha256 string, size int64, mediaType string, r io.Reader, audit *AuditRow, w ConceptWrite, actor string) (*BlobMeta, UpsertConceptResult, error)
	BlobMeta(ctx context.Context, b *Bundle, sha256 string) (*BlobMeta, error)
	// GetAsset answers the row of the assets under a concept's path — the concept live and of the type
	// Asset; a concept in the trash, an unknown path and a concept with no row answer ErrNotFound alike.
	// AssetsWaiting answers one page of the assets whose state waits (pending, failed), by their next
	// attempt and their id, after the cursor (nil: the first row), at most limit rows (AssetPageLimit
	// when none is named). The row itself is written by the concept's write alone (WriteOptions.Asset).
	GetAsset(ctx context.Context, b *Bundle, path string) (*Asset, error)
	AssetsWaiting(ctx context.Context, after *AssetCursor, limit int) ([]Asset, error)
	// CountAssetsUnread is how many assets of the database stand at read with no chunk — a format no
	// reader took: stored with its facts alone. CountImagesUnembedded is how many carry a picture's
	// chunk, of an empty text, with no vector: made by a multimodal model, not a text's. Both are of the
	// whole database, and a concept in the trash is not counted.
	CountAssetsUnread(ctx context.Context) (int64, error)
	CountImagesUnembedded(ctx context.Context) (int64, error)
	// CountImagesUnembeddedBy is the same count by the reason the pass wrote (Asset.Unembedded), "" for a picture
	// the pass has not judged — over the pictures pending for model, by the rule of the chunks beside the
	// adoption's flag, as their page lists them: a vector another model made is a picture without one for this
	// model, and a picture this model judged — refused, type, no_bytes — is none: asked once, it is not asked again
	// until the model changes. A status read: nothing is written and the model is not adopted. The pictures' own pass:
	// ListPendingImagesAfter answers one page of the chunks of an empty text pending for model — the model adopted
	// first as the text's page adopts it, so a vector at another width under the model's own identity waits too;
	// never by the asset's state, so a model that takes pictures lists what a model without the capability left,
	// and a picture the model itself judged is left out until another model asks —
	// after the chunk key, at most limit rows (no limit when 0), in the order of the key. SetImageVector is the
	// pass's one write: the chunk ord takes its vector under the concept's version, with the model that made it, as
	// SetChunkEmbeddings stores a text's, and in the same transaction the asset is stamped embedded, the reason
	// cleared — only where the chunk took the vector: never a count under what was committed, never a stamp on a
	// replacement; false when the chunk took nothing (a concept rewritten meanwhile, a chunk no longer pending).
	// SetAssetUnembedded puts it at embedded with the reason, for the model whose pass judged it, and no stamp, only
	// while the concept stands at version — its row held FOR SHARE from the read of the version to the commit, as
	// the stamp's is, so a write of the concept in flight stands first and the pass's write finds the asset's row as
	// the version's; a judgement of a revision the concept left is not written, and one that stands as it is written
	// again is no change; a judgement that comes late, after the model's own vector stands on the picture — a second
	// pass listed it before the first stored — writes nothing, the picture being no longer pending for the model;
	// a vector another model made stays, never ranked, pending until it is made again. MarkImagesUnembedded does
	// the same for every picture of the
	// database pending for model, and answers how many rows it changed. None writes an audit row.
	CountImagesUnembeddedBy(ctx context.Context, model string) (map[string]int64, error)
	ListPendingImagesAfter(ctx context.Context, limit int, model string, after ChunkKey) ([]PendingImage, error)
	SetImageVector(ctx context.Context, conceptID int64, version int, model string, ord int, vec []float32) (bool, error)
	SetAssetUnembedded(ctx context.Context, conceptID int64, reason, model string, version int) (bool, error)
	MarkImagesUnembedded(ctx context.Context, model, reason string) (int64, error)
	// AssetFetched is a fetch on demand's write: the sha256 of the asset under a concept's path and its state at
	// read, under the source hash the asker read (source; "" a row that had none), the hash the asker read
	// (expect; "" a row that had none), the size and the modified time the asker read and the state pending —
	// one guarded statement, as a cursor is: false when the row is no longer as it was read — another ask
	// having fetched it first, or a write having set the row anew under the ask: another source hash, or, where
	// the source gives none, another size or modified time; the ask's bytes are not that row's —, and the audit
	// row it is given is written only where it landed. An unknown path is ErrNotFound.
	AssetFetched(ctx context.Context, b *Bundle, path, source, expect, sha256 string, size int64, modified *time.Time,
		audit AuditRow) (bool, error)
	AssetByExternal(ctx context.Context, connectionID int64, externalID string) (*Asset, string, int, error)
	// ListAssets answers one page of a base's assets whose concept is live, the newest row first by its id, after
	// the cursor — the listing of the console's page of a base's files (docs/files.md §6): a row beside its
	// concept's path, one row more than the limit saying whether a page stands after it. The query's state and
	// connection narrow the page; neither names none.
	ListAssets(ctx context.Context, b *Bundle, q AssetListQuery, after *AssetListCursor, limit int) (*AssetListPage, error)
	// GetBlob answers a blob's bytes as they were written — a stream over the driver's binary COPY of the row,
	// never the bytes held whole — beside its row. The caller closes the stream, and the connection it reads on
	// goes back then: a stream left open holds one. A blob cut short of its size, or a stream not of the row,
	// ends in an error and never in a quiet end. An unknown blob of the base is ErrNotFound.
	GetBlob(ctx context.Context, b *Bundle, sha256 string) (*BlobMeta, io.ReadCloser, error)
	// CountBlobs answers how many blobs the database holds and their bytes: two counts, for the statistics.
	CountBlobs(ctx context.Context) (BlobSizes, error)
	// MoveBlobs is one page of the pass that moves the bytes of the blobs still carrying them in the column to the
	// file store: the rows in key order after the cursor (nil: the first), at most limit of them. A row is the
	// bytes read, Put to the store by the sum — the size and the hash checked as the store checks them — and ONE
	// statement; a row that fails stands as it was and is named in the answer, and the cursor moves past it. With
	// no file store set nothing moves and the answer counts what waits. A page of nothing (limit zero or less) is
	// nothing. The pass — the pages from the first row to one that is not full — writes ONE audit row at its end
	// (blob.move: moved, left, complete), when it moved a row; the audit given names the actor. What a page moved
	// stands if a later row fails: the cursor stays where it reached, and a pass taken up there goes on.
	MoveBlobs(ctx context.Context, after *BlobCursor, limit int, audit *AuditRow) (*BlobMove, error)
	// CountBlobsWaiting answers how many blobs of this database still carry their bytes in the column, waiting for
	// the pass — every blob where no file store is set. A count alone: nothing is read or written.
	CountBlobsWaiting(ctx context.Context) (int64, error)
	// SetFileMax is the bound of a blob's write, in bytes: CAPSA_FILE_MAX_MB as the configuration reads it.
	// Zero or below is the store's default (DefaultFileMax). Called before the first write.
	SetFileMax(bytes int64)
	// SetFileStore is Store.SetFileMax's neighbour: the file store of the installation, where a blob's bytes go
	// by their hash — as an asset's do — and its row is written with no bytes in the column; nil, and they stay in
	// the column as they always did. A read answers the same bytes from either place. Called before the first write.
	SetFileStore(fs BlobFileStore)
	// CitedHashes answers, of the hashes given, those a row of this database cites in the file store: an asset's
	// (assets.sha256) or a Document's source moved there (blobs.sha256 with no bytes in the column). A hash
	// nothing cites here may be cited in another database — the service asks every one before the file store's
	// Delete. An empty list is an empty answer and no statement.
	CitedHashes(ctx context.Context, hashes []string) ([]string, error)
	// HashesOfBase is every hash a base's rows cite in the file store, each once: its assets' and its Documents'
	// sources moved there — what the base's deletion frees in this database. A base of another database answers
	// none here: its rows are where it lives.
	HashesOfBase(ctx context.Context, b *Bundle) ([]string, error)
}

// Connections is the connections, a folder of a provider a bundle's files are followed by, and the assets a pass reads by the provider's id. Its types: connections.go (Connection, ListingPage, AbsentAsset).
type Connections interface {
	// The connections — a folder of a provider one bundle's files are followed by (docs/files.md §4). The doors'
	// writes — CreateConnection, UpdateConnection, DeleteConnection — take their audit row and write it last, in
	// the write's own transaction; a view answers the row without the secret (Connection) and the secret is read by
	// ConnectionSecret alone. ListConnections answers a bundle's rows by id, ConnectionsDue a page of the active
	// ones whose next pass is due, by next_pass_at and id, at most limit rows (ConnectionPageLimit when none is
	// named). The pass's writes: ConnectionSynced moves the cursor under the cursor the pass read — one guarded
	// statement, false when the row is no longer there to move — and writes the audit row it is given only where
	// it landed; a page of a listing (ListingPage) grows the listing's number where it is the listing's first and
	// marks the files it names with it, in the same statement's transaction, only where it landed;
	// ConnectionAbsent answers a page of the assets a whole listing did not name — the connection's, not gone
	// and their mark not the number, or gone with its concept still live whatever its mark (the deletion not
	// whole, asked again) — the
	// number the pass saw, listing: where the connection's number is another, the
	// listing was begun again under the pass and no row is its — by their id past after, at most limit rows;
	// ConnectionReconciled ends a pass that took a page of the absent away, under the number the pass saw: ErrNotFound
	// where the connection's number is another — nothing of the pass is reconciled — the number stands and the
	// connection is due at once where one is absent still, else the number is cleared and after with it — the
	// audit row it is given is written last, in the same transaction. after is where the next pass asks the absent
	// from: the id of the last asset the turn looked at, kept on the row where one is absent still; 0 — from the
	// head — where the turn reached the end, so the refused are asked again on the next round. A listing's first
	// page and another root stand it at the head beside the number;
	// ConnectionFailed grows the failures in a row and moves the next pass by the delay;
	// ConnectionRefused marks a credential the provider refused; ConnectionDue is a hand's «sync now», the next
	// pass at once; WakeConnections is a provider's notification — the active ones among the ids due at once, in
	// one statement, no audit row and no cursor written; ConnectionsOfProvider answers the active connections
	// of one provider, by id — the candidates a notification verifies before it names any. AssetByExternal is
	// the asset a connection knows by the provider's id of the file, with its concept's path and version —
	// what a pass finds a change by.
	CreateConnection(ctx context.Context, c *Connection, secret string, audit AuditRow) (*Connection, error)
	UpdateConnection(ctx context.Context, id int64, c *Connection, secret string, audit AuditRow) (*Connection, error)
	DeleteConnection(ctx context.Context, id int64, audit AuditRow) error
	ListConnections(ctx context.Context, bundleID string) ([]Connection, error)
	GetConnection(ctx context.Context, id int64) (*Connection, error)
	ConnectionSecret(ctx context.Context, id int64) (string, error)
	ConnectionsDue(ctx context.Context, now time.Time, limit int) ([]Connection, error)
	ConnectionSynced(ctx context.Context, id int64, from, cursor string, next time.Time, audit *AuditRow, listing *ListingPage) (bool, error)
	ConnectionAbsent(ctx context.Context, id int64, listing int, after int64, limit int) ([]AbsentAsset, error)
	ConnectionReconciled(ctx context.Context, id int64, listing int, after int64, audit *AuditRow) error
	ConnectionFailed(ctx context.Context, id int64, delay time.Duration) error
	ConnectionRefused(ctx context.Context, id int64) error
	ConnectionDue(ctx context.Context, id int64) error
	WakeConnections(ctx context.Context, ids []int64) (int, error)
	ConnectionsOfProvider(ctx context.Context, provider string) ([]Connection, error)
}

// Tokens is the tokens, with the cursors of their webhooks. Its types: types.go (Token, WebhookCursor, TokenWebhook, TokenAccount).
type Tokens interface {
	CreateToken(ctx context.Context, name, hash, prefix string, scopes, bundleIDs []string, audit *AuditRow) (*Token, error)
	CreateTokenWithGroups(ctx context.Context, name, hash, prefix string, scopes, bundleIDs, toolGroups []string, audit *AuditRow) (*Token, error)
	// CreateTokenWithExpiry is CreateTokenWithGroups with the token's life: expiresAt nil is no expiry.
	CreateTokenWithExpiry(ctx context.Context, name, hash, prefix string, scopes, bundleIDs, toolGroups []string, expiresAt *time.Time, audit *AuditRow) (*Token, error)
	// CreateTokenFor is CreateTokenWithExpiry made for an account: userID names it in the row, and the token's
	// rights are cut to the account's at every read. An empty userID is the installation's token. A userID that
	// names no account is refused by the row's reference, and nothing is written.
	CreateTokenFor(ctx context.Context, userID, name, hash, prefix string, scopes, bundleIDs, toolGroups []string, expiresAt *time.Time, audit *AuditRow) (*Token, error)
	// GetTokenByHash is the one read of a request with a bearer token: the token, and in the same statement
	// the account it is made for as it stands there (Token.Account; nil on the installation's token).
	GetTokenByHash(ctx context.Context, hash string) (*Token, error)
	GetTokenByName(ctx context.Context, name string) (*Token, error)
	// GetToken is one token by its id as its row stands — its own columns, the account it is made for among
	// them — and no grant: a right is cut by the service at each request, never read here.
	GetToken(ctx context.Context, id string) (*Token, error)
	ListTokens(ctx context.Context) ([]Token, error)
	RevokeToken(ctx context.Context, id string, audit *AuditRow) error
	ReleaseTokenName(ctx context.Context, id string) (bool, error)
	TouchToken(ctx context.Context, id string) error
	// SetTokenWebhook sets a token's webhook — the address and the signing secret beside it — and puts the delivery
	// at its start: no cursor, no attempt, no failure, while the count of changes given up stays. A live token
	// alone takes one; an unknown id is ErrNotFound. When audit is given its row is written in the same transaction.
	SetTokenWebhook(ctx context.Context, id, url, secret string, audit *AuditRow) (*Token, error)
	// ClearTokenWebhook takes a token's webhook away: the address, the secret and the delivery's state. From then
	// on nothing is posted to it. An unknown id is ErrNotFound; a token with no webhook is left as it is.
	ClearTokenWebhook(ctx context.Context, id string, audit *AuditRow) error
	// WebhookDue lists the live tokens whose webhook is due: an address stands, and no next attempt is set or its
	// moment has passed at now — on the home's log or on any base's. The oldest first. Each token answered carries its
	// cursors, the state on every base's log (Token.WebhookCursors).
	WebhookDue(ctx context.Context, now time.Time) ([]Token, error)
	// WebhookPlaced puts a webhook's cursor at the head of the feed: a webhook with no cursor is placed there by its
	// first pass, so it receives what changes from then on and never the log before it.
	WebhookPlaced(ctx context.Context, id string, cursor int64) error
	// WebhookDelivered records a change delivered: the cursor moves to it, the attempts and the failure are cleared
	// and the status is the receiver's answer.
	WebhookDelivered(ctx context.Context, id string, cursor int64, status int) error
	// WebhookFailed records a post the receiver did not take: the attempts made of the change at the cursor, the
	// status and the moment the failure began — the first one's stands. nextAttemptAt is when the pass comes
	// again; nil is the change given up, and then the cursor moves past it and the count of the given up grows.
	WebhookFailed(ctx context.Context, id string, cursor int64, status, attempts int, nextAttemptAt *time.Time) error
	// WebhookCursorPlaced puts a webhook's cursor on the log of a base in a database of its own at the head of that
	// base's feed: where no cursor stands on that log, the row is made there by its first pass, and nothing is posted
	// from that log before. A token that names no webhook is left as it is — no row is made.
	WebhookCursorPlaced(ctx context.Context, id, database string, cursor int64) error
	// WebhookCursorDelivered records, on that log, a change delivered — as WebhookDelivered does on the home's.
	// The write stands on a token that still names a webhook and a cursor placed on that log; else ErrNotFound.
	WebhookCursorDelivered(ctx context.Context, id, database string, cursor int64, status int) error
	// WebhookCursorFailed records, on that log, a post the receiver did not take — as WebhookFailed does on the
	// home's, the backoff and the given up that log's alone. It stands as WebhookCursorDelivered does.
	WebhookCursorFailed(ctx context.Context, id, database string, cursor int64, status, attempts int, nextAttemptAt *time.Time) error
}

// Usage is the use of the providers: the rows the meter grows and the day's page. Its types: usage.go (UsageRow).
type Usage interface {
	GrowUsage(ctx context.Context, deltas []usage.Delta, opts ...SendOption) error
	// Grow is the usage meter's sink (usage.Sink): the deltas grow their rows. A process binds its meter to the
	// store as this interface, never to one store's concrete type.
	Grow(ctx context.Context, deltas []usage.Delta) error
	UsageRows(ctx context.Context, since time.Time, limit int) ([]UsageRow, error)
}

// ReadCounts is a concept's counts of use: grown by a read, read by id and by path, listed by, the weeks pruned. Its types: reads.go, reads_weekly.go.
type ReadCounts interface {
	// GrowReads adds each delta to the row of its concept and — in the same transaction, under the same guard — to
	// the concept's row of the record of the weeks for the week the caller names, a Monday by WeekStart: the read
	// writes its own week. A delta of nothing makes no row. No audit row, no feed.
	GrowReads(ctx context.Context, deltas []ReadDelta, week time.Time, opts ...SendOption) error
	ConceptReads(ctx context.Context, conceptIDs []int64) (map[int64]Reads, error)
	// PathReads is ConceptReads by the path: the reads of each live concept of the bundle at a path of the list that
	// has a row, by its path — one statement, however many paths are asked. A concept never read, one in the trash and
	// a path of another bundle are absent. No audit row, no counter: nothing is written.
	PathReads(ctx context.Context, bundleID string, paths []string) (map[string]Reads, error)
	ListConceptsByReads(ctx context.Context, slug string, q ReadQuery, after ReadCursor, limit int) ([]ConceptWithReads, error)
	// PruneReadsWeekly deletes the rows of a week before before, and answers how many went.
	PruneReadsWeekly(ctx context.Context, before time.Time) (int, error)
	// ReadsGrowth lists the documents whose reads in the week last — its own row of that week, Use in thousandths —
	// are minReads or more, each beside its own row of the week before where one stands: in the growth's order — the
	// new by their reads, then those with a ratio, the greatest first, then those whose week before is not measured —
	// at most limit, the order taken before the cut. A Task and a concept in the trash are in no row. bundleIDs is
	// the statement's filter. Beside them: whether a row of the record stands, and its first week.
	ReadsGrowth(ctx context.Context, last, before time.Time, minReads, limit int, bundleIDs []string) ([]WeekReads, WeeksStanding, error)
}

// Users is the console's accounts, with their grants and their sessions. Its types: users.go (User, Grant, Member, Hand, Session).
type Users interface {
	CreateUser(ctx context.Context, login, passwordHash string, audit *AuditRow) (*User, error)
	CreateUserAs(ctx context.Context, login, passwordHash, role string, grants []Grant, audit *AuditRow) (*User, error)
	SetUserRole(ctx context.Context, id, role string, audit *AuditRow) error
	SetUserBundles(ctx context.Context, id string, grants []Grant, audit *AuditRow) error
	// SetUserBundleGrant writes ONE grant of one user — a give or a change on one base — never the user's whole
	// list: the grant that stands moves to the level and the groups, and one that does not stand comes in. The same
	// level and the same groups again move nothing and write no row. An owner's hand is refused a grant at owner
	// (ErrOwnerGrant); an administrator's hand moves it. An unknown user, or a base that is not stored, is
	// ErrNotFound. The write and its audit row are one transaction.
	SetUserBundleGrant(ctx context.Context, id string, g Grant, hand Hand, audit *AuditRow) error
	// RemoveUserBundle takes one base off one user, and nothing when the user is not given the base. A grant at
	// owner goes by an administrator's hand alone (ErrOwnerGrant), and a user of role user keeps at least one base
	// (ErrUserNoBundle). An unknown user is ErrNotFound. The write and its audit row are one transaction.
	RemoveUserBundle(ctx context.Context, id, bundleID string, hand Hand, audit *AuditRow) error
	// BundleGrants answers the grants on one base — every user given it, with the level and the tool groups — in
	// login order. A base nobody is given answers an empty list, never a nil one.
	BundleGrants(ctx context.Context, bundleID string) ([]Member, error)
	GetUser(ctx context.Context, id string) (*User, error)
	GetUserByLogin(ctx context.Context, login string) (*User, error)
	ListUsers(ctx context.Context) ([]User, error)
	// SetUserPassword replaces a user's password and ends the user's sessions — in one transaction, under
	// one audit row — unless keepSessions is set. It answers how many sessions ended.
	SetUserPassword(ctx context.Context, id, passwordHash string, keepSessions bool, audit *AuditRow) (int, error)
	SetUserDisabled(ctx context.Context, id string, disabled bool, audit *AuditRow) error
	CreateSession(ctx context.Context, userID, hash string, ttl time.Duration, audit *AuditRow) (*Session, error)
	GetSession(ctx context.Context, hash string) (*Session, error)
	DeleteSession(ctx context.Context, hash string, audit *AuditRow) error
	DeleteUserSessions(ctx context.Context, userID string, audit *AuditRow) (int, error)
	ExpireSessions(ctx context.Context, limit int) (int, error)
}

// Plugins is the plugins' rows. Its types: plugins.go (PluginState).
type Plugins interface {
	// PluginStates answers every plugin's row, by id: the plugins the console has set. A plugin never set stands
	// in no row.
	PluginStates(ctx context.Context) ([]PluginState, error)
	// SetPluginState writes a plugin's row and its audit row in one transaction: the row first, the audit row
	// last, and a row that cannot be written takes the state back with it. The store knows no registry: an id is
	// the service's to check.
	SetPluginState(ctx context.Context, state PluginState, audit AuditRow) error
}

// Review is the marks of the review: the candidates read, a mark written, the marks cleared. Its types: review.go (ReviewCounts, ReviewSource, ReviewMark, ReviewSourceChange).
type Review interface {
	// ReviewSourceChanged answers the candidates of the reason source_changed of one base by path behind after ("" from
	// the first), at most limit, and both counts of the base: Open — how many candidates it still asks about — and
	// Standing — how many marks still stand. A candidate marked for the revisions it stands in is none of the page's.
	ReviewSourceChanged(ctx context.Context, bundleID, after string, limit int) ([]ReviewSourceChange, ReviewCounts, error)
	// ReviewMarkedStanding answers the marks of one base that still stand for the revisions their notes are in — the
	// candidates the open read leaves out, each with its mark — by path behind after ("" from the first), at most
	// limit, and the same counts.
	ReviewMarkedStanding(ctx context.Context, bundleID, after string, limit int) ([]ReviewSourceChange, ReviewCounts, error)
	// SetReviewMark writes a mark of one candidate and its audit row in one transaction: the row first, the audit row
	// last. The note's path must be the base's: ErrNotFound for another. The note's row and every source's row are
	// held for the transaction: a delete or a write of one of them waits for it.
	SetReviewMark(ctx context.Context, m *ReviewMark, audit AuditRow) error
	// ClearReviewMark deletes the mark of the note's path in the base and writes its audit row in the same transaction.
	// A mark that stands in no row is ErrNotFound and writes no row.
	ClearReviewMark(ctx context.Context, bundleID, path string, audit AuditRow) error
}

// EvalCases is the cases of the measure: read, kept, dropped, their results written, and a base's eval paged. Its types: eval_cases.go (EvalCase, EvalCaseResult, EvalCaseResultWrite, EvalCasesQuery, EvalCasesPage).
type EvalCases interface {
	// EvalCases answers the cases of the given bases — none given, every base's — oldest first. The answer is
	// never a nil list.
	EvalCases(ctx context.Context, bundleIDs []string) ([]EvalCase, error)
	// EvalCase answers one case by its id, among the given bases; ErrNotFound for one outside them, as for an
	// id no case has.
	EvalCase(ctx context.Context, bundleIDs []string, id int64) (*EvalCase, error)
	// KeepEvalCase writes a case and its audit row in one transaction: the row first, the audit row last. A
	// repeated save is one case: the same base, question, tool, mode, file and section already standing answers
	// that case, created false, and writes nothing — no audit row.
	KeepEvalCase(ctx context.Context, c *EvalCase, audit AuditRow) (standing *EvalCase, created bool, err error)
	// DropEvalCase deletes the case as it was read and writes its audit row in the same transaction; a case
	// gone meanwhile is ErrNotFound and writes no row.
	DropEvalCase(ctx context.Context, c *EvalCase, audit AuditRow) error
	// SetEvalCaseResults writes one run's result on each case of the base it names, in one transaction, and
	// answers the cases that regressed there: solved at the run before, not solved at this one. A case that
	// stands in no row, or in another base, is left out. The result is a count of use: no audit row.
	SetEvalCaseResults(ctx context.Context, bundleID string, results []EvalCaseResultWrite, at time.Time) (regressed []int64, err error)
	// EvalCasesPage is one page of a base's eval in one read: the base's figures in one aggregate and the page's
	// rows under the bound, in their order — a case that regressed first, then the ones the last run did not
	// solve, then a target gone, then the ones no run answered, then the solved, each by its id —, one rank
	// where a filter names one. The rows carry identifiers alone: the question's text never leaves the store.
	EvalCasesPage(ctx context.Context, q EvalCasesQuery) (*EvalCasesPage, error)
}

// Unwrapper is a store that stands over another and answers the one it wraps. An opener may put a wrapper over the
// store of a base's database — a test's, which counts a call. The wrapper implements Unwrapper, and the store on
// PostgreSQL, where a statement needs its own type (StartOwnBase), follows the wrappers down to it. A wrapper
// without Unwrap is refused as a store that is not the store on PostgreSQL.
type Unwrapper interface {
	Unwrap() Store
}

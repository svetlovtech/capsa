package storetest

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/store"
)

// actionBundleCreate is the audit action of a bundle's creation.
const actionBundleCreate = "bundle.create"

// Core is the suite of the core: bundles, concepts, their versions and chunks, and the one write.
func Core(t *testing.T, newStore factory) {
	t.Helper()

	t.Run("a bundle is created, refreshed and read back", func(t *testing.T) { aBundleIsCreatedRefreshedAndReadBack(t, newStore) })
	t.Run("several writers of one new bundle make one bundle", func(t *testing.T) { severalWritersOfOneNewBundleMakeOneBundle(t, newStore) })
	t.Run("a taken slug is refused by the contract", func(t *testing.T) { aTakenSlugIsRefusedByTheContract(t, newStore) })
	t.Run("a record is changed, and its row is written with it", func(t *testing.T) { aRecordIsChangedAndItsRowIsWrittenWithIt(t, newStore) })
	t.Run("a bundle made names no database of its own", func(t *testing.T) { aBundleMadeNamesNoDatabaseOfItsOwn(t, newStore) })
	t.Run("a concept is stored, read back and listed in path order", func(t *testing.T) { aConceptIsStoredReadBackAndListedInPathOrder(t, newStore) })
	t.Run("a tag named twice comes back twice", func(t *testing.T) { aTagNamedTwiceComesBackTwice(t, newStore) })
	t.Run("a write is refused by its guards, and writes nothing", func(t *testing.T) { aWriteIsRefusedByItsGuardsAndWritesNothing(t, newStore) })
	t.Run("a deleted bundle is gone, with what hung under it", func(t *testing.T) { aDeletedBundleIsGoneWithWhatHungUnderIt(t, newStore) })
	t.Run("the versions of a concept are the newest first", func(t *testing.T) { theVersionsOfAConceptAreTheNewestFirst(t, newStore) })
	t.Run("a page of the versions carries the size, and one opens whole", func(t *testing.T) { aPageOfTheVersionsCarriesTheSizeAndOneOpensWhole(t, newStore) })
	t.Run("the versions say what an import stored last", func(t *testing.T) { theVersionsSayWhatAnImportStoredLast(t, newStore) })
	t.Run("the prune takes back only what an import gave", func(t *testing.T) { thePruneTakesBackOnlyWhatAnImportGave(t, newStore) })
	t.Run("the chunks of one concept are listed with the state of their vectors", func(t *testing.T) { theChunksOfOneConceptAreListedWithTheStateOfTheirVectors(t, newStore) })
	t.Run("the pending chunks of one concept are listed for its write", func(t *testing.T) { thePendingChunksOfOneConceptAreListedForItsWrite(t, newStore) })
	t.Run("a page of concepts comes with its chunks, and the files by their keys", func(t *testing.T) { aPageOfConceptsComesWithItsChunksAndTheFilesByTheirKeys(t, newStore) })
	t.Run("vectors are stored under the version of their concept", func(t *testing.T) { vectorsAreStoredUnderTheVersionOfTheirConcept(t, newStore) })
	t.Run("the indexer's write stores a vector on a pending chunk alone", func(t *testing.T) { theIndexersWriteStoresAVectorOnAPendingChunkAlone(t, newStore) })
	t.Run("the pending chunks are walked in the order of the keys", func(t *testing.T) { thePendingChunksAreWalkedInTheOrderOfTheKeys(t, newStore) })
	t.Run("a model switch flags the old vectors and keeps them", func(t *testing.T) { aModelSwitchFlagsTheOldVectorsAndKeepsThem(t, newStore) })
	t.Run("the bundles are listed with the counts of their chunks", func(t *testing.T) { theBundlesAreListedWithTheCountsOfTheirChunks(t, newStore) })
	t.Run("a kept chunk keeps its place while pending", func(t *testing.T) { aKeptChunkKeepsItsPlaceWhilePending(t, newStore) })

	// The listings, lifted from the store's earlier tests as they were.
	for _, lifted := range []struct {
		name string
		test func(*testing.T, factory)
	}{
		{"a listing is a keyset on the key", listConceptsPageIsAKeysetOnTheKey},
		{"a listing's rows carry the body's head", listingsCarryTheBodyHead},
		{"a listing's rows carry the content's size", listingsCarryTheContentBytes},
		{"a listing shows the current knowledge in byte order", listConceptsShowCurrentKnowledgeInByteOrder},
		{"a listing's default leaves a Task out, whatever its status", aTaskIsLeftOutOfTheDefaultListing},
		{"a listing reads past one page", listConceptsReadPastOnePage},
		{"a listing by type lists every status of a type", listConceptsByTypeListsEveryStatusOfAType},
		{"a listing by a filter answers paths and their count, never a Task", listConceptPathsIsTheFiltersListing},
		{"the whole files of a bundle are listed", listConceptContents},
		{"the write creates its bundle, and a refused one leaves none", theWriteCreatesItsBundle},
		{"an audit detail that does not marshal refuses the write", anAuditDetailThatDoesNotMarshalRefusesTheWrite},
		{"concurrent writes of one key", concurrentWritesOfOneKey},
		{"a write answers its conflicts", conceptWriteAnswersItsConflicts},
		{"the write takes one of its lanes", conceptWriteTakesOneOfItsLanes},
		{"an edit carries the stored vectors", anEditCarriesTheStoredVectors},
		{"a write carries a thousand chunks", aWriteCarriesAThousandChunks},
	} {
		t.Run(lifted.name, func(t *testing.T) { lifted.test(t, newStore) })
	}
}

// putChunked stores a concept with one chunk per text through the write, each chunk headed by the concept's path
// — so a test can tell whose a listed chunk is — and gives the write's answer.
func putChunked(t *testing.T, r store.Store, b *store.Bundle, path string, texts ...string) store.UpsertConceptResult {
	t.Helper()
	in := make([]store.ChunkInput, len(texts))
	for i, text := range texts {
		in[i] = store.ChunkInput{Ord: i, Heading: path, Text: text}
	}
	res, err := r.UpsertConceptIn(t.Context(), coreConcept(b.ID, path, path), b, actorEditor, store.WriteOptions{Chunks: in})
	require.NoError(t, err)
	return res
}

// putChunks stores a concept of three chunks, each headed by the concept's path, and gives the middle one a
// vector of the model m: the seed of the tests of the chunks.
func putChunks(t *testing.T, r store.Store) (*store.Bundle, store.UpsertConceptResult) {
	t.Helper()
	b := seedBundle(t, r, "kb")
	res, err := r.UpsertConceptIn(t.Context(), coreConcept(b.ID, "a", "three chunks"), b, actorEditor, store.WriteOptions{Chunks: []store.ChunkInput{
		{Ord: 0, Heading: "a", Text: "first"}, {Ord: 1, Heading: "a", Text: "second"}, {Ord: 2, Heading: "a", Text: "third"}}})
	require.NoError(t, err)
	n, err := r.SetChunkEmbeddings(t.Context(), res.ID, 1, "m", []int{1}, [][]float32{unitVector(1)})
	require.NoError(t, err)
	require.Equal(t, 1, n)
	return b, res
}

// unitVector is a vector of the stored width: 1 at i, 0 elsewhere.
func unitVector(i int) []float32 {
	v := make([]float32, store.VectorDim)
	v[i] = 1
	return v
}

// fingerprint is what a listing shows of a chunk instead of its text: the heading and the text hashed together.
func fingerprint(heading, text string) string {
	sum := sha256.Sum256([]byte(heading + "\x00" + text))
	return hex.EncodeToString(sum[:])
}

// The literals of the core's tests: the actors of a write, the bodies of a concept, and the id of a concept that
// was never stored.
const (
	actorEditor = "editor"
	actorAgent  = "agent"

	typeOne  = "one"
	extraBad = "bad"

	textOne   = "one"
	textTwo   = "two"
	textThree = "three"

	modelNew = "new"
	modelOld = "the-old-model"
)

// coreConcept is a stored concept as the service builds one: any text that changes when the content does stands
// in for the service's hash.
func coreConcept(bundleID, path, body string) *store.Concept {
	sum := sha256.Sum256([]byte(body))
	return &store.Concept{BundleID: bundleID, Path: path, Type: "Playbook", Title: path, Tags: []string{"ops"},
		Status: "stable", TrustTier: "unverified", Frontmatter: []byte(`{"type":"Playbook"}`), Body: body,
		Content: "---\ntype: Playbook\n---\n" + body, ContentHash: hex.EncodeToString(sum[:])}
}

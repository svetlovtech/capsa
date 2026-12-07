package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/svetlovtech/capsa/internal/embed"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// countingEmbedder is the fake embedder behind a counter: how many requests
// the provider saw and how many texts, and what it refuses.
type countingEmbedder struct {
	*embed.Fake
	calls, texts int
	// refuse rejects any request one of whose texts returns true for.
	refuse func(text string) bool
	down   bool
}

func (c *countingEmbedder) Embed(ctx context.Context, texts []string, kind embed.Kind) ([][]float32, error) {
	c.calls++
	c.texts += len(texts)
	switch {
	case c.down:
		return nil, errors.New("provider down")
	case c.refuse != nil && slices.ContainsFunc(texts, c.refuse):
		return nil, errors.New("the provider refused a text")
	}
	return c.Fake.Embed(ctx, texts, kind)
}

// inboxFixture is a service over the counting fake embedder, with its
// repository and the harness client the store runs on.
type inboxFixture struct {
	svc    *Service
	repo   *store.Repo
	client *helixdb.Client
	embeds *countingEmbedder
}

func newInboxFixture(t *testing.T, cfg Config) *inboxFixture {
	t.Helper()
	client := testdb.New(t)
	counting := &countingEmbedder{Fake: embed.NewFake(store.VectorDim)}
	repo := store.New(client)
	return &inboxFixture{svc: New(repo, counting, slog.New(slog.DiscardHandler), cfg), repo: repo, client: client, embeds: counting}
}

func mustBundleID(ctx context.Context, t *testing.T, svc *Service, slug string) string {
	t.Helper()
	b, err := svc.bundle(ctx, slug)
	require.NoError(t, err)
	return b.ID
}

// episodeRow reads an episode's stored state through the store: what the
// log says of it (its outcome, and whether it has left the queue), and —
// from the queue — whether it still carries its backlog vector, which is
// the mark's to null.
func episodeRow(ctx context.Context, t *testing.T, f *inboxFixture, id int64) (outcome string, consolidated, vector bool) {
	t.Helper()
	bundle := mustBundleID(ctx, t, f.svc, "kb")
	states, _, err := f.repo.ListEpisodeStates(ctx, bundle, store.EpisodeFilter{}, 1000)
	require.NoError(t, err)
	queue, err := f.repo.ListEpisodeQueue(ctx, bundle, 0, 1000)
	require.NoError(t, err)
	for i := range states {
		if states[i].ID == id {
			outcome, consolidated = states[i].Outcome, states[i].ConsolidatedAt != nil
		}
	}
	for i := range queue {
		if queue[i].ID == id {
			vector = queue[i].Vector != nil
		}
	}
	return outcome, consolidated, vector
}

// queueVectors is, for each waiting episode of the bundle in id order,
// whether it has its backlog vector.
func queueVectors(t *testing.T, svc *Service, slug string) []bool {
	t.Helper()
	queue, err := svc.repo.ListEpisodeQueue(t.Context(), mustBundleID(t.Context(), t, svc, slug), 0, 1000)
	require.NoError(t, err)
	out := make([]bool, 0, len(queue))
	for i := range queue {
		out = append(out, queue[i].Vector != nil)
	}
	return out
}

// The texts of the queue tests. The fake embedder hashes words, so two
// texts that share most words are near each other (a cosine about 0.91),
// and two that share none are orthogonal: a cluster, and two clusters.
const (
	harborNote  = "harbor lighthouse registry instance health"
	harborMore  = "harbor lighthouse registry instance health fleet"
	rentNote    = "rent apartments port eight thousand"
	ansibleNote = "ansible playbook deploy contabo main"
)

func inboxIDs(page *InboxPage) []int64 {
	out := make([]int64, 0, len(page.Episodes))
	for i := range page.Episodes {
		out = append(out, page.Episodes[i].ID)
	}
	return out
}

func clusterIDs(page *InboxPage) [][]int64 {
	out := make([][]int64, 0, len(page.Clusters))
	for i := range page.Clusters {
		out = append(out, page.Clusters[i].Episodes)
	}
	return out
}

func candidatePaths(page *InboxPage) []string {
	out := make([]string, 0, len(page.Candidates))
	for i := range page.Candidates {
		out = append(out, page.Candidates[i].Path)
	}
	return out
}

func itemsByID(page *InboxPage) map[int64]InboxEpisodeItem {
	out := map[int64]InboxEpisodeItem{}
	for i := range page.Episodes {
		out[page.Episodes[i].ID] = page.Episodes[i]
	}
	return out
}

// The queue lists what waits, oldest first, and a cursor resumes after the
// last id kept. Without a provider the page is mode "time": one cluster an
// episode, no candidates, and the reason.
func TestInboxListsTheQueueInIdOrder(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	first := remember(t, svc, writer, "kb", harborNote)
	second := remember(t, svc, writer, "kb", harborMore)
	third := remember(t, svc, writer, "kb", rentNote)
	remember(t, svc, writer, fixtureOther, "a note of another bundle")

	page, err := svc.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, "kb", page.Bundle)
	assert.Equal(t, 3, page.Remaining, "the bundle's waiting episodes; another bundle's are not counted")
	require.NotNil(t, page.OldestAt)
	assert.Equal(t, "vector", page.Mode, "the fake provider answers")
	assert.Empty(t, page.FallbackReason)
	assert.Equal(t, []int64{first, second, third}, inboxIDs(page), "id order, the oldest first")
	assert.False(t, page.Truncated)
	assert.Zero(t, page.NextCursor)
	assert.Equal(t, 1, f.embeds.calls, "one request embedded the queue on the first read")
	assert.Equal(t, 3, f.embeds.texts)
	items := itemsByID(page)
	assert.Equal(t, harborNote, items[first].Text)
	assert.Equal(t, len(harborNote), items[first].Bytes)
	assert.Equal(t, writer.Name, items[first].Actor, "the token's name, an identifier")
	for i := range page.Episodes {
		assert.Empty(t, page.Episodes[i].CitedBy, "nothing cites a fresh note")
		assert.False(t, page.Episodes[i].Truncated)
	}

	// A page of one, and the cursor: the next page starts after the last
	// episode it kept.
	page, err = svc.Inbox(ctx, writer, "kb", 0, 1)
	require.NoError(t, err)
	assert.Equal(t, []int64{first}, inboxIDs(page))
	assert.True(t, page.Truncated)
	assert.Equal(t, first, page.NextCursor)
	page, err = svc.Inbox(ctx, writer, "kb", first, 1)
	require.NoError(t, err)
	assert.Equal(t, []int64{second}, inboxIDs(page))
	assert.Equal(t, second, page.NextCursor)
	assert.Equal(t, 3, page.Remaining, "the count is the bundle's, not the page's")
	page, err = svc.Inbox(ctx, writer, "kb", third, 5)
	require.NoError(t, err)
	assert.Empty(t, page.Episodes, "past the end: an empty page, not an error")
	assert.Equal(t, 3, page.Remaining)
	assert.False(t, page.Truncated)

	// An unknown bundle; a cursor that makes no sense.
	_, err = svc.Inbox(ctx, writer, "nope", 0, 0)
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.Inbox(ctx, writer, "kb", -1, 0)
	require.ErrorIs(t, err, ErrInvalidInbox)

	// Without a provider: by time — one cluster an episode, no candidates,
	// no siblings, and the reason.
	plain, plainRepo := newService(t, nil)
	plainWriter := token(t, plain, store.ScopeRead, store.ScopeWrite)
	for _, text := range []string{harborNote, harborMore, rentNote} {
		remember(t, plain, plainWriter, "plain", text)
	}
	page, err = plain.Inbox(ctx, plainWriter, "plain", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, "time", page.Mode)
	assert.Equal(t, "no embedding provider configured", page.FallbackReason)
	assert.Equal(t, [][]int64{{1}, {2}, {3}}, clusterIDs(page), "one cluster an episode")
	assert.Empty(t, page.Clusters[0].Candidates)
	assert.Empty(t, page.Clusters[0].Suggest)
	assert.Empty(t, page.Candidates)
	assert.Empty(t, itemsByID(page)[1].Related)
	assert.NotNil(t, page.OldestAt)
	unembedded, err := plainRepo.ListUnembeddedEpisodes(ctx, "", "fake", 10)
	require.NoError(t, err)
	assert.Len(t, unembedded, 3, "a read without a provider embeds nothing")
}

// Two episodes that share words land in one cluster, two that share none in
// two; each cluster names the concepts it is nearest to — current knowledge
// of the bundle, never a task, never retired knowledge, never another
// bundle's — and suggests update or new; a sibling note still waiting is
// named beside an episode.
func TestInboxClustersByLikeness(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	_, _, err := svc.PutConcept(ctx, writer, "kb", beaconHarborLighthouse, "---\ntype: Service\ndescription: The beacon service.\n---\n"+harborNote+"\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, "kb", conventionsPathDeploy, "---\ntype: Convention\n---\n"+ansibleNote+"\n")
	require.NoError(t, err)
	_, _, err = svc.PutConcept(ctx, writer, "kb", "old/deprecated", "---\ntype: Note\nstatus: deprecated\n---\n"+harborNote+"\n")
	require.NoError(t, err)
	_, err = svc.TaskCreate(ctx, writer, "kb", TaskInput{Title: "the registry", Body: harborNote})
	require.NoError(t, err, "a task with the very words of an episode")
	_, _, err = svc.PutConcept(ctx, writer, fixtureOther, beaconHarborLighthouse, "---\ntype: Service\n---\n"+harborNote+"\n")
	require.NoError(t, err, "a concept of another bundle with the very words")
	_, err = svc.IndexPending(ctx, 100)
	require.NoError(t, err)
	harbor := remember(t, svc, writer, "kb", harborNote)
	harborFleet := remember(t, svc, writer, "kb", harborMore)
	rent := remember(t, svc, writer, "kb", rentNote)
	callsBefore := f.embeds.calls

	page, err := svc.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, [][]int64{{harbor, harborFleet}, {rent}}, clusterIDs(page), "the two harbor notes together, the rent note alone")
	assert.Equal(t, 1, f.embeds.calls-callsBefore, "one request for the queue and none for the clusters: their centroids are the queries")

	require.Len(t, page.Clusters, 2)
	assert.Equal(t, "update", page.Clusters[0].Suggest, "its best candidate is the beacon service")
	assert.Equal(t, "new", page.Clusters[1].Suggest, "nothing in the bundle is near the rent note")
	// A group's k nearest concepts: the second is orthogonal to it, and
	// still nearer than nothing — the suggestion is what says so.
	assert.Equal(t, []string{beaconHarborLighthouse, conventionsPathDeploy}, page.Clusters[0].Candidates)
	assert.Equal(t, []string{beaconHarborLighthouse, conventionsPathDeploy}, page.Clusters[1].Candidates)
	assert.Equal(t, []string{beaconHarborLighthouse, conventionsPathDeploy}, candidatePaths(page), "each concept once")
	for _, c := range page.Candidates {
		assert.NotEqual(t, okf.TaskType, c.Type, "a task is never a candidate")
		assert.NotEqual(t, okf.StatusDeprecated, c.Status, "nor retired knowledge")
		assert.NotEqual(t, "old/deprecated", c.Path)
		assert.Equal(t, "kb", mustGet(t, svc, writer, "kb", c.Path).Bundle, "nor a concept of another bundle")
	}
	beacon, deploy := page.Candidates[0], page.Candidates[1]
	assert.Equal(t, "Service", beacon.Type)
	assert.Equal(t, "harbor-lighthouse", beacon.Title, "the title falls back to the path leaf")
	assert.Equal(t, "The beacon service.", beacon.Description)
	assert.Equal(t, okf.StatusStable, beacon.Status)
	assert.Equal(t, okf.TrustUnverified, beacon.TrustTier)
	assert.Equal(t, 1, beacon.Version)
	assert.Greater(t, beacon.Score, float32(UpdateTau))
	assert.Contains(t, beacon.Excerpt, "harbor lighthouse registry", "its best chunk's text, as an excerpt")
	assert.Zero(t, deploy.Score, "orthogonal to the harbor group")

	// A sibling note still waiting is named beside an episode, with its
	// cosine; the rent note has none that near.
	items := itemsByID(page)
	require.Len(t, items[harbor].Related, 1)
	assert.Equal(t, harborFleet, items[harbor].Related[0].ID)
	assert.InDelta(t, 0.91, items[harbor].Related[0].Score, 0.01)
	require.Len(t, items[harborFleet].Related, 1)
	assert.Equal(t, harbor, items[harborFleet].Related[0].ID)
	assert.Empty(t, items[rent].Related, "nothing near enough")
}

// The rule of the cut, agreed with the transport: a page is a prefix of the
// episodes in id order, and the clusters are restricted to it — so across
// pages no episode is skipped or repeated, whatever the clusters are. Five
// episodes in two clusters (the first cluster's third member is the last
// id), pages of two: every id exactly once.
func TestInboxCutIsAPrefixOfIds(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	one := remember(t, svc, writer, "kb", harborNote)
	two := remember(t, svc, writer, "kb", harborMore)
	three := remember(t, svc, writer, "kb", rentNote)
	four := remember(t, svc, writer, "kb", rentNote+" central")
	five := remember(t, svc, writer, "kb", harborNote+" fleet")

	seen := map[int64]int{}
	after, pages := int64(0), 0
	for {
		page, err := svc.Inbox(ctx, writer, "kb", after, 2)
		require.NoError(t, err)
		pages++
		require.LessOrEqual(t, len(page.Episodes), 2)
		assert.Equal(t, "vector", page.Mode)
		for _, id := range inboxIDs(page) {
			seen[id]++
		}
		for _, c := range page.Clusters {
			for _, id := range c.Episodes {
				assert.Contains(t, inboxIDs(page), id, "a cluster names only episodes on the page")
			}
		}
		if !page.Truncated {
			break
		}
		after = page.NextCursor
		require.Less(t, pages, 6)
	}
	assert.Equal(t, map[int64]int{one: 1, two: 1, three: 1, four: 1, five: 1}, seen, "every id exactly once")
	assert.Equal(t, 3, pages)
	// Uncut, the whole window is two clusters, the second harbor note's
	// sibling the last id: the cluster straddled the cut of the pages above.
	page, err := svc.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, [][]int64{{one, two, five}, {three, four}}, clusterIDs(page))

	// The byte budget cuts the same way: a small budget and pages of ten,
	// and every id exactly once, each page a run of ids in order.
	deep := newInboxFixture(t, Config{InboxPageBytes: 1500})
	deepWriter := token(t, deep.svc, store.ScopeRead, store.ScopeWrite)
	long := strings.Repeat(harborNote+" ", 10) // 460 bytes an episode
	want := make([]int64, 0, 6)
	for i := range 6 {
		want = append(want, remember(t, deep.svc, deepWriter, "deep", fmt.Sprintf("%s %d", long, i)))
	}
	seen, after, pages = map[int64]int{}, int64(0), 0
	for {
		page, err := deep.svc.Inbox(ctx, deepWriter, "deep", after, 0)
		require.NoError(t, err)
		pages++
		ids := inboxIDs(page)
		require.NotEmpty(t, ids)
		require.Less(t, len(ids), 6, "the budget cut the page")
		for _, id := range ids {
			seen[id]++
		}
		if !page.Truncated {
			break
		}
		assert.Equal(t, ids[len(ids)-1], page.NextCursor, "the cursor is the last episode of the prefix")
		after = page.NextCursor
		require.Less(t, pages, 8)
	}
	assert.Equal(t, map[int64]int{want[0]: 1, want[1]: 1, want[2]: 1, want[3]: 1, want[4]: 1, want[5]: 1}, seen)
}

// The `episode` form pages a long note the way memory_get pages a long
// file: a window at a character's edge, the offset of the rest; a listing
// shows the beginning of it. An episode that is not waiting — consolidated,
// or another bundle's — is not the inbox's.
func TestInboxEpisodeWindowsALongNote(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	sentence := "harbor lighthouse registry instance health fleet "
	long := strings.Repeat(sentence, (64<<10)/len(sentence))
	long += strings.Repeat("x", 64<<10-len(long))
	require.Len(t, long, 64<<10, "the longest episode Remember takes")
	id := remember(t, svc, writer, "kb", long)
	other := remember(t, svc, writer, fixtureOther, harborNote)

	page, err := svc.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	require.Len(t, page.Episodes, 1)
	item := page.Episodes[0]
	assert.Equal(t, 64<<10, item.Bytes)
	assert.Len(t, item.Text, inboxEpisodeWindow, "the first two KiB")
	assert.Equal(t, long[:inboxEpisodeWindow], item.Text)
	assert.True(t, item.Truncated)
	assert.Equal(t, inboxEpisodeWindow, item.NextOffset)

	whole, err := svc.InboxEpisode(ctx, writer, "kb", id, 0, 0)
	require.NoError(t, err)
	assert.Equal(t, "kb", whole.Bundle)
	assert.Equal(t, id, whole.ID)
	assert.Equal(t, 64<<10, whole.Bytes)
	assert.Zero(t, whole.Offset)
	assert.Len(t, whole.Text, inboxEpisodeWhole, "the default window is four KiB")
	assert.Equal(t, long[:inboxEpisodeWhole], whole.Text)
	assert.True(t, whole.Truncated)
	assert.Equal(t, inboxEpisodeWhole, whole.NextOffset)
	assert.False(t, whole.HappenedAt.IsZero())

	rest, err := svc.InboxEpisode(ctx, writer, "kb", id, inboxEpisodeWhole, 100000)
	require.NoError(t, err)
	assert.Equal(t, long[inboxEpisodeWhole:], rest.Text, "the rest, whole")
	assert.False(t, rest.Truncated)
	assert.Zero(t, rest.NextOffset)
	assert.Equal(t, inboxEpisodeWhole, rest.Offset)

	part, err := svc.InboxEpisode(ctx, writer, "kb", id, 10, 5)
	require.NoError(t, err)
	assert.Equal(t, long[10:15], part.Text)
	assert.Equal(t, 15, part.NextOffset)
	assert.True(t, part.Truncated)

	_, err = svc.InboxEpisode(ctx, writer, "kb", id, 64<<10+1, 10)
	require.ErrorIs(t, err, ErrInvalidInbox)
	_, err = svc.InboxEpisode(ctx, writer, "kb", 0, 0, 0)
	require.ErrorIs(t, err, ErrInvalidInbox)
	_, err = svc.InboxEpisode(ctx, writer, "kb", id, -1, 0)
	require.ErrorIs(t, err, ErrInvalidInbox)
	_, err = svc.InboxEpisode(ctx, writer, "nope", id, 0, 0)
	require.ErrorIs(t, err, ErrNoBundle)

	// Marked: no longer waiting, so no longer the inbox's.
	_, err = svc.Consolidate(ctx, writer, "kb", []int64{id}, OutcomeNoop, nil, "")
	require.NoError(t, err)
	_, err = svc.InboxEpisode(ctx, writer, "kb", id, 0, 0)
	require.ErrorIs(t, err, store.ErrNotFound)

	// Another bundle's episode asked in this one: not found, as unknown.
	_, err = svc.InboxEpisode(ctx, writer, "kb", other, 0, 0)
	assert.ErrorIs(t, err, store.ErrNotFound)
}

// A write with derived_from is named beside the episode it used: cited_by
// comes from the link table, and an episode that a page already used shows
// it, so the next pass marks it without writing.
func TestInboxCitedBy(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	one := remember(t, svc, writer, "kb", harborNote)
	two := remember(t, svc, writer, "kb", rentNote)
	_, _, err := svc.PutConcept(ctx, writer, "kb", beaconX, "---\ntype: Service\n---\n"+harborNote+"\n", DerivedFrom([]int64{one}))
	require.NoError(t, err)
	page, err := svc.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	items := itemsByID(page)
	assert.Equal(t, []string{beaconX}, items[one].CitedBy)
	assert.Empty(t, items[two].CitedBy)
	one2, err := svc.InboxEpisode(ctx, writer, "kb", one, 0, 0)
	require.NoError(t, err)
	assert.Equal(t, []string{beaconX}, one2.CitedBy)
}

// The inbox's own provider cost, pinned: one request per 64 un-embedded
// episodes on a read, none for the clusters (their centroids are the
// queries), none once the queue has its vectors.
func TestInboxProviderCost(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	for i := range 70 {
		remember(t, svc, writer, "kb", fmt.Sprintf("%s %d", rentNote, i))
	}
	page, err := svc.Inbox(ctx, writer, "kb", 0, 50)
	require.NoError(t, err)
	assert.Len(t, page.Episodes, 50)
	assert.Equal(t, 1, f.embeds.calls, "one request")
	assert.Equal(t, inboxEmbedBatch, f.embeds.texts, "of 64 texts: the rest wait for the worker, or the next read")
	_, err = svc.Inbox(ctx, writer, "kb", 0, 50)
	require.NoError(t, err)
	assert.Equal(t, 2, f.embeds.calls, "the second read embedded the other six, in one request")
	assert.Equal(t, inboxEmbedBatch+6, f.embeds.texts)
	_, err = svc.Inbox(ctx, writer, "kb", 0, 50)
	require.NoError(t, err)
	assert.Equal(t, 2, f.embeds.calls, "and then no request at all: not for a cluster, not for a read")
}

// A mark takes the episodes out of the queue, once, with its audit row; the
// calls that cannot be made store nothing.
func TestConsolidate(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	one := remember(t, svc, writer, "kb", harborNote)
	two := remember(t, svc, writer, "kb", rentNote)
	three := remember(t, svc, writer, "kb", ansibleNote)
	foreign := remember(t, svc, writer, fixtureOther, harborNote)
	_, _, err := svc.PutConcept(ctx, writer, "kb", beaconX, "---\ntype: Service\n---\n"+harborNote+"\n", DerivedFrom([]int64{one}))
	require.NoError(t, err)
	_, err = svc.TaskCreate(ctx, writer, "kb", TaskInput{Path: "tasks/review-rent", Title: "review the rent note"})
	require.NoError(t, err)
	_, err = svc.Inbox(ctx, writer, "kb", 0, 0) // gives the queue its vectors
	require.NoError(t, err)
	assert.Equal(t, []bool{true, true, true}, queueVectors(t, svc, "kb"))

	// applied: the paths must be concepts of the bundle.
	out, err := svc.Consolidate(ctx, writer, "kb", []int64{one}, OutcomeApplied, []string{beaconX}, "")
	require.NoError(t, err)
	assert.Equal(t, "kb", out.Bundle)
	assert.Equal(t, []int64{one}, out.Marked)
	assert.Empty(t, out.Already)
	assert.Equal(t, 2, out.Remaining)
	require.NotNil(t, out.OldestAt)
	detail := auditDetail(t, svc, "episode.consolidate", "")
	assert.Equal(t, []any{float64(one)}, detail["episodes"])
	assert.Equal(t, OutcomeApplied, detail["outcome"])
	assert.Equal(t, []any{beaconX}, detail["paths"])
	assert.NotContains(t, mustAudit(t, svc.repo, "episode.consolidate", "").Detail, "harbor", "identifiers only, never the note")
	outcome, consolidated, vector := episodeRow(ctx, t, f, one)
	assert.Equal(t, OutcomeApplied, outcome)
	assert.True(t, consolidated)
	assert.False(t, vector, "the backlog vector was temporary")

	// The same mark again: nothing marked, reported as already.
	out, err = svc.Consolidate(ctx, writer, "kb", []int64{one}, OutcomeApplied, []string{beaconX}, "")
	require.NoError(t, err)
	assert.Empty(t, out.Marked)
	assert.Equal(t, []int64{one}, out.Already)
	assert.Equal(t, 2, out.Remaining, "and the count did not move")

	// review names a task of the bundle; noop names nothing.
	out, err = svc.Consolidate(ctx, writer, "kb", []int64{two}, OutcomeReview, nil, "tasks/review-rent.md")
	require.NoError(t, err)
	assert.Equal(t, []int64{two}, out.Marked)
	assert.Equal(t, "tasks/review-rent", auditDetail(t, svc, "episode.consolidate", "")["task"], "normalized as a concept id")
	out, err = svc.Consolidate(ctx, writer, "kb", []int64{three}, OutcomeNoop, nil, "")
	require.NoError(t, err)
	assert.Equal(t, []int64{three}, out.Marked)
	assert.Zero(t, out.Remaining)
	assert.Nil(t, out.OldestAt, "nothing waits")
	page, err := svc.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	assert.Empty(t, page.Episodes, "the queue is empty")
	assert.Zero(t, page.Remaining)
	assert.Equal(t, "vector", page.Mode, "an empty page is not a fallback: the provider is up, nothing waits")
	assert.Empty(t, page.FallbackReason)

	// A foreign id refuses the call and nothing is marked.
	four := remember(t, svc, writer, "kb", harborNote)
	_, err = svc.Consolidate(ctx, writer, "kb", []int64{four, foreign}, OutcomeNoop, nil, "")
	require.ErrorIs(t, err, store.ErrNotFound)
	_, consolidated, _ = episodeRow(ctx, t, f, four)
	assert.False(t, consolidated, "the whole call went back")
	_, consolidated, _ = episodeRow(ctx, t, f, foreign)
	assert.False(t, consolidated)
	_, err = svc.Consolidate(ctx, writer, "kb", []int64{1 << 40}, OutcomeNoop, nil, "")
	require.ErrorIs(t, err, store.ErrNotFound)

	// What cannot be asked.
	for name, tc := range map[string]struct {
		ids     []int64
		outcome string
		paths   []string
		task    string
		want    error
	}{
		"no episodes":                              {nil, OutcomeNoop, nil, "", ErrInvalidConsolidation},
		"an id of zero":                            {[]int64{0}, OutcomeNoop, nil, "", ErrInvalidConsolidation},
		"an unknown outcome":                       {[]int64{four}, fixtureDone, nil, "", ErrInvalidConsolidation},
		"applied, no paths":                        {[]int64{four}, OutcomeApplied, nil, "", ErrInvalidConsolidation},
		"applied, a path that is not a concept":    {[]int64{four}, OutcomeApplied, []string{"beacon/missing"}, "", store.ErrNotFound},
		"applied, a path that escapes":             {[]int64{four}, OutcomeApplied, []string{fixtureDotDotX}, "", ErrInvalidConsolidation},
		"review, no task":                          {[]int64{four}, OutcomeReview, nil, "", ErrInvalidConsolidation},
		"review, a task that is not one":           {[]int64{four}, OutcomeReview, nil, beaconX, ErrNotATask},
		"review, a task that is not in the bundle": {[]int64{four}, OutcomeReview, nil, "tasks/missing", store.ErrNotFound},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Consolidate(ctx, writer, "kb", tc.ids, tc.outcome, tc.paths, tc.task)
			require.ErrorIs(t, err, tc.want)
			_, consolidated, _ := episodeRow(ctx, t, f, four)
			assert.False(t, consolidated, "nothing was marked")
		})
	}

	// The scope: a read token marks nothing; a token of another bundle sees
	// this one's queue as not there, and a write into it is forbidden.
	reader := token(t, svc, store.ScopeRead)
	_, err = svc.Consolidate(ctx, reader, "kb", []int64{four}, OutcomeNoop, nil, "")
	require.ErrorIs(t, err, ErrForbidden)
	_, restricted, err := svc.CreateToken(ctx, "admin", "other-only", []string{store.ScopeRead, store.ScopeWrite}, []string{fixtureOther})
	require.NoError(t, err)
	_, err = svc.Inbox(ctx, restricted, "kb", 0, 0)
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.InboxEpisode(ctx, restricted, "kb", four, 0, 0)
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.Episodes(ctx, restricted, "kb", store.EpisodeFilter{}, 0)
	require.ErrorIs(t, err, ErrNoBundle)
	_, err = svc.Episodes(ctx, restricted, "kb", store.EpisodeFilter{Waiting: true, Actor: writer.Name}, 0)
	require.ErrorIs(t, err, ErrNoBundle, "the restriction holds through the filter")
	_, err = svc.Consolidate(ctx, restricted, "kb", []int64{four}, OutcomeNoop, nil, "")
	require.ErrorIs(t, err, ErrForbidden)
	_, consolidated, _ = episodeRow(ctx, t, f, four)
	assert.False(t, consolidated)
	page, err = svc.Inbox(ctx, restricted, fixtureOther, 0, 0)
	require.NoError(t, err)
	assert.Equal(t, 1, page.Remaining, "its own bundle is open to it")
	_, err = svc.Consolidate(ctx, writer, "nope", []int64{four}, OutcomeNoop, nil, "")
	assert.ErrorIs(t, err, ErrNoBundle)
}

// The worker's pass gives every waiting episode its backlog vector, batch
// by batch; one text an encoder refuses does not hold the queue back, and a
// provider that is down is given up on after a few probes.
func TestEmbedEpisodes(t *testing.T) {
	plain, _ := newService(t, nil)
	plainWriter := token(t, plain, store.ScopeWrite)
	remember(t, plain, plainWriter, "plain", harborNote)
	n, err := plain.EmbedEpisodes(t.Context(), 256)
	require.NoError(t, err)
	assert.Zero(t, n, "no provider: nothing embedded, no error")

	f := newInboxFixture(t, Config{})
	writer := token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	for _, text := range []string{harborNote, harborMore, rentNote, ansibleNote, "last note of the batch"} {
		remember(t, f.svc, writer, "kb", text)
	}
	n, err = f.svc.EmbedEpisodes(t.Context(), 2)
	require.NoError(t, err)
	assert.Equal(t, 5, n, "batches of two, until none is left")
	assert.Equal(t, 3, f.embeds.calls)
	assert.Equal(t, []bool{true, true, true, true, true}, queueVectors(t, f.svc, "kb"))
	n, err = f.svc.EmbedEpisodes(t.Context(), 256)
	require.NoError(t, err)
	assert.Zero(t, n, "nothing waits for a vector")

	// A text the provider refuses: the others are embedded, it stays
	// un-embedded, and the error says so.
	picky := &countingEmbedder{Fake: embed.NewFake(store.VectorDim), refuse: func(s string) bool { return strings.Contains(s, "POISON") }}
	broken := newInboxFixture(t, Config{})
	broken.svc = New(store.New(broken.client), picky, slog.New(slog.DiscardHandler), Config{})
	bw := token(t, broken.svc, store.ScopeRead, store.ScopeWrite)
	remember(t, broken.svc, bw, "kb", harborNote)
	remember(t, broken.svc, bw, "kb", "POISON the encoder cannot take")
	remember(t, broken.svc, bw, "kb", rentNote)
	n, err = broken.svc.EmbedEpisodes(t.Context(), 256)
	require.Error(t, err, "one text was refused")
	assert.Equal(t, 2, n, "the two the provider takes")
	assert.Equal(t, 4, picky.calls, "the batch, then one by one")
	assert.Equal(t, []bool{true, false, true}, queueVectors(t, broken.svc, "kb"), "the refused one waits on, un-embedded")
	page, err := broken.svc.Inbox(t.Context(), bw, "kb", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, "vector", page.Mode, "the two it took are grouped; the queue goes on without the one it refused")
	assert.Contains(t, page.FallbackReason, "refused", "and the page says that a note went without a vector")
	assert.Len(t, page.Clusters, 3, "the un-embedded note is a cluster of its own")

	// A provider that is down: one batch and a few probes — however many
	// episodes wait — then the error; the inbox lists by time and says why.
	for i := range 2 * embedEpisodeProbe {
		remember(t, broken.svc, bw, "kb", fmt.Sprintf("%s %d", harborMore, i))
	}
	down := &countingEmbedder{Fake: embed.NewFake(store.VectorDim), down: true}
	out := New(store.New(broken.client), down, slog.New(slog.DiscardHandler), Config{})
	n, err = out.EmbedEpisodes(t.Context(), 256)
	require.Error(t, err)
	assert.Zero(t, n)
	assert.Equal(t, 1+embedEpisodeProbe, down.calls, "one batch and eight probes, not a timeout per episode")
	page, err = out.Inbox(t.Context(), bw, "kb", 0, 0)
	require.NoError(t, err)
	assert.Contains(t, page.FallbackReason, "embedding provider failed: embed episodes: provider down", "the page says the provider is down")
	assert.Equal(t, "vector", page.Mode, "the notes that had a vector are still grouped; the rest stand alone")
	fresh := newInboxFixture(t, Config{})
	fw := token(t, fresh.svc, store.ScopeRead, store.ScopeWrite)
	remember(t, fresh.svc, fw, "kb", harborNote)
	dead := New(store.New(fresh.client), &countingEmbedder{Fake: embed.NewFake(store.VectorDim), down: true}, slog.New(slog.DiscardHandler), Config{})
	page, err = dead.Inbox(t.Context(), fw, "kb", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, "time", page.Mode, "nothing on the page has a vector: nothing to group by")
	assert.Contains(t, page.FallbackReason, "embedding provider failed")
}

// namedEmbedder is the counting fake under another model name.
type namedEmbedder struct {
	*countingEmbedder
	name string
}

func (n *namedEmbedder) Name() string { return n.name }

// The model identity of the queue, as of the chunks': the candidate
// lookup carries the configured model, and a backlog vector another model
// made is made again — by the worker, or by the next read — and, until then,
// groups nothing: two models' vectors are not comparable.
func TestInboxKeepsTheEmbeddingModel(t *testing.T) {
	f := newInboxFixture(t, Config{})
	writer := token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	for _, text := range []string{harborNote, harborMore, rentNote} {
		remember(t, f.svc, writer, "kb", text)
	}
	_, err := f.svc.EmbedEpisodes(ctx, 256)
	require.NoError(t, err)
	page, err := f.svc.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, "vector", page.Mode)
	assert.Len(t, itemsByID(page)[2].Related, 1, "two notes of the fake model are near each other")

	// The model changes: the queue is pending again, whole; a read embeds
	// what it can and groups nothing on the old model's vectors.
	other := &namedEmbedder{countingEmbedder: &countingEmbedder{Fake: embed.NewFake(store.VectorDim)}, name: "another-model"}
	switched := New(store.New(f.client), other, slog.New(slog.DiscardHandler), Config{})
	unembedded, err := f.repo.ListUnembeddedEpisodes(ctx, "", "another-model", 10)
	require.NoError(t, err)
	assert.Len(t, unembedded, 3, "every backlog vector is another model's")
	n, err := switched.EmbedEpisodes(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, 3, n, "made again, two at a time")
	page, err = switched.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	assert.Equal(t, "vector", page.Mode)
	assert.Len(t, itemsByID(page)[2].Related, 1, "near again, in the new model's space")

	// A read embeds a batch of 64 from the front of the un-embedded queue
	// before it lists. A page larger than that batch, right after a switch,
	// still shows old vectors beyond it: there an old vector is no vector —
	// its episode stands alone, a cluster of its own, until the next read or
	// the worker makes it again — and the candidates cost no request.
	many := newInboxFixture(t, Config{})
	mw := token(t, many.svc, store.ScopeRead, store.ScopeWrite)
	for i := range 150 {
		remember(t, many.svc, mw, "kb", fmt.Sprintf("%s %d", harborNote, i))
	}
	_, err = many.svc.EmbedEpisodes(ctx, 256)
	require.NoError(t, err)
	renamed := &namedEmbedder{countingEmbedder: &countingEmbedder{Fake: embed.NewFake(store.VectorDim)}, name: "renamed"}
	over := New(store.New(many.client), renamed, slog.New(slog.DiscardHandler), Config{})
	page, err = over.Inbox(ctx, mw, "kb", 0, 100)
	require.NoError(t, err)
	require.Len(t, page.Episodes, 100)
	assert.Equal(t, 1, renamed.calls, "one request re-embedded the batch it could")
	assert.Equal(t, inboxEmbedBatch, renamed.texts)
	require.NotEmpty(t, itemsByID(page)[2].Related, "made again by this read: near the others, in the new model's space")
	for _, item := range page.Episodes {
		if item.ID <= inboxEmbedBatch {
			continue
		}
		assert.Empty(t, item.Related, "episode %d still carries the old model's vector: no sibling named", item.ID)
	}
	for _, c := range page.Clusters {
		if c.Episodes[0] > inboxEmbedBatch {
			assert.Len(t, c.Episodes, 1, "an old vector groups nothing: a cluster of its own")
			assert.Empty(t, c.Suggest, "and suggests nothing")
		}
	}
	assert.Equal(t, 1, renamed.calls, "the candidates cost no request")
}

// The listing of the console: state, outcome, cited by, and how many wait —
// on the log and on the bundle.
func TestEpisodesListing(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	one := remember(t, svc, writer, "kb", harborNote)
	two := remember(t, svc, writer, "kb", rentNote)
	_, _, err := svc.PutConcept(ctx, writer, "kb", beaconX, "---\ntype: Service\n---\n"+harborNote+"\n", DerivedFrom([]int64{one}))
	require.NoError(t, err)
	_, err = svc.Consolidate(ctx, writer, "kb", []int64{one}, OutcomeApplied, []string{beaconX}, "")
	require.NoError(t, err)
	log, err := svc.Episodes(ctx, writer, "kb", store.EpisodeFilter{}, 0)
	require.NoError(t, err)
	assert.Equal(t, "kb", log.Bundle)
	assert.Equal(t, 1, log.Remaining)
	require.Len(t, log.Episodes, 2)
	assert.Equal(t, two, log.Episodes[0].ID, "newest first")
	assert.Nil(t, log.Episodes[0].ConsolidatedAt)
	assert.Empty(t, log.Episodes[0].Outcome)
	assert.Equal(t, one, log.Episodes[1].ID)
	require.NotNil(t, log.Episodes[1].ConsolidatedAt)
	assert.Equal(t, OutcomeApplied, log.Episodes[1].Outcome)
	assert.Equal(t, []string{beaconX}, log.Episodes[1].CitedBy)
	assert.Equal(t, []string{beaconX}, log.Episodes[1].Paths, "the concept the mark says it became")
	assert.Empty(t, log.Episodes[1].Task)
	assert.Equal(t, harborNote, log.Episodes[1].Content)
	assert.Contains(t, mustJSON(t, log), `"cited_by":["beacon/x"]`)
	assert.Contains(t, mustJSON(t, log), `"paths":["beacon/x"]`)
	assert.NotContains(t, mustJSON(t, log.Episodes[0]), "paths", "an unmarked note names nothing")
	log, err = svc.Episodes(ctx, writer, "kb", store.EpisodeFilter{}, 1)
	require.NoError(t, err)
	assert.Len(t, log.Episodes, 1)
	assert.Equal(t, 2, log.Total, "every note, though the page is one")

	// The filter is the server's — the waiting alone, an actor, a text —
	// and the total counts what it matches, not the page.
	log, err = svc.Episodes(ctx, writer, "kb", store.EpisodeFilter{Waiting: true}, 0)
	require.NoError(t, err)
	require.Len(t, log.Episodes, 1)
	assert.Equal(t, two, log.Episodes[0].ID)
	assert.Equal(t, 1, log.Total)
	assert.Contains(t, mustJSON(t, log), `"total":1`)
	log, err = svc.Episodes(ctx, writer, "kb", store.EpisodeFilter{Actor: writer.Name}, 0)
	require.NoError(t, err)
	assert.Equal(t, 2, log.Total)
	log, err = svc.Episodes(ctx, writer, "kb", store.EpisodeFilter{Actor: "nobody"}, 0)
	require.NoError(t, err)
	assert.Empty(t, log.Episodes)
	assert.Zero(t, log.Total)
	log, err = svc.Episodes(ctx, writer, "kb", store.EpisodeFilter{Text: rentNote}, 0)
	require.NoError(t, err)
	require.Len(t, log.Episodes, 1)
	assert.Equal(t, two, log.Episodes[0].ID)
	assert.Equal(t, 1, log.Total)
	log, err = svc.Episodes(ctx, writer, "kb", store.EpisodeFilter{Since: time.Now().Add(time.Hour)}, 0)
	require.NoError(t, err)
	assert.Empty(t, log.Episodes)
	assert.Zero(t, log.Total)
	waiting, err := svc.WaitingEpisodes(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, waiting, "the installation's waiting episodes, for the console's status")
	_, err = svc.Consolidate(ctx, writer, "kb", []int64{two}, OutcomeNoop, nil, "")
	require.NoError(t, err)
	waiting, err = svc.WaitingEpisodes(ctx)
	require.NoError(t, err)
	assert.Zero(t, waiting)
	log, err = svc.Episodes(ctx, writer, "kb", store.EpisodeFilter{Waiting: false}, 0)
	require.NoError(t, err)
	require.Len(t, log.Episodes, 2)
	assert.Empty(t, log.Episodes[0].Paths, "a noop names nothing")
	assert.Empty(t, log.Episodes[0].Task)
	_, err = svc.Episodes(ctx, writer, "nope", store.EpisodeFilter{}, 0)
	assert.ErrorIs(t, err, ErrNoBundle)
}

// InboxWords is the inbox found by words: the waiting episodes the text
// finds, best first, each with its score, in the page's groups — as many as
// the words found of the bundle alone. The page has no cursor; truncated
// says the words found more than the page shows. An episode marked handled
// is in no answer. A text too long is refused; one with no word finds
// nothing; a bundle outside the token's restriction answers like an unknown
// one.
func TestInboxWordsFindsTheWaitingEpisodes(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	harbor := remember(t, svc, writer, "kb", harborNote)
	more := remember(t, svc, writer, "kb", harborMore)
	rent := remember(t, svc, writer, "kb", rentNote)
	remember(t, svc, writer, "kb", ansibleNote)
	remember(t, svc, writer, fixtureOther, "harbor lighthouse of another bundle")

	page, err := svc.InboxWords(ctx, writer, "kb", "harbor", 0)
	require.NoError(t, err)
	assert.Equal(t, "kb", page.Bundle)
	assert.Equal(t, 4, page.Remaining, "the bundle's waiting episodes; another bundle's are not counted")
	assert.Equal(t, "vector", page.Mode)
	assert.ElementsMatch(t, []int64{harbor, more}, inboxIDs(page), "the episodes that say the word, and they alone")
	assert.Zero(t, page.NextCursor, "the words' page has no cursor")
	assert.False(t, page.Truncated)
	assert.Positive(t, page.Episodes[0].Score, "a hit carries the score the words gave it")
	assert.Len(t, page.Clusters, 1, "two near episodes: one group")
	assert.ElementsMatch(t, []int64{harbor, more}, page.Clusters[0].Episodes)

	page, err = svc.InboxWords(ctx, writer, "kb", "rent", 0)
	require.NoError(t, err)
	assert.Equal(t, []int64{rent}, inboxIDs(page))
	assert.Zero(t, page.Episodes[0].NextOffset)

	page, err = svc.InboxWords(ctx, writer, "kb", "harbor lighthouse", 1)
	require.NoError(t, err)
	assert.Len(t, page.Episodes, 1)
	assert.True(t, page.Truncated, "the words found more than the page shows")
	assert.Zero(t, page.NextCursor, "and there is no cursor to continue by")

	page, err = svc.InboxWords(ctx, writer, "kb", "???", 0)
	require.NoError(t, err)
	assert.Empty(t, page.Episodes, "a text with no word finds nothing: an empty page, not an error")
	assert.Equal(t, 4, page.Remaining)

	_, err = svc.InboxWords(ctx, writer, "kb", strings.Repeat("a", InboxQueryMax+1), 0)
	require.ErrorIs(t, err, ErrInvalidInbox)
	page, err = svc.InboxWords(ctx, writer, "kb", strings.Repeat("a", InboxQueryMax), 0)
	require.NoError(t, err)
	assert.Empty(t, page.Episodes)

	_, err = svc.Consolidate(ctx, writer, "kb", []int64{rent}, "noop", nil, "")
	require.NoError(t, err)
	page, err = svc.InboxWords(ctx, writer, "kb", "rent", 0)
	require.NoError(t, err)
	assert.Empty(t, page.Episodes, "an episode marked handled is in no answer")

	_, restricted, err := svc.CreateToken(ctx, "agent", "restricted-words", []string{store.ScopeRead}, []string{fixtureOther})
	require.NoError(t, err)
	_, err = svc.InboxWords(ctx, restricted, "kb", "harbor", 0)
	require.ErrorIs(t, err, ErrNoBundle, "a bundle outside the token's restriction answers like an unknown one")
	page, err = svc.InboxWords(ctx, restricted, fixtureOther, "harbor", 0)
	require.NoError(t, err)
	assert.Len(t, page.Episodes, 1, "the token's own bundle is read")
}

// A listing carries no score: the field is the words' page alone.
func TestInboxListingCarriesNoScore(t *testing.T) {
	f := newInboxFixture(t, Config{})
	svc, writer := f.svc, token(t, f.svc, store.ScopeRead, store.ScopeWrite)
	ctx := t.Context()
	remember(t, svc, writer, "kb", harborNote)
	page, err := svc.Inbox(ctx, writer, "kb", 0, 0)
	require.NoError(t, err)
	require.Len(t, page.Episodes, 1)
	assert.Zero(t, page.Episodes[0].Score)
}

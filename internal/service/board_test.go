package service

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/svetlovtech/capsa/internal/helixdb"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/internal/testdb"
	"github.com/svetlovtech/capsa/okf"
)

// door is a transport that holds one request before the graph: before the first request whose body
// carries the marker goes on, it runs the step once — a write of the test's own, through a client of
// its own. A change lands between a read and the write that read meant, every time: no goroutine races for it.
type door struct {
	http.RoundTripper
	marker []byte
	once   sync.Once
	step   func()
}

func (d *door) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, d.marker) {
			d.once.Do(d.step)
		}
	}
	return d.RoundTripper.RoundTrip(req)
}

// The editor's save is made to the task as it stands when its write lands. A claim lands between
// EditTask's read of an open task and its first write — deterministically, through the transport. The
// same token's claim lets the edit through the lease rule, and a file read before the claim wrote the
// task back to `open` with the claim's lease still on it: without an expected version the edit is made
// again on the claimed task, and with one the conflict is the caller's answer, nothing written. Another
// token's claim is the refusal it always was, whoever lands between the read and the write.
func TestEditTaskIsMadeToTheTaskAsItStands(t *testing.T) {
	type raced struct {
		v    *ConceptView
		err  error
		svc  *Service
		tok  *store.Token
		path string
	}
	// saveRaced saves the editor's title while a claim lands between the
	// edit's read and its first write: the editor's own token's, or another
	// token's when another is set. expected is the version the editor read,
	// when it names one.
	saveRaced := func(t *testing.T, expected *int, another bool) raced {
		t.Helper()
		base := testdb.New(t)
		var (
			other *Service
			tok   *store.Token
			by    *store.Token
			path  string
		)
		d := &door{RoundTripper: http.DefaultTransport, marker: []byte(`"concept.edit"`), step: func() {
			_, err := other.ClaimTask(t.Context(), by, "kb", path, "")
			require.NoError(t, err, "the claim between the read and the write")
		}}
		client, err := helixdb.New(base.URL(), helixdb.WithHTTPClient(&http.Client{Transport: d}))
		require.NoError(t, err)
		t.Cleanup(func() { _ = client.Close() })
		plain, err := helixdb.New(base.URL())
		require.NoError(t, err)
		t.Cleanup(func() { _ = plain.Close() })
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		svc := New(store.New(client), nil, logger, Config{})
		other = New(store.New(plain), nil, logger, Config{})
		tok = token(t, svc, store.ScopeWrite)
		by = tok
		if another {
			by = token(t, svc, store.ScopeWrite)
		}
		made, err := svc.TaskCreate(t.Context(), tok, "kb", TaskInput{Title: "raced", Body: "Do it"})
		require.NoError(t, err)
		require.Equal(t, 1, made.Version)
		path = made.Path
		title := "Raced: edited"
		v, err := svc.EditTask(t.Context(), tok, "kb", TaskEdit{Path: path, Title: &title, ExpectedVersion: expected})
		return raced{v: v, err: err, svc: svc, tok: tok, path: path}
	}
	// stored reads the task as it is, with its lease.
	stored := func(t *testing.T, r raced) (*store.Concept, store.TaskLease, bool) {
		t.Helper()
		b, err := r.svc.bundle(t.Context(), "kb")
		require.NoError(t, err)
		c, err := r.svc.repo.GetConcept(t.Context(), b.ID, r.path)
		require.NoError(t, err)
		lease, has, err := r.svc.repo.GetTaskLease(t.Context(), c.ID)
		require.NoError(t, err)
		return c, lease, has
	}
	// editRows counts the concept.edit rows of the task: a refused write
	// writes none, and an edit made again writes one.
	editRows := func(t *testing.T, r raced) int {
		t.Helper()
		n := 0
		for _, e := range auditEntries(t, r.svc.repo) {
			if e.Action == auditConceptEdit && e.Path == r.path {
				n++
			}
		}
		return n
	}

	t.Run("no expected version: made again on the claimed task", func(t *testing.T) {
		r := saveRaced(t, nil, false)
		require.NoError(t, r.err)
		assert.Equal(t, okf.TaskInProgress, r.v.Status, "the claim's status stands: the file read before it is not written back")
		assert.Equal(t, "Raced: edited", r.v.Title)
		assert.Equal(t, 3, r.v.Version, "created, claimed, edited")
		assert.True(t, r.v.Changed)
		c, lease, has := stored(t, r)
		assert.Equal(t, okf.TaskInProgress, okf.TaskStatusOf(c.Status))
		assert.Equal(t, "Raced: edited", c.Title)
		assert.Contains(t, c.Content, "status: in_progress\n")
		assert.Contains(t, c.Content, "Do it", "an absent field stays as it is")
		assert.True(t, has, "the claim's lease is still on the task")
		assert.Equal(t, r.tok.ID, lease.TokenID)
		assert.Equal(t, 1, editRows(t, r), "the refused round wrote no row")
	})

	t.Run("an expected version: the conflict, and nothing written", func(t *testing.T) {
		read := 1 // what the editor read, before the claim
		r := saveRaced(t, &read, false)
		require.ErrorIs(t, r.err, ErrVersionConflict)
		got, want, ok := StoredVersion(r.err)
		require.True(t, ok)
		assert.Equal(t, 2, got)
		assert.Equal(t, 1, want)
		c, lease, has := stored(t, r)
		assert.Equal(t, okf.TaskInProgress, okf.TaskStatusOf(c.Status))
		assert.Equal(t, 2, c.Version)
		assert.Equal(t, "raced", c.Title)
		assert.True(t, has)
		assert.Equal(t, r.tok.ID, lease.TokenID)
		assert.Equal(t, 0, editRows(t, r), "a refused write writes no row")
	})

	t.Run("another token's claim between the two: the holder's refusal", func(t *testing.T) {
		r := saveRaced(t, nil, true)
		require.ErrorIs(t, r.err, ErrForbidden)
		c, lease, has := stored(t, r)
		assert.Equal(t, okf.TaskInProgress, okf.TaskStatusOf(c.Status))
		assert.Equal(t, 2, c.Version)
		assert.Equal(t, "raced", c.Title, "nothing of the edit was written")
		assert.True(t, has)
		assert.NotEqual(t, r.tok.ID, lease.TokenID, "the claim is another token's, and it stands")
		assert.Equal(t, 0, editRows(t, r))
	})
}

// The board names the lane of every card, on the server's clock: a task in every lane, the reason
// of each in the attention lane, the health of each lease, the closed lane by status, and the first
// card of Ready as what task_claim next takes. A lease that ran out is named with its holder: the
// claim that holds Sixth was made with a lease of a nanosecond, by a second service over the same
// store.
func TestTaskBoardNamesTheLaneOfEveryCard(t *testing.T) {
	base := testdb.New(t)
	client, err := helixdb.New(base.URL())
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	plain, err := helixdb.New(base.URL())
	require.NoError(t, err)
	t.Cleanup(func() { _ = plain.Close() })
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	svc := New(store.New(client), nil, logger, Config{})
	brief := New(store.New(plain), nil, logger, Config{TaskLease: time.Nanosecond})
	tok := token(t, svc, store.ScopeWrite)
	binder := token(t, svc, store.ScopeWrite)
	made := map[string]string{}
	create := func(path, title string, deps ...string) string {
		t.Helper()
		v, err := svc.TaskCreate(t.Context(), tok, "kb", TaskInput{Path: path, Title: title, Body: "Do it", DependsOn: deps})
		require.NoError(t, err)
		made[title] = v.Path
		return v.Path
	}
	claim := func(path string) {
		t.Helper()
		_, err := svc.ClaimTask(t.Context(), tok, "kb", path, "holder")
		require.NoError(t, err)
	}
	first := create("tasks/a", "First")
	second := create("tasks/b", "Second", first)
	third := create("tasks/c", "Third")
	fourth := create("tasks/d", "Fourth")
	fifth := create("tasks/e", "Fifth", fourth)
	sixth := create("tasks/f", "Sixth")
	seventh := create("tasks/g", "Seventh")
	eighth := create("tasks/h", "Eighth")
	ninth := create("tasks/i", "Ninth")
	claim(fourth)
	_, err = svc.FailTask(t.Context(), tok, "kb", fourth, "", "gave up")
	require.NoError(t, err)
	_, err = brief.ClaimTask(t.Context(), binder, "kb", sixth, "binder")
	require.NoError(t, err)
	claim(seventh)
	claim(eighth)
	_, err = svc.CompleteTask(t.Context(), tok, "kb", eighth, "")
	require.NoError(t, err)
	_, err = svc.CancelTask(t.Context(), tok, "kb", ninth, "")
	require.NoError(t, err)

	board, err := svc.TaskBoard(t.Context(), tok, "kb", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{LaneReady, LaneWaiting, LaneInProgress, LaneAttention, LaneClosed}, laneNames(board), "the lanes in the board's order")
	assert.Equal(t, 9, board.Total)
	byLane := map[string]BoardLane{}
	for _, l := range board.Lanes {
		byLane[l.Lane] = l
	}
	paths := func(lane string) []string {
		out := make([]string, 0, len(byLane[lane].Cards))
		for _, c := range byLane[lane].Cards {
			out = append(out, c.Path)
		}
		return out
	}
	assert.Equal(t, []string{first, third}, paths(LaneReady), "in the board's order")
	assert.Equal(t, first, board.Next, "the first ready card is what task_claim next takes")
	assert.Equal(t, []string{second}, paths(LaneWaiting))
	assert.Equal(t, []string{seventh}, paths(LaneInProgress))
	assert.Equal(t, []string{fourth, fifth, sixth}, paths(LaneAttention))
	closed := byLane[LaneClosed]
	assert.Equal(t, 2, closed.Count)
	assert.Equal(t, &ClosedCount{Done: 1, Cancelled: 1, Today: 2}, closed.Closed, "the closed lane by status, and today's")
	assert.Equal(t, &AttentionCount{InProgress: 1, Open: 1, Failed: 1}, byLane[LaneAttention].Attention, "the attention lane by status")

	card := map[string]BoardCard{}
	for _, l := range board.Lanes {
		for _, c := range l.Cards {
			assert.Equal(t, l.Lane, c.Lane, "a card names its lane")
			card[c.Path] = c
		}
	}
	assert.Equal(t, ReasonFailed, card[fourth].Reason)
	assert.Equal(t, ReasonBlockedByAClosedTask, card[fifth].Reason)
	assert.Equal(t, []BoardDep{{Path: fourth, Title: "Fourth"}}, card[fifth].WaitsFor, "the failed one it waits for, by name")
	assert.Equal(t, ReasonLeaseRanOut, card[sixth].Reason)
	assert.Equal(t, LeaseRanOut, card[sixth].Health)
	require.NotNil(t, card[sixth].Lease, "a lease that ran out still names its holder")
	assert.Equal(t, "binder", card[sixth].Lease.Holder)
	assert.Equal(t, LeaseLive, card[seventh].Health)
	assert.Empty(t, card[seventh].Reason)
	assert.Empty(t, card[first].Health, "a card nobody holds carries no health")
	assert.Empty(t, card[first].Reason)
	assert.Equal(t, okf.TaskDone, card[eighth].Status, "done stays the status it is")
	assert.NotNil(t, card[eighth].ClosedAt)
	assert.Nil(t, card[first].ClosedAt)

	// A page: one card a lane, and a lane with more says so.
	board, err = svc.TaskBoard(t.Context(), tok, "kb", 1)
	require.NoError(t, err)
	for _, l := range board.Lanes {
		assert.Len(t, l.Cards, min(l.Count, 1), l.Lane)
	}
	assert.Equal(t, []bool{true, false, false, true, true}, moreOf(board))
}

func laneNames(board *TaskBoard) []string {
	out := make([]string, 0, len(board.Lanes))
	for _, l := range board.Lanes {
		out = append(out, l.Lane)
	}
	return out
}

func moreOf(board *TaskBoard) []bool {
	out := make([]bool, 0, len(board.Lanes))
	for _, l := range board.Lanes {
		out = append(out, l.More)
	}
	return out
}

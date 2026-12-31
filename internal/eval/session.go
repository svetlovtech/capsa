package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// The price of a session: the bytes of the answers a fixed sequence of calls makes — the start, a search,
// reads, and a task's handshakes for a curator — and the turns it takes. Quality is `eval run`'s; this is
// what an agent pays. The calls are made in process over the MCP server's own chain, every read inspected
// (nothing counted, no row), so the document is comparable between two builds on one stand.

// The session's profiles.
const (
	ProfileReader  = "reader"
	ProfileCurator = "curator"
)

// ParseProfile reads a profile's name.
func ParseProfile(s string) (string, error) {
	switch s {
	case ProfileReader, ProfileCurator:
		return s, nil
	}
	return "", fmt.Errorf("a profile is %s or %s", ProfileReader, ProfileCurator)
}

// A token's bytes, as an estimate: no tokenizer is run — OpenAI's own rule of thumb for English, and the
// figure the Russian text of a corpus of the product weighed. Hundredths, that the arithmetic stay whole.
const (
	bytesPerTokenEnglish = 360 // 3.6 bytes a token
	bytesPerTokenRussian = 220 // 2.2 bytes a token
)

// TokensEnglish estimates the tokens of size bytes of English.
func TokensEnglish(size int) int { return (size*100 + bytesPerTokenEnglish - 1) / bytesPerTokenEnglish }

// TokensRussian estimates the tokens of size bytes of Russian.
func TokensRussian(size int) int { return (size*100 + bytesPerTokenRussian - 1) / bytesPerTokenRussian }

// SessionTokens is the session's bytes in tokens, estimated for a text in English and for one in Russian.
type SessionTokens struct {
	English int `json:"english"`
	Russian int `json:"russian"`
}

// SessionCall is one call of the profile, a turn: the tool, its arguments as text, the outcome — `ok`, or
// the error an answer in error carries — and the bytes of its answer: the JSON a client reads, the first
// content's text, as the byte budget measures an answer.
type SessionCall struct {
	Tool   string `json:"tool"`
	Call   string `json:"call"`
	Status string `json:"status"`
	Bytes  int    `json:"bytes"`
	// Notes is how many notes of the task's journal the curator's claim carried in its answer: a run leaves
	// a note behind and the next claim reads it back, so a document whose claim carried any is set against
	// none. The reader's lines and a claim over an empty journal carry none.
	Notes int `json:"notes,omitempty"`
}

// SessionProfile is the document `capsa eval session` writes: the calls in the order the profile makes
// them, the bytes of every answer, their sum, the turns and the tokens.
type SessionProfile struct {
	Profile string        `json:"profile"`
	Slug    string        `json:"slug"`
	Calls   []SessionCall `json:"calls"`
	// Bytes is the sum of the answers' bytes; Turns the calls — a call a turn.
	Bytes   int           `json:"bytes"`
	Turns   int           `json:"turns"`
	Tokens  SessionTokens `json:"tokens"`
	Search  SessionSearch `json:"search"`
	At      string        `json:"at"`
	Version string        `json:"version"`
	Commit  string        `json:"commit"`
	// Configuration is every setting as `capsa config show` prints it, secrets masked.
	Configuration map[string]string `json:"configuration"`
	// Note says what the tokens are: estimates, no tokenizer.
	Note string `json:"note"`
}

// SessionSearch is how the search answered: its mode and, when the vectors did not answer, why the words did.
type SessionSearch struct {
	Mode           string `json:"mode"`
	FallbackReason string `json:"fallback_reason,omitempty"`
}

// SessionNote is the document's note on its tokens.
const SessionNote = "tokens are estimates: the bytes over 3.6 a token for English and 2.2 for Russian — no tokenizer is run"

// ErrSessionNotComparable names a document the compare cannot set against another.
var ErrSessionNotComparable = errors.New("the sessions are not comparable")

// ErrSessionNotADocument names a file that is not a session's document as the command writes one.
var ErrSessionNotADocument = errors.New("not a session's document")

// CheckDocument refuses a document the command did not write: a profile it does not know, no bundle or
// no call — an empty one would stand against another empty one and say that nothing grew.
func (p *SessionProfile) CheckDocument() error {
	switch {
	case p.Profile != ProfileReader && p.Profile != ProfileCurator:
		return fmt.Errorf("%w: the profile is %q, not %s or %s", ErrSessionNotADocument, p.Profile, ProfileReader, ProfileCurator)
	case strings.TrimSpace(p.Slug) == "":
		return fmt.Errorf("%w: no bundle is named", ErrSessionNotADocument)
	case len(p.Calls) == 0:
		return fmt.Errorf("%w: no call is recorded", ErrSessionNotADocument)
	}
	return nil
}

// SumSessions sets the sums of a profile from its calls: the bytes, the turns and the tokens. The
// search's line is the caller's: a document stands as its calls make it.
func (p *SessionProfile) Sum() {
	p.Bytes = 0
	for _, c := range p.Calls {
		p.Bytes += c.Bytes
	}
	p.Turns = len(p.Calls)
	p.Tokens = SessionTokens{English: TokensEnglish(p.Bytes), Russian: TokensRussian(p.Bytes)}
	p.Note = SessionNote
}

// SessionDelta is one figure before and after: the two values and the difference in bytes, in calls and
// in per cent — a hundredths of the before's, empty when the before is nought.
type SessionDelta struct {
	Before  int `json:"before"`
	After   int `json:"after"`
	Delta   int `json:"delta"`
	PerCent int `json:"percent"`
}

// delta is the difference of after from before.
func delta(before, after int) SessionDelta {
	return SessionDelta{Before: before, After: after, Delta: after - before, PerCent: perHundred(after-before, before)}
}

// perHundred is delta as hundredths of before, to the nearest — away from nought at a half; 0 when before is.
func perHundred(delta, before int) int {
	if before == 0 {
		return 0
	}
	n := delta * 100
	if n < 0 {
		return -((-n + before/2) / before)
	}
	return (n + before/2) / before
}

// SessionComparison sets one profile against another: the calls two by two, the sums, and whether the
// bytes grew over the gate.
type SessionComparison struct {
	Before  string             `json:"before"`
	After   string             `json:"after"`
	Profile string             `json:"profile"`
	Slug    string             `json:"slug"`
	Calls   []SessionCallDelta `json:"calls"`
	Bytes   SessionDelta       `json:"bytes"`
	Turns   SessionDelta       `json:"turns"`
	Tokens  SessionTokensDelta `json:"tokens"`
	// Growth: the bytes grew by more than SessionGrowthPerCent of the before's. The exit code.
	Growth bool `json:"growth"`
}

// SessionCallDelta is one call's bytes before and after.
type SessionCallDelta struct {
	Tool    string `json:"tool"`
	Call    string `json:"call"`
	Before  int    `json:"before"`
	After   int    `json:"after"`
	Delta   int    `json:"delta"`
	PerCent int    `json:"percent"`
}

// SessionTokensDelta is the tokens' estimates before and after.
type SessionTokensDelta struct {
	English SessionDelta `json:"english"`
	Russian SessionDelta `json:"russian"`
}

// SessionGrowthPerCent is the most a session's bytes may grow by: a tenth.
const SessionGrowthPerCent = 10

// CompareSessions sets after against before. The two are one profile of one bundle, call for call — a
// sequence another build's command made is not set against this one's, and neither are two documents
// whose claims carried notes of the task's journal, the same number or another: a claim reads the
// journal's head, its newest notes as many as fit, so two journals that fill it answer the same number of
// other notes; the notes are the stand's, not the build's, and would be read as growth. A curator's two
// documents are measured on a database each. ErrSessionNotComparable names the first difference.
func CompareSessions(before, after *SessionProfile) (*SessionComparison, error) {
	if err := before.CheckDocument(); err != nil {
		return nil, fmt.Errorf("the document before: %w", err)
	}
	if err := after.CheckDocument(); err != nil {
		return nil, fmt.Errorf("the document after: %w", err)
	}
	cmp := &SessionComparison{Profile: before.Profile, Slug: before.Slug}
	switch {
	case before.Profile != after.Profile:
		return nil, fmt.Errorf("%w: %s and %s", ErrSessionNotComparable, before.Profile, after.Profile)
	case before.Slug != after.Slug:
		return nil, fmt.Errorf("%w: the bundles %s and %s", ErrSessionNotComparable, before.Slug, after.Slug)
	case len(before.Calls) != len(after.Calls):
		return nil, fmt.Errorf("%w: %d calls and %d", ErrSessionNotComparable, len(before.Calls), len(after.Calls))
	}
	for i, b := range before.Calls {
		a := after.Calls[i]
		if b.Tool != a.Tool || b.Call != a.Call {
			return nil, fmt.Errorf("%w: call %d is %s %s and %s %s", ErrSessionNotComparable, i+1, b.Tool, b.Call, a.Tool, a.Call)
		}
		if b.Notes > 0 || a.Notes > 0 {
			// The journal stands between two runs on one stand, and a full journal answers two claims alike:
			// the count would match and the bytes would not.
			return nil, fmt.Errorf("%w: call %d %s carried %d notes of the task's journal and %d — the notes are the stand's, not the build's; a curator's two documents are measured on a database each", ErrSessionNotComparable, i+1, b.Tool, b.Notes, a.Notes)
		}
		d := delta(b.Bytes, a.Bytes)
		cmp.Calls = append(cmp.Calls, SessionCallDelta{Tool: b.Tool, Call: b.Call, Before: d.Before, After: d.After, Delta: d.Delta, PerCent: d.PerCent})
	}
	cmp.Bytes = delta(before.Bytes, after.Bytes)
	cmp.Turns = delta(before.Turns, after.Turns)
	cmp.Tokens = SessionTokensDelta{English: delta(before.Tokens.English, after.Tokens.English), Russian: delta(before.Tokens.Russian, after.Tokens.Russian)}
	cmp.Growth = grew(before.Bytes, after.Bytes)
	return cmp, nil
}

// grew says whether after is over before by more than SessionGrowthPerCent: a nought before grows on any byte.
func grew(before, after int) bool {
	if before == 0 {
		return after > 0
	}
	return after*100 > before*(100+SessionGrowthPerCent)
}

// Text is the comparison as lines: the sums, then a call a line; the last line is the verdict.
func (c *SessionComparison) Text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s session of %s: before %s, after %s\n", c.Profile, c.Slug, c.Before, c.After)
	writeDelta(&b, "bytes", c.Bytes)
	fmt.Fprintf(&b, "turns %d -> %d (%+d)\n", c.Turns.Before, c.Turns.After, c.Turns.Delta)
	fmt.Fprintf(&b, "tokens (estimates) english %d -> %d (%+d), russian %d -> %d (%+d)\n",
		c.Tokens.English.Before, c.Tokens.English.After, c.Tokens.English.Delta, c.Tokens.Russian.Before, c.Tokens.Russian.After, c.Tokens.Russian.Delta)
	for _, call := range c.Calls {
		fmt.Fprintf(&b, "  %s %s: ", call.Tool, call.Call)
		writeDelta(&b, "", delta(call.Before, call.After))
	}
	if c.Growth {
		fmt.Fprintf(&b, "REGRESSED: the session's bytes grew by more than %d per cent\n", SessionGrowthPerCent)
	} else {
		fmt.Fprintf(&b, "ok: the session's bytes grew by at most %d per cent\n", SessionGrowthPerCent)
	}
	return b.String()
}

func writeDelta(b *strings.Builder, name string, d SessionDelta) {
	if name != "" {
		b.WriteString(name + " ")
	}
	if d.Before > 0 {
		fmt.Fprintf(b, "%d -> %d (%+d, %+d%%)\n", d.Before, d.After, d.Delta, d.PerCent)
		return
	}
	fmt.Fprintf(b, "%d -> %d (%+d)\n", d.Before, d.After, d.Delta)
}

// SessionCaller makes one call of the profile as a client of the door does, and answers the text of the
// tool's answer — the first content's text, the JSON a model reads — and whether the tool answered in
// error. err is a call that did not answer.
type SessionCaller interface {
	Call(ctx context.Context, tool string, args map[string]any) (text string, failed bool, err error)
}

// The profile's calls, in their order: the start — who the token is, the bundle's listing —, one search
// (the default page), three reads in one batch; a curator then claims a task, notes it and completes it.
// The text and the page are fixed, that two builds answer the same calls.
const (
	// SessionQuery is the search's text: a word of each document of testdata/smoke.
	SessionQuery = "lighthouse telemetry rollout"
	// SessionListLimit is the listing's page.
	SessionListLimit = 20
	// SessionReads is how many documents the batch reads.
	SessionReads = 3
	// SessionTaskPath is where the curator's task stands in the bundle.
	SessionTaskPath = "tasks/eval-session-price"
	// SessionTaskNote is the curator's note.
	SessionTaskNote = "Measured: the claim, this note and the completion are three calls of the curator's session."
)

// SessionTask is the curator's task as the run writes it before its calls: open, addressed to nobody,
// depending on nothing.
const SessionTask = `---
type: Task
title: The price of a session
description: The task the curator's session claims, notes and completes; written open before every run.
status: open
---

The task stands for the measurement alone. Its content never changes: what is measured is what the
task tools answer to a claim, a note and a completion.
`

// SessionOptions is what a run measures and what its document says of itself.
type SessionOptions struct {
	Profile       string
	Slug          string
	Query         string
	Version       string
	Commit        string
	Configuration map[string]string
}

// SessionOK is the status of a call that answered; a call in error carries the error's text in its place,
// cut to statusMaxRunes.
const (
	SessionOK      = "ok"
	statusMaxRunes = 200
)

// cutRunes is s cut to its first n runes.
func cutRunes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// ErrSessionCallFailed says a call of the profile answered in error; the document names each.
var ErrSessionCallFailed = errors.New("a call of the session answered in error")

// ResetSessionTask writes the curator's task open at SessionTaskPath: made where the bundle has none, and
// written over what an earlier run left — noted, completed — so that every run claims the same task. A run
// that stopped after its claim left the task in progress under this token's lease: the lease is released
// first, that the run's claim be a claim and not a renewal. A lease another token holds refuses the reset.
func ResetSessionTask(ctx context.Context, svc *service.Service, tok *store.Token, slug string) error {
	var opts []service.WriteOption
	v, err := svc.GetConcept(ctx, tok, slug, SessionTaskPath)
	switch {
	case err == nil:
		// A run that stopped after its claim leaves the task in progress under this token's lease, and the
		// next claim would renew it — another answer, other bytes. The lease is released first, by its
		// holder: a lease another token holds refuses the release and the reset with it.
		if v.Status == okf.TaskInProgress {
			if v, err = svc.ReleaseTask(ctx, tok, slug, SessionTaskPath); err != nil {
				return fmt.Errorf("eval session: the curator's task at %s is claimed, and its lease is not this command's to release; it stands until it runs out, then run again: %w", SessionTaskPath, err)
			}
		}
		opts = append(opts, service.ExpectVersion(v.Version))
	case !errors.Is(err, service.ErrNotFound):
		return fmt.Errorf("eval session: %w", err)
	}
	if _, _, err := svc.PutConcept(ctx, tok, slug, SessionTaskPath, SessionTask, opts...); err != nil {
		return fmt.Errorf("eval session: the curator's task at %s was not written open — a lease of an earlier run stands on it until it runs out; then run again: %w", SessionTaskPath, err)
	}
	return nil
}

// RunSession makes the profile's calls in their order and answers the document; o is read, never kept. The batch reads the search's
// first hits, then the listing's first paths, as many as SessionReads. A call that answered in error is a line
// with its status, and the run ends in ErrSessionCallFailed once the calls are made — the document is the
// caller's to write first.
func RunSession(ctx context.Context, c SessionCaller, o *SessionOptions, at time.Time) (*SessionProfile, error) {
	if _, err := ParseProfile(o.Profile); err != nil {
		return nil, fmt.Errorf("eval session: %w", err)
	}
	if o.Query == "" {
		o.Query = SessionQuery
	}
	p := &SessionProfile{Profile: o.Profile, Slug: o.Slug, At: at.UTC().Format(time.RFC3339), Version: o.Version, Commit: o.Commit, Configuration: o.Configuration}
	if err := p.call(ctx, c, "memory_whoami", map[string]any{}, nil); err != nil {
		return nil, err
	}
	var listing struct {
		Concepts []struct {
			Path string `json:"path"`
		} `json:"concepts"`
	}
	if err := p.call(ctx, c, "memory_list", map[string]any{"bundle": o.Slug, "limit": SessionListLimit}, &listing); err != nil {
		return nil, err
	}
	var found struct {
		Mode     string `json:"mode"`
		Fallback string `json:"fallback_reason"`
		Hits     []struct {
			Path string `json:"path"`
		} `json:"hits"`
	}
	if err := p.call(ctx, c, "memory_search", map[string]any{"bundle": o.Slug, "query": o.Query}, &found); err != nil {
		return nil, err
	}
	p.Search = SessionSearch{Mode: found.Mode, FallbackReason: found.Fallback}
	var paths []string
	var hits, listed []string
	for _, h := range found.Hits {
		hits = append(hits, h.Path)
	}
	for _, c := range listing.Concepts {
		listed = append(listed, c.Path)
	}
	for _, list := range [][]string{hits, listed} {
		for _, path := range list {
			if path != "" && !slices.Contains(paths, path) {
				paths = append(paths, path)
			}
		}
	}
	if len(paths) == 0 {
		if failedCalls(p) > 0 {
			// The calls that failed are the document's: answered before the bundle's emptiness is named.
			return p.end()
		}
		return nil, fmt.Errorf("eval session: the bundle %s has no concept to read", o.Slug)
	}
	paths = paths[:min(len(paths), SessionReads)]
	items := make([]map[string]string, len(paths))
	for i, path := range paths {
		items[i] = map[string]string{"path": path}
	}
	if err := p.call(ctx, c, "memory_get", map[string]any{"bundle": o.Slug, "items": items}, nil); err != nil {
		return nil, err
	}
	if o.Profile == ProfileCurator {
		task := map[string]any{"bundle": o.Slug, "path": SessionTaskPath}
		var claim struct {
			Task struct {
				Notes []struct{} `json:"notes"`
			} `json:"task"`
		}
		if err := p.call(ctx, c, "task_claim", task, &claim); err != nil {
			return nil, err
		}
		// The claim's line says how many notes its answer carried: the compare sets no document against another
		// whose claim carried any.
		p.Calls[len(p.Calls)-1].Notes = len(claim.Task.Notes)
		if err := p.call(ctx, c, "task_note", map[string]any{"bundle": o.Slug, "path": SessionTaskPath, "text": SessionTaskNote}, nil); err != nil {
			return nil, err
		}
		if err := p.call(ctx, c, "task_update", map[string]any{"bundle": o.Slug, "path": SessionTaskPath, "action": "complete"}, nil); err != nil {
			return nil, err
		}
	}
	return p.end()
}

// end sums the document and says, in ErrSessionCallFailed, how many of its calls answered in error: the
// document is answered with it, naming each.
func (p *SessionProfile) end() (*SessionProfile, error) {
	p.Sum()
	if n := failedCalls(p); n > 0 {
		return p, fmt.Errorf("%w: %d of %d", ErrSessionCallFailed, n, len(p.Calls))
	}
	return p, nil
}

// failedCalls counts the lines in error.
func failedCalls(p *SessionProfile) (n int) {
	for _, call := range p.Calls {
		if call.Status != SessionOK {
			n++
		}
	}
	return n
}

// call makes one call of the profile and keeps its line: the tool, its arguments as they were sent, the
// status and the bytes of the answer. into is read from an answer that is not in error; a text that is not
// the JSON asked of it leaves it as it was.
func (p *SessionProfile) call(ctx context.Context, c SessionCaller, tool string, args map[string]any, into any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return fmt.Errorf("%s: the arguments: %w", tool, err)
	}
	text, failed, err := c.Call(ctx, tool, args)
	if err != nil {
		return fmt.Errorf("%s: %w", tool, err)
	}
	line := SessionCall{Tool: tool, Call: string(raw), Status: SessionOK, Bytes: len(text)}
	if failed {
		line.Status = cutRunes(strings.TrimSpace(text), statusMaxRunes)
	}
	p.Calls = append(p.Calls, line)
	if !failed && into != nil {
		_ = json.Unmarshal([]byte(text), into) //nolint:errchkjson // a shape the door did not answer leaves the field as it was
	}
	return nil
}

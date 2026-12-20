package service

// A person confirms a document current: a `verified` event is spliced into the frontmatter by the service's own line
// edits, a document that is stale gets `stale_after` a year ahead, and the write is one request with its own row.

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// ErrNotVerifiable marks a confirmation that cannot be written as it was asked: a frontmatter that does not read as a
// mapping, a `verified` key that would not read as the stored events and the new one, or a value beside the two keys
// that would not read as it did. Nothing is written.
var ErrNotVerifiable = errors.New("capsa: cannot confirm")

// humanScheme is the scheme of a person's actor (OKF §7): a `human:` verifier is what makes a concept's trust tier
// human-reviewed.
const humanScheme = "human:"

// verifiedKey and staleAfterKey are the two keys of the frontmatter a confirmation writes.
const (
	verifiedKey   = "verified"
	staleAfterKey = "stale_after"
)

// ConfirmCurrent is a person's word that they read the document and found it current (OKF §5.2). A `verified` event —
// by `human:` and the login, at the server's clock — is spliced into the frontmatter line by line, never composed by a
// caller, and a document that is stale — `stale_after` passed, or one that could not be read — gets `stale_after` one
// year from this day; one that is not stale keeps it as written. The text under the badge is not changed and no
// generation is stamped, so the concept reads as verified. The same login the same day (UTC) is a no-op success — no
// second event, no row, the version as it stands — whatever expected_version names. Then expected_version is checked as
// on every write, and 0 is refused. A Task is refused (its body is the task tools' to write), a token without `admin`, a
// bundle the token may not touch or that is read-only. The guard of a frontmatter edit holds: after the splice every
// other root value reads as it did and the two keys read as written, or nothing is written (ErrNotVerifiable). The
// write is one request with its own audit row, concept.verify. The answer is the concept view, as a put answers it.
// No model is called: the body is the stored one's, so its chunks are cut again from the same text, and the ones
// pending stay pending for the worker (leavingChunks) — the write indexes nothing itself.
func (s *Service) ConfirmCurrent(ctx context.Context, tok *store.Token, slug, conceptPath, login string, opts ...WriteOption) (*ConceptView, error) {
	by := humanScheme + login
	o := writeOpts(opts)
	if !tok.HasScope(store.ScopeAdmin) {
		return nil, &policyError{
			reason: fmt.Sprintf("a verified event is written by an %q token alone, and %s has none of it", store.ScopeAdmin, tok.Name),
			cause:  ErrForbidden,
		}
	}
	if err := ValidatePath(conceptPath); err != nil {
		return nil, err
	}
	p := NormalizePath(conceptPath)
	now := time.Now()
	// A confirmation creates no bundle: an unknown slug stays unknown, and a foreign one as well.
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, err
	}
	if err := bundlePolicy(tok, b); err != nil {
		return nil, err
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, err
	}
	cur, err := repo.GetConcept(ctx, b.ID, p)
	if err != nil {
		return nil, fmt.Errorf("confirm %s: %w", p, err)
	}
	if cur.Type == okf.TaskType {
		return nil, fmt.Errorf("%w: %s", ErrTaskBody, p)
	}
	if verifiedToday(cur.Content, path.Dir(p), by, now) {
		return s.view(ctx, b, cur)
	}
	if o.versionChecked && o.expectedVersion < 1 {
		return nil, fmt.Errorf("%w: %d; a confirmation needs a stored version, 1 or more", ErrInvalidVersion, o.expectedVersion)
	}
	if o.versionChecked && cur.Version != o.expectedVersion {
		return nil, &store.VersionConflictError{Path: p, Stored: cur.Version, Expected: o.expectedVersion}
	}
	stale := cur.StaleMalformed || (cur.StaleAfter != nil && !now.Before(*cur.StaleAfter))
	content, err := confirmedContent(cur.Content, okf.Event{By: by, At: verificationAt(now, cur.Content, path.Dir(p)), HasAt: true}, stale, now)
	if err != nil {
		return nil, fmt.Errorf("confirm %s: %w", p, err)
	}
	v, _, err := s.PutConcept(ctx, tok, slug, p, content,
		append(orExpected(opts, cur.Version), auditAs(store.ActionConceptVerify, map[string]any{"by": by}), keepingGeneration(), leavingChunks())...)
	if err != nil {
		return nil, fmt.Errorf("confirm %s: %w", p, err)
	}
	return v, nil
}

// verificationAt is the instant of a confirmation's event: the server's clock at a whole second, or one second
// after the stored generation's stamp where that stands later. A body edit can carry the stamp into the next second
// while this clock reads the one before, and an event under the stamp would leave the tier unverified (OKF §5.3)
// while the same-day no-op refused a second attempt. A stamp that is not there, or a file that does not read, is none.
func verificationAt(now time.Time, content, dir string) time.Time {
	at := now.UTC().Truncate(time.Second)
	c, err := okf.ParseConcept("", dir, []byte(content))
	if err != nil || c.Generated == nil || !c.Generated.HasAt {
		return at
	}
	if after := c.Generated.At.Add(time.Second); after.After(at) {
		return after
	}
	return at
}

// verifiedToday says whether the file already carries the actor's event of this day (UTC): a second one would say
// nothing the first did not. An event is this request's when its `at` stands on the request's day — a confirmation at
// the day's first second over a stamp at yesterday's last lands there — or when it stands a second after the stored
// generation's stamp (put there by verificationAt) and the stamp is of the request's day — a confirmation made before
// midnight and advanced into to-morrow. The file carries `by` and `at` alone and nothing in it tells the two apart,
// so the retry finds its event under either reading. A file that does not parse has none.
func verifiedToday(content, dir, by string, now time.Time) bool {
	c, err := okf.ParseConcept("", dir, []byte(content))
	if err != nil {
		return false
	}
	today := now.UTC().Format(time.DateOnly)
	var stamp time.Time
	var stampDay string
	if c.Generated != nil && c.Generated.HasAt {
		stamp = c.Generated.At
		stampDay = stamp.UTC().Format(time.DateOnly)
	}
	for _, e := range c.Verified {
		if e.By != by {
			continue
		}
		if e.At.UTC().Format(time.DateOnly) == today {
			return true
		}
		if stampDay != "" && stampDay == today && e.At.Equal(stamp.Add(time.Second)) {
			return true
		}
	}
	return false
}

// confirmedContent is the file with its `verified` key reading as it read — every event, a bare mapping being one — and
// the new event after them, and, when the document is stale, its `stale_after` one year from this day. The lines are
// spliced: the delimiters, the body and every line beside the key's own stay byte for byte. The guard reads the result
// back: every other root value as it was, the two keys as written — or the refusal, and nothing is written.
func confirmedContent(content string, e okf.Event, stale bool, now time.Time) (string, error) {
	front, body, ok := okf.SplitFrontmatter(content)
	if !ok {
		return "", ErrInvalidConcept
	}
	before, err := fmValues(front.Text())
	if err != nil {
		return "", fmt.Errorf("%w: the frontmatter does not read as a mapping", ErrNotVerifiable)
	}
	lines := front.Lines
	at, end, indent, err := keyLine(front, verifiedKey)
	if err != nil {
		return "", fmt.Errorf("%w: the frontmatter does not read as a mapping", ErrNotVerifiable)
	}
	if at < 0 {
		// No key in the plain form: the new one goes where a set puts a missing key, at the root's indentation.
		indent = rootIndent(lines)
	}
	block, expected, err := verifiedBlock(before[verifiedKey], e, indent, lineBreak(front.Open))
	if err != nil {
		return "", err
	}
	out := make([]string, 0, len(lines)+len(block))
	if at < 0 {
		doc := documentEnd(lines, before, end)
		out = append(out, lines[:doc]...)
		out = append(out, block...)
		out = append(out, lines[doc:]...)
	} else {
		out = append(out, lines[:at]...)
		out = append(out, block...)
		out = append(out, lines[end:]...)
	}
	front.Lines = out
	spliced := front.String() + body
	var staleAfter string
	if stale {
		staleAfter = now.UTC().AddDate(1, 0, 0).Format(time.DateOnly)
		if spliced, err = setFrontmatterKeys(spliced, map[string]string{staleAfterKey: staleAfter}); err != nil {
			return "", fmt.Errorf("%w: %w", ErrNotVerifiable, err)
		}
	}
	after, err := fmValues(frontmatterText(spliced))
	if err != nil {
		return "", fmt.Errorf("%w: the frontmatter does not read as a mapping after the splice", ErrNotVerifiable)
	}
	for k, v := range before {
		if confirmWrites(k, staleAfter != "") {
			continue
		}
		if w, ok := after[k]; !ok || !equalValues(v, w) {
			return "", fmt.Errorf("%w: %s would not read as it did", ErrNotVerifiable, k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok && !confirmWrites(k, staleAfter != "") {
			return "", fmt.Errorf("%w: %s would be added", ErrNotVerifiable, k)
		}
	}
	if v, ok := after[verifiedKey]; !ok || !equalValues(v, expected) {
		return "", fmt.Errorf("%w: %s would not read as the stored events and the new one", ErrNotVerifiable, verifiedKey)
	}
	if staleAfter != "" {
		// The renewed key reads as the date alone, as a set's guard asks of it.
		alone, err := fmValues(staleAfterKey + ": " + staleAfter + "\n")
		if v, ok := after[staleAfterKey]; err != nil || !ok || !equalValues(v, alone[staleAfterKey]) {
			return "", fmt.Errorf("%w: %s would not read as written", ErrNotVerifiable, staleAfterKey)
		}
	}
	return spliced, nil
}

// confirmWrites says whether the key is one the confirmation writes — the two it may change among the root's.
func confirmWrites(key string, stale bool) bool {
	return key == verifiedKey || (stale && key == staleAfterKey)
}

// frontmatterText is the frontmatter block of a file, as its values read.
func frontmatterText(content string) string {
	front, _, ok := okf.SplitFrontmatter(content)
	if !ok {
		return ""
	}
	return front.Text()
}

// verifiedBlock is the `verified` key's lines — the key and its items as a block sequence, each an event with `by`
// first and `at` second, indented under the key with the file's line break — and the sequence as it reads. old is the
// key's value as the stored file read it: a list, or a bare mapping, which is one event.
func verifiedBlock(old any, e okf.Event, indent, nl string) (lines []string, expected any, err error) {
	seq := &yaml.Node{Kind: yaml.SequenceNode}
	for _, item := range verifiedItems(old) {
		m, ok := item.(map[string]any)
		if !ok {
			var n yaml.Node
			if err = n.Encode(item); err != nil {
				return nil, nil, fmt.Errorf("%w: %w", ErrNotVerifiable, err)
			}
			seq.Content = append(seq.Content, &n)
			continue
		}
		seq.Content = append(seq.Content, eventNode(m))
	}
	seq.Content = append(seq.Content, eventNode(map[string]any{"by": e.By, "at": e.At}))
	raw, err := yaml.Marshal(seq)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrNotVerifiable, err)
	}
	var read any
	if err = yaml.Unmarshal(raw, &read); err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrNotVerifiable, err)
	}
	in := indent + "  "
	lines = []string{indent + verifiedKey + ":" + nl}
	for item := range strings.SplitSeq(strings.TrimSuffix(string(raw), "\n"), "\n") {
		lines = append(lines, in+item+nl)
	}
	return lines, read, nil
}

// verifiedItems is a `verified` value as a list of events: a list as it is, a bare mapping one event, any other
// value one item as it reads — nothing of what a reader read under the key is dropped.
func verifiedItems(old any) []any {
	switch v := old.(type) {
	case nil:
		return nil
	case []any:
		return v
	default:
		return []any{v}
	}
}

// eventNode is a decoded event as a mapping node with `by` first and `at` second, as §5.2 writes an event; every
// other key follows in the encoder's order.
func eventNode(m map[string]any) *yaml.Node {
	n := &yaml.Node{Kind: yaml.MappingNode}
	add := func(k string) {
		v, ok := m[k]
		if !ok {
			return
		}
		var value yaml.Node
		if err := value.Encode(v); err != nil {
			return
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}, &value)
	}
	for _, k := range []string{"by", "at"} {
		add(k)
	}
	for _, k := range slices.Sorted(maps.Keys(m)) {
		if k != "by" && k != "at" {
			add(k)
		}
	}
	return n
}

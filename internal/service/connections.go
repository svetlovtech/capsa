package service

// A connection's doors and its pass (docs/files.md §3, §4): a folder of a provider one bundle's files are
// followed by. The doors are the admin API's alone — the token's restriction as on every write, a foreign
// bundle as an unknown one — and the views carry the row without the secret. The pass is the worker's: a page of
// changes behind the cursor the connection keeps, each change the asset's row through its concept's own write,
// the cursor written under the one the pass read. The bytes are never fetched here: an agent's ask fetches them
// (the read door). The secret is read in sourceOf alone, built into the provider's Source and handed to nothing
// else — never a listing, a log line, an error or an answer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"time"

	"github.com/svetlovtech/capsa/internal/source"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

const (
	// ConnectionActor is who the pass writes through and as whom its audit rows stand.
	connectionActor = "worker:connection"
	// defaultConnectionPage is the most changes one pass of a connection reads unless the setting names another.
	defaultConnectionPage = 100
	// connectionInterval is when the next pass is due after one that kept its cursor.
	connectionInterval = time.Minute
	// A refusal's delay doubles from a minute to an hour.
	connectionMinDelay = time.Minute
	connectionMaxDelay = time.Hour
	// connectionFetchReader is what an asset's answer says of its text while its bytes are not fetched.
	connectionFetchReader = "none: the file's bytes are not fetched yet"
	// connectionGoneReader is what a gone asset's answer says of its text.
	connectionGoneReader = "none: the source lost the file"
)

// connectionBody is the concept's text while the file's bytes are not fetched: the file's facts as the pass
// read them, in a sentence. The row of the assets rides the concept's write, and a write of unchanged content
// writes nothing — so a changed file must change its concept: the size and the time are in the body.
func connectionBody(c *store.Connection, ch *source.Change) string {
	return fmt.Sprintf("The file %s of the connection «%s» at the source: %s, %d bytes, modified %s. Its text is read when an agent asks for its bytes.",
		ch.Name, c.Title, ch.MediaType, ch.Size, ch.ModifiedAt.UTC().Format(time.RFC3339))
}

// connectionGoneBody is the concept's text of a file the source lost.
func connectionGoneBody(a *store.Asset) string {
	return fmt.Sprintf("The source lost the file %s. Its bytes, where they were fetched, are in the store.", a.Name)
}

// connectionToken is what the pass writes through: a token of the whole installation, named for the audit log.
var connectionToken = &store.Token{Name: connectionActor, Scopes: []string{store.ScopeRead, store.ScopeWrite}}

// SetSources names the registry of the providers a connection's Source is built by — the composition root
// registers gdrive, dropbox and yandex. Nil: no provider is known, and no connection is made.
func (s *Service) SetSources(r *source.Registry) { s.sources = r }

// SetSourceClient names the client the sources talk by: a test's own, to its fake. Nil: each provider's default,
// to the provider's hosts alone. Set before a pass runs.
func (s *Service) SetSourceClient(c *http.Client) { s.sourceClient = c }

// Connection answers one connection of a bundle — its row without the secret; another bundle's as an unknown one.
func (s *Service) Connection(ctx context.Context, tok *store.Token, slug string, id int64) (*store.Connection, error) {
	repo, b, err := s.connectionBundle(ctx, tok, slug, false)
	if err != nil {
		return nil, err
	}
	return s.connectionOf(ctx, repo, b, id)
}

// ConnectionInput is a connection as a door takes it: the settings whole, the provider at the make, and the
// secret where one is given — the JSON the provider's page asks for, pasted by an administrator; at a change an
// absent one leaves the secret as it stands.
type ConnectionInput struct {
	Provider  string          `json:"provider"`
	Title     string          `json:"title"`
	Root      string          `json:"root"`
	MimeTypes []string        `json:"mime_types"`
	MaxMB     int             `json:"max_mb"`
	State     string          `json:"state"`
	Secret    json.RawMessage `json:"secret"`
}

func (in *ConnectionInput) row() *store.Connection {
	return &store.Connection{Provider: in.Provider, Title: in.Title, Root: in.Root, MimeTypes: in.MimeTypes,
		MaxMB: in.MaxMB, State: in.State}
}

// FillFrom completes a change's body where the door takes it in part: what the body leaves out stays as the
// connection's — the title, the root, the mime types (an empty list is given as one), the bound and the state.
func (in *ConnectionInput) FillFrom(cur *store.Connection) {
	if in.Title == "" {
		in.Title = cur.Title
	}
	if in.Root == "" {
		in.Root = cur.Root
	}
	if in.MimeTypes == nil {
		in.MimeTypes = cur.MimeTypes
	}
	if in.MaxMB == 0 {
		in.MaxMB = cur.MaxMB
	}
	if in.State == "" {
		in.State = cur.State
	}
}

// mayAdmin is the service's own check of the admin scope: the doors of a connection are the admin API's alone.
func mayAdmin(tok *store.Token) error {
	if tok.HasScope(store.ScopeAdmin) {
		return nil
	}
	return &policyError{reason: fmt.Sprintf("this token (%s) has no %q scope", tok.Name, store.ScopeAdmin), cause: ErrForbidden}
}

// Connections answers the connections of a bundle — their rows, without their secrets.
func (s *Service) Connections(ctx context.Context, tok *store.Token, slug string) ([]store.Connection, error) {
	repo, b, err := s.connectionBundle(ctx, tok, slug, false)
	if err != nil {
		return nil, err
	}
	cs, err := repo.ListConnections(ctx, b.ID)
	if err != nil {
		return nil, wrap("list connections", err)
	}
	return cs, nil
}

// Providers answers the registry's names — the providers a connection can be made of, in order. The console's
// page offers them; a list written in the page would lie the day a provider is added. No registry: none.
func (s *Service) Providers() []string {
	if s.sources == nil {
		return []string{}
	}
	return s.sources.Names()
}

// CreateConnection makes a connection of a bundle: the provider known, the secret and the settings taken by the
// provider's build — before anything is written, and with no request sent — the bound under the service's own.
// Its first pass is due at once.
func (s *Service) CreateConnection(ctx context.Context, tok *store.Token, slug string, in *ConnectionInput) (*store.Connection, error) {
	repo, b, err := s.connectionBundle(ctx, tok, slug, true)
	if err != nil {
		return nil, err
	}
	c := in.row()
	c.BundleID, c.NextPassAt = b.ID, s.now()
	if c.State == "" {
		c.State = store.ConnectionActive
	}
	if err := s.checkConnection(c, in.Secret, true); err != nil {
		return nil, err
	}
	out, err := repo.CreateConnection(ctx, c, string(in.Secret), store.AuditRow{TokenID: tok.ID, Actor: tok.Name, Action: store.ActionConnectionCreate})
	if err != nil {
		return nil, wrap("create connection", err)
	}
	return out, nil
}

// UpdateConnection changes a connection's settings whole — the title, the root, the mime types, the bound, the
// state — and its secret where one is given. The provider is the connection's: a name that is not it is refused.
// A connection of another bundle answers as an unknown one.
func (s *Service) UpdateConnection(ctx context.Context, tok *store.Token, slug string, id int64, in *ConnectionInput) (*store.Connection, error) {
	repo, b, err := s.connectionBundle(ctx, tok, slug, true)
	if err != nil {
		return nil, err
	}
	cur, err := s.connectionOf(ctx, repo, b, id)
	if err != nil {
		return nil, err
	}
	c := in.row()
	c.BundleID, c.Provider = b.ID, cur.Provider
	if in.Provider != "" && in.Provider != cur.Provider {
		return nil, &policyError{reason: "a connection's provider is its own; make another connection for " + in.Provider, cause: ErrForbidden}
	}
	if c.State == "" {
		c.State = cur.State
	}
	if err := s.checkConnection(c, in.Secret, false); err != nil {
		return nil, err
	}
	out, err := repo.UpdateConnection(ctx, id, c, string(in.Secret), store.AuditRow{TokenID: tok.ID, Actor: tok.Name,
		Action: store.ActionConnectionUpdate, Extra: map[string]any{"connection": id}})
	if err != nil {
		return nil, wrap("update connection", err)
	}
	return out, nil
}

// DeleteConnection drops a connection. The assets stay — their connection becomes NULL — and their bytes stay.
func (s *Service) DeleteConnection(ctx context.Context, tok *store.Token, slug string, id int64) error {
	repo, b, err := s.connectionBundle(ctx, tok, slug, true)
	if err != nil {
		return err
	}
	if _, err := s.connectionOf(ctx, repo, b, id); err != nil {
		return err
	}
	if err := repo.DeleteConnection(ctx, id, store.AuditRow{TokenID: tok.ID, Actor: tok.Name,
		Action: store.ActionConnectionDelete, Extra: map[string]any{"connection": id}}); err != nil {
		return wrap("delete connection", err)
	}
	return nil
}

// SyncConnection is a hand's «sync now»: the next pass at once, and the pass run in line for that connection,
// answering its counts. A connection not active — paused, or refused until its secret is changed — is not
// synced: it answers ErrForbidden.
func (s *Service) SyncConnection(ctx context.Context, tok *store.Token, slug string, id int64) (*ConnectionCounts, error) {
	repo, b, err := s.connectionBundle(ctx, tok, slug, true)
	if err != nil {
		return nil, err
	}
	cur, err := s.connectionOf(ctx, repo, b, id)
	if err != nil {
		return nil, err
	}
	if cur.State != store.ConnectionActive {
		return nil, &policyError{reason: fmt.Sprintf("the connection %d is %s; make it active to sync it", id, cur.State), cause: ErrForbidden}
	}
	if err := repo.ConnectionDue(ctx, id); err != nil {
		return nil, wrap("connection due", err)
	}
	counts, _, err := s.passConnection(ctx, repo, cur)
	return &counts, err
}

// connectionBundle is what every door asks first: the admin scope, the write scope where the door writes, the
// bundle — through the token's restriction, a foreign one as an unknown one — its policy and its store.
func (s *Service) connectionBundle(ctx context.Context, tok *store.Token, slug string, writes bool) (store.Store, *store.Bundle, error) {
	if err := mayAdmin(tok); err != nil {
		return nil, nil, err
	}
	if writes {
		if err := mayWrite(tok); err != nil {
			return nil, nil, err
		}
	}
	b, err := s.bundle(ctx, slug)
	if err != nil {
		return nil, nil, err
	}
	if err := visible(tok, b); err != nil {
		return nil, nil, err
	}
	if writes {
		if err := bundlePolicy(tok, b); err != nil {
			return nil, nil, err
		}
		if err := writable(b); err != nil {
			return nil, nil, err
		}
	}
	repo, err := s.storeOf(ctx, b)
	if err != nil {
		return nil, nil, err
	}
	return repo, b, nil
}

// connectionOf answers the connection id names in the bundle — another bundle's as an unknown one.
func (s *Service) connectionOf(ctx context.Context, repo store.Connections, b *store.Bundle, id int64) (*store.Connection, error) {
	c, err := repo.GetConnection(ctx, id)
	if errors.Is(err, store.ErrNotFound) || (err == nil && c.BundleID != b.ID) {
		return nil, fmt.Errorf("%w: the connection %d", store.ErrNotFound, id)
	}
	if err != nil {
		return nil, wrap("get connection", err)
	}
	return c, nil
}

// checkConnection refuses a connection the store or a provider takes not, before anything is written: the
// provider stands in the registry; the secret — due at the make — builds a Source with the settings, and no
// request is sent by it; the bound is under the service's own, CAPSA_FILE_MAX_MB.
func (s *Service) checkConnection(c *store.Connection, secret json.RawMessage, need bool) error {
	if err := c.Check(); err != nil {
		return &policyError{reason: "a connection's provider, title and root are due, its bound a megabyte at least, its state active or paused", cause: err}
	}
	if s.sources == nil || !s.sources.Has(c.Provider) {
		return &policyError{reason: "no source provider stands under " + c.Provider, cause: ErrForbidden}
	}
	if ceiling := int(s.FileMaxBytes() >> 20); c.MaxMB > ceiling {
		return &policyError{reason: fmt.Sprintf("the connection's bound is over the service's own, %d MB", ceiling), cause: ErrForbidden}
	}
	if len(secret) == 0 {
		if need {
			return &policyError{reason: "the connection's secret is due", cause: source.ErrInvalidSecret}
		}
		return nil
	}
	if !json.Valid(secret) {
		return &policyError{reason: "the connection's secret is not JSON", cause: source.ErrInvalidSecret}
	}
	if _, err := s.sources.Build(c.Provider, s.sourceOptions(c), secret); err != nil {
		return &policyError{reason: "the provider takes not the secret or the settings: " + err.Error(), cause: err}
	}
	return nil
}

func (s *Service) sourceOptions(c *store.Connection) source.Options {
	return source.Options{Root: c.Root, MaxBytes: int64(c.MaxMB) << 20, MimeTypes: c.MimeTypes, Client: s.sourceClient}
}

// connectionPage is the setting's page, CAPSA_CONNECTION_PAGE.
func (s *Service) connectionPage() int {
	if s.cfg.ConnectionPage > 0 {
		return s.cfg.ConnectionPage
	}
	return defaultConnectionPage
}

// ConnectionCounts are what one pass of a connection changed.
type ConnectionCounts struct {
	Changes int `json:"changes"`
	Created int `json:"created"`
	Updated int `json:"updated"`
	Gone    int `json:"gone"`
}

func (c ConnectionCounts) changed() bool { return c.Created+c.Updated+c.Gone > 0 }

// plus answers the counts of two parts of one turn — the head's reconcile and the provider's page — as one.
func (c ConnectionCounts) plus(o ConnectionCounts) ConnectionCounts {
	return ConnectionCounts{Changes: c.Changes + o.Changes, Created: c.Created + o.Created, Updated: c.Updated + o.Updated, Gone: c.Gone + o.Gone}
}

// ConnectionPassStats are what the worker's pass did, over every database.
type connectionPassStats struct {
	Connections int `json:"connections"`
	ConnectionCounts
	// Skipped: a change refused by a write's rule, or a page another replica kept first.
	Skipped int `json:"skipped"`
	// Failed: a page the provider refused; the next pass moves by the backoff.
	Failed int `json:"failed"`
	// Refused: a credential the provider refused; the connection stands refused until its secret is changed.
	Refused int `json:"refused"`
}

// ConnectionPass is the worker's pass: the connections due — active, their next pass at or before now — in
// every database, the home's first, one page of each. A provider's refusal is counted and never returned: the
// connection's backoff grows. An error of the store ends the pass where it stood; the cursor is not moved, and
// the next pass reads the page again — each change's write is its own, and the same hash changes nothing.
func (s *Service) ConnectionPass(ctx context.Context) (connectionPassStats, error) {
	var out connectionPassStats
	err := s.walkDatabases(ctx, "connections", func(ctx context.Context, repo store.Store, _ string) error {
		due, err := repo.ConnectionsDue(ctx, s.now(), store.ConnectionPageLimit)
		if err != nil {
			return wrap("connections due", err)
		}
		for i := range due {
			if err := ctx.Err(); err != nil {
				return wrap("the connections pass", err)
			}
			out.Connections++
			counts, status, err := s.passConnection(ctx, repo, &due[i])
			if err != nil {
				return err
			}
			out.Changes += counts.Changes
			switch status {
			case "failed":
				out.Failed++
			case "refused":
				out.Refused++
			case "skipped":
				out.Skipped++
			}
			out.Created += counts.Created
			out.Updated += counts.Updated
			out.Gone += counts.Gone
		}
		return nil
	})
	return out, err
}

// passConnection is one connection's turn: a page of changes behind its cursor, each written, the cursor kept
// under the one the pass read. The status says how it ended: "" a page kept, "failed" a page the provider
// refused now, "refused" a credential the provider refused, "skipped" a page another replica kept first — or a listing
// begun again under the pass, which reconciles nothing.
// A listing is the source's own: its pages answer the envelope of a cursor, and the pass marks the files a page
// names where the cursor lands. A listing begun on a cursor that is not a listing's is a relist — the provider
// no longer knew the cursor — never a refusal: no backoff. The turn a listing's last page lands takes the absent
// away (reconcileListing), and so does the head of a turn that reads the provider's log — never a listing's page,
// whose files are not all named yet: there the absent of the listing before are left for its last page.
func (s *Service) passConnection(ctx context.Context, repo store.Store, c *store.Connection) (ConnectionCounts, string, error) {
	var counts ConnectionCounts
	_, _, _, readingListing := source.UnwrapListing(c.Cursor)
	if c.Listing != 0 && !readingListing {
		full, moved, err := s.reconcileListing(ctx, repo, c, &counts, false)
		if err != nil {
			return counts, "", err
		}
		if moved {
			return counts, "skipped", nil
		}
		if full {
			return counts, "", nil
		}
	}
	// The head's reconcile wrote its own row where it took something: the provider's page counts apart — its row,
	// and the row of a listing that ends with it, are the page's alone — and the turn answers both.
	var page ConnectionCounts
	src, err := s.sourceOf(ctx, repo, c)
	if err != nil {
		if errors.Is(err, source.ErrInvalidSecret) || errors.Is(err, source.ErrInvalidOptions) || errors.Is(err, source.ErrUnknownProvider) {
			s.connectionFailed(ctx, repo, c, err)
			return counts, "failed", nil
		}
		return counts, "", wrap("connection source", err)
	}
	changes, cursor, err := src.Changes(ctx, c.Cursor, s.connectionPage())
	if err != nil {
		switch {
		case errors.Is(err, source.ErrCredential):
			if err := repo.ConnectionRefused(ctx, c.ID); err != nil {
				return counts, "", wrap("connection refused", err)
			}
			s.logger.Warn("capsa: a connection's credential was refused by its provider; change its secret and make it active",
				"connection", c.ID, "provider", c.Provider)
			return counts, "refused", nil
		case errors.Is(err, source.ErrRefused):
			s.connectionFailed(ctx, repo, c, err)
			return counts, "failed", nil
		default:
			return counts, "", wrap("connection changes", err)
		}
	}
	b, err := repo.BundleByID(ctx, c.BundleID)
	if errors.Is(err, store.ErrNotFound) {
		return counts, "", fmt.Errorf("the connection %d names a bundle that is not", c.ID)
	}
	if err != nil {
		return counts, "", wrap("bundle by id", err)
	}
	// The page's place: a listing's pages answer the envelope, which says of its first page. A first page begun
	// on a cursor that is not a listing's — empty, a first pass; one the provider no longer knew — is a relist;
	// so is one the source began again inside the call, on a cursor that was a listing's: its page is the new
	// listing's first, and the store gives it another number — the files the listing left behind marked with the
	// old one are absent under the new, and not kept for good. The pass that ends a listing writes its row after
	// the absent are taken away, with their counts in it.
	var listing *store.ListingPage
	relisted, endsListing := false, false
	if _, first, last, isListing := source.UnwrapListing(cursor); isListing {
		endsListing = last
		listing = &store.ListingPage{Start: first, IDs: namedIDs(changes), Root: c.Root}
		if relisted = first && c.Cursor != ""; relisted {
			s.logger.Info("capsa: a connection's cursor is no longer the provider's; the folder is listed again",
				"connection", c.ID, "provider", c.Provider)
		}
	} else if c.Listing != 0 {
		// A change page's files are in the folder too: marked with the number that stands, so the turn after does not
		// take for absent a file the change log made while the number stood.
		listing = &store.ListingPage{IDs: namedIDs(changes), Root: c.Root}
	}
	for i := range changes {
		skipped, err := s.applyChange(ctx, repo, b, c, &changes[i], &page)
		if err != nil {
			if skipped {
				s.logger.Warn("capsa: a connection's change was refused by a write's rule; it is left as it stands",
					"connection", c.ID, "refusal", refusalClass(err))
				continue
			}
			return counts.plus(page), "", err
		}
	}
	// A listing's page keeps its cursor enveloped until the last page: there the source's own cursor is kept — the
	// change log's — for the pass that follows reads the log, not the listing.
	keep := cursor
	if endsListing {
		keep, _, _, _ = source.UnwrapListing(cursor)
	}
	// A relist writes its row on the page that begins it and on the one that ends it, changed or not: the provider
	// forgetting a cursor is the connection's own change, and a listing of more than one page carries the fact.
	var audit *store.AuditRow
	if (page.changed() || relisted) && !endsListing {
		audit = connectionSyncRow(c.ID, &page, relisted)
	}
	landed, err := repo.ConnectionSynced(ctx, c.ID, c.Cursor, keep, s.now().Add(connectionInterval), audit, listing)
	if err != nil {
		return counts.plus(page), "", wrap("connection synced", err)
	}
	if !landed {
		return counts.plus(page), "skipped", nil
	}
	if endsListing {
		// A first page that is the last too made the number with its landing: the store answered it there, and
		// stood the reconciliation at the head beside it.
		if listing.Start {
			c.Listing, c.After = listing.Number, 0
		}
		if _, moved, err := s.reconcileListing(ctx, repo, c, &page, relisted); err != nil {
			return counts.plus(page), "", err
		} else if moved {
			return counts.plus(page), "skipped", nil
		}
	}
	return counts.plus(page), "", nil
}

// sourceOf is the one method that reads a connection's secret: built into the provider's Source with the
// connection's settings, and handed to nothing else.
func (s *Service) sourceOf(ctx context.Context, repo store.Connections, c *store.Connection) (source.Source, error) {
	if s.sources == nil || !s.sources.Has(c.Provider) {
		return nil, source.ErrUnknownProvider
	}
	secret, err := repo.ConnectionSecret(ctx, c.ID)
	if err != nil {
		return nil, wrap("connection secret", err)
	}
	src, err := s.sources.Build(c.Provider, s.sourceOptions(c), json.RawMessage(secret))
	if err != nil {
		return nil, wrap("the connection's source", err)
	}
	return src, nil
}

// connectionFailed records a page the provider did not answer: the failures grow and the next pass moves by the
// doubled delay. The line names the class of the failure — a timeout, a host not reached, a refusal — and the
// status where the provider answered one: never the client's own error, which carries an address whole.
func (s *Service) connectionFailed(ctx context.Context, repo store.Connections, c *store.Connection, err error) {
	delay := connectionDelay(c.Backoff + 1)
	if ferr := repo.ConnectionFailed(ctx, c.ID, delay); ferr != nil {
		s.logger.Error("capsa: a connection's failure was not recorded", "connection", c.ID, "error", oneLine(shortErr(ferr)))
		return
	}
	s.logger.Warn("capsa: a connection's page was not answered; the next pass moves by the backoff", "connection", c.ID,
		"provider", c.Provider, "class", source.ClassOf(err), "delay", delay.String(), "error", oneLine(shortErr(err)))
}

// connectionDelay is the delay after the n-th failure in a row: a minute, doubled, an hour at most.
func connectionDelay(n int) time.Duration {
	if n < 1 {
		n = 1
	}
	if n > 7 {
		return connectionMaxDelay
	}
	return min(connectionMinDelay<<(n-1), connectionMaxDelay)
}

// applyChange writes one change: a deletion the asset's row at gone and its concept to the trash; a new file
// and a changed one — a hash the row holds not — the row pending through its concept's write; the same hash
// nothing. A change of a file the pass never took is nothing, and one a write's rule refuses is skipped: it is
// left as it stands, and the pass goes on.
func (s *Service) applyChange(ctx context.Context, repo store.Store, b *store.Bundle, c *store.Connection, ch *source.Change, counts *ConnectionCounts) (skipped bool, err error) {
	if ch.ExternalID == "" || len(ch.Name) > store.MaxAssetText || len(ch.Path) > store.MaxAssetText || len(ch.Link) > store.MaxAssetText {
		return true, nil
	}
	a, p, _, err := repo.AssetByExternal(ctx, c.ID, ch.ExternalID)
	known := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return false, wrap("asset by external", err)
	}
	counts.Changes++
	if ch.Deleted {
		if !known || a.State == store.AssetGone {
			return false, nil
		}
		if err := s.assetGone(ctx, repo, b, c, a, p, 0); err != nil {
			if errors.Is(err, errTakenAlready) {
				return false, nil // another replica's deletion landed whole: not counted, and not the pass's end
			}
			return refusedByRule(err), err
		}
		counts.Gone++
		return false, nil
	}
	if known && a.State != store.AssetGone && (ch.Hash != "" && a.SourceHash == ch.Hash ||
		ch.Hash == "" && a.ModifiedAt != nil && a.ModifiedAt.Equal(ch.ModifiedAt)) {
		return false, nil
	}
	return s.writeChanged(ctx, b, c, ch, known, p, c.Listing, false, counts)
}

// writeChanged is a change's write of a file that is not the row's — a new one, a changed one, and one a refused
// trash brings back (connection_relist.go): the live body with the row pending and the change's hash, through the
// concept's write. known says the row stood, at the concept's path p; the file is counted created where it did
// not and updated where it did. listed is the number the change was read under: a page's change carries the
// connection's listing and marks its file with it, so a reconciliation that selected the file before this write
// finds the mark and goes past it; a bring-back carries none, and the mark that refused its trash stands. back says
// it is a bring-back: the change was built from the row, and the store lands the write only where the row is still
// gone with the change's hash (AssetInput.BringBack).
func (s *Service) writeChanged(ctx context.Context, b *store.Bundle, c *store.Connection, ch *source.Change, known bool, p string, listed int, back bool, counts *ConnectionCounts) (skipped bool, err error) {
	name, filePath := ch.Name, ch.Path
	if name == "" {
		name = ch.ExternalID
	}
	if filePath == "" {
		filePath = name
	}
	mediaType := ch.MediaType
	if mediaType == "" {
		mediaType = "application/octet-stream"
	}
	in := &store.AssetInput{Kind: store.AssetConnection, ConnectionID: c.ID, ExternalID: ch.ExternalID, Name: name, Path: filePath,
		MediaType: mediaType, Size: ch.Size, SourceHash: ch.Hash, Link: ch.Link, State: store.AssetPending, Listed: listed, BringBack: back}
	if !ch.ModifiedAt.IsZero() {
		m := ch.ModifiedAt
		in.ModifiedAt = &m
	}
	if in.Check() != nil {
		return true, nil //nolint:nilerr // a row the rules refuse is skipped, never the pass's end
	}
	var conceptPath string
	if known {
		conceptPath = p
	} else if conceptPath, err = fileConceptPath(name); err != nil {
		return true, nil //nolint:nilerr // a path the rules refuse is skipped, never the pass's end
	}
	ch.MediaType = mediaType
	concept := okf.WrapAsset(conceptPath, path.Dir(conceptPath), name, connectionBody(c, ch), "", mediaType, okf.AssetConnection)
	if _, err = s.writeAssetAs(ctx, connectionToken, b, conceptPath, concept, false, in, "", FileText{Reader: connectionFetchReader}, store.ActionAssetUpsert); err != nil {
		return refusedByRule(err), err
	}
	if known {
		counts.Updated++
	} else {
		counts.Created++
	}
	return false, nil
}

// assetGone is a deletion: the asset's row at gone through its concept's write, then the concept to the trash
// under the version that write answered. listing is the number of the connection's listing the deletion was
// decided under — the reconciliation's, whose gone-write lands only while the connection stands at it and
// answers store.ErrListingMoved where it moved; a page's deletion carries none.
func (s *Service) assetGone(ctx context.Context, repo store.Store, b *store.Bundle, c *store.Connection, a *store.Asset, conceptPath string, listing int) error {
	in := &store.AssetInput{Kind: store.AssetConnection, ConnectionID: c.ID, ExternalID: a.ExternalID, Name: a.Name, Path: a.Path,
		MediaType: a.MediaType, Size: a.Size, SourceHash: a.SourceHash, SHA256: a.SHA256, ModifiedAt: a.ModifiedAt, Link: a.Link, State: store.AssetGone,
		UnderListing: listing}
	concept := okf.WrapAsset(conceptPath, path.Dir(conceptPath), a.Name, connectionGoneBody(a), a.SHA256, a.MediaType, okf.AssetConnection)
	res, err := s.writeAssetAs(ctx, connectionToken, b, conceptPath, concept, false, in, "", FileText{Reader: connectionGoneReader}, store.ActionAssetUpsert)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// The write answered unchanged over a concept in the trash with the gone body already — another replica's
			// deletion, whole — and the row is read under a live concept alone: nothing is left to finish.
			return errTakenAlready
		}
		return err
	}
	return trashGone(ctx, repo, b, conceptPath, res.Version, listing, c.ID)
}

// errTakenAlready says of a deletion that another replica's landed whole: the gone-write found the concept in the
// trash with the gone body already, or the trash after it found it gone. The pass goes on past it, uncounted — never
// the turn's end, as a store's failure is: the deletion is another's, and it is finished.
var errTakenAlready = errors.New("the deletion landed already")

// trashGone is the second half of a deletion: the concept of an asset whose row is gone to the trash, under the
// version its write answered — or the one a reread answered, where the first half landed and this did not — and,
// where the deletion was decided under a listing's number (listing above zero), held to it as the gone-write was:
// a page that named the file under the number since marks the row without a write, so the version did not move;
// the store reads the mark and answers store.ErrAssetNamed, and nothing is trashed.
func trashGone(ctx context.Context, repo store.Concepts, b *store.Bundle, conceptPath string, version, listing int, conn int64) error {
	o := store.WriteOptions{ExpectedVersion: version}
	if listing > 0 {
		o.Asset = &store.AssetInput{ConnectionID: conn, UnderListing: listing}
	}
	if _, err := repo.TrashConcept(ctx, b.ID, conceptPath, o, store.AuditRow{Actor: connectionActor, Action: store.ActionConceptDelete}); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// In the trash already — another replica's deletion landed between this pass's read and its trash.
			return errTakenAlready
		}
		return fmt.Errorf("trash the asset: %w", err)
	}
	return nil
}

// refusedByRule says whether a write's refusal is a rule's — the path, the type over a stored concept, the
// bundle's policy, a version met — and not the store's failure: the change is skipped, never the pass's end.
// A lease of a Task held by another token is not one here: a change of the log is passed by its cursor once, so
// the pass ends on it and reads the page again (refusedForNow says it of the absent).
func refusedByRule(err error) bool {
	var pe *policyError
	return errors.As(err, &pe) || errors.Is(err, ErrInvalidPath) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrVersionConflict)
}

// refusedForNow says of an absent asset's gone-write that a rule refuses it, or a lease of a Task another token
// holds: the reconciliation goes on past it and asks again — the listing's number stands until none is absent,
// so the asset needs no record of its own to be found.
func refusedForNow(err error) bool {
	return refusedByRule(err) || errors.Is(err, store.ErrLeaseHeld)
}

// refusalClass names a write's refusal by its rule alone: the error's text carries a concept's path, which never
// reaches a log line.
func refusalClass(err error) string {
	var pe *policyError
	switch {
	case errors.As(err, &pe):
		return "policy"
	case errors.Is(err, store.ErrLeaseHeld):
		return "lease"
	case errors.Is(err, ErrInvalidPath):
		return "path"
	case errors.Is(err, ErrForbidden):
		return "forbidden"
	case errors.Is(err, ErrVersionConflict):
		return "version"
	}
	return "rule"
}

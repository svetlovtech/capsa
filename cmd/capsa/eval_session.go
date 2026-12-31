package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/eval"
	"github.com/svetlovtech/capsa/internal/mcp"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// newEvalSessionCmd is `capsa eval session`: the price of a session — the bytes of the answers a fixed
// sequence of calls makes and the turns it takes. With no document named the sequence is made in process
// against the configured store and the document is answered; with --before and --after two kept documents
// are set against each other and the command exits 1 when the bytes grew by more than a tenth.
func newEvalSessionCmd(c *cli) *cobra.Command {
	var before, after, slug, profile, out string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "session --before A.json --after B.json [--json] | session [--slug S] [--profile reader|curator] [-o FILE]",
		Short: "The price of a session in bytes and turns: measured, or one build against another",
		Args:  cobra.NoArgs,
		// Two documents are files alone: no configuration is read. A run loads it itself.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, _ []string) error {
			if before != "" || after != "" {
				return compareSessionsCommand(cmd, before, after, asJSON)
			}
			if err := c.load(); err != nil {
				return err
			}
			p, err := c.runSession(cmd, slug, profile)
			if err != nil {
				if !errors.Is(err, eval.ErrSessionCallFailed) {
					return err
				}
				// The document of a run with a call in error is answered too: it names the call.
				if writeErr := answerSession(p, out); writeErr != nil {
					return writeErr
				}
				return fmt.Errorf("eval session: %w", err)
			}
			return answerSession(p, out)
		},
	}
	f := cmd.Flags()
	f.StringVar(&before, "before", "", "the document of the build before the change (capsa eval session -o FILE)")
	f.StringVar(&after, "after", "", "the document of the build after it")
	f.StringVar(&slug, "slug", "smoke", "the bundle the calls are made against: imported from testdata/smoke, a Task of its own for the curator")
	f.StringVar(&profile, "profile", eval.ProfileReader, "the calls made: "+eval.ProfileReader+" (the start, a search, three reads) or "+eval.ProfileCurator+" (and a task claimed, noted and completed)")
	f.StringVarP(&out, "out", "o", "", "also write the document to this file")
	f.BoolVar(&asJSON, "json", false, "the comparison as one JSON document")
	return cmd
}

// compareSessionsCommand sets the after against the before and prints the comparison; the growth is the exit code.
func compareSessionsCommand(cmd *cobra.Command, before, after string, asJSON bool) error {
	if before == "" || after == "" {
		return usagef("eval session sets one document against another: name both --before and --after")
	}
	cmp, err := compareSessions(before, after)
	if err != nil {
		return err
	}
	if asJSON {
		printJSON(cmp)
	} else if _, err := fmt.Fprint(cmd.OutOrStdout(), cmp.Text()); err != nil {
		return fmt.Errorf("eval session: write the comparison: %w", err)
	}
	if cmp.Growth {
		return fmt.Errorf("eval session: %s", strings.TrimSpace(sessionVerdict(cmp)))
	}
	return nil
}

// answerSession prints the document and, with -o, writes it to the file.
func answerSession(p *eval.SessionProfile, out string) error {
	if out != "" {
		raw, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			return fmt.Errorf("eval session: write the document: %w", err)
		}
		if err := writeSession(out, append(raw, '\n')); err != nil {
			return fmt.Errorf("eval session: write the document: %w", err)
		}
	}
	printJSON(p)
	return nil
}

// writeSession writes the document to its file.
func writeSession(path string, raw []byte) error {
	if err := os.WriteFile(path, raw, 0o644); err != nil { //nolint:gosec // a measurement: the names of tools and counts, nothing private
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

// runSession measures a session in process, as `eval run` asks its questions: the service of the words alone —
// no embeddings and no reranker, so the search falls to the words and the document says so — and the MCP
// server's own chain over a transport of the command's own, every read a look. The curator's task is written
// open before the calls, inside the bundle named, and its three task calls write as any client's do.
func (c *cli) runSession(cmd *cobra.Command, slug, profile string) (*eval.SessionProfile, error) {
	name, err := eval.ParseProfile(profile)
	if err != nil {
		return nil, usagef("%s", err)
	}
	if !service.ValidSlug(slug) {
		return nil, usagef("--slug is a bundle's name: lower-case letters, digits and dashes")
	}
	svc, err := c.evalArmService(eval.ModeFTS, noRerank)
	if err != nil {
		return nil, fmt.Errorf("eval session: %w", err)
	}
	// The token carries an ID: a claim's lease is its token's by the ID, and a token without one holds none.
	tok := &store.Token{ID: "cli:eval", Name: "cli:eval", Scopes: []string{store.ScopeRead, store.ScopeWrite}}
	ctx := cmd.Context()
	if _, err := svc.BundleForRow(ctx, tok, slug); err != nil {
		if errors.Is(err, service.ErrNoBundle) || errors.Is(err, service.ErrNotFound) {
			return nil, fmt.Errorf("eval session: the bundle %s is not stored here: import it first (capsa import --dir testdata/smoke --slug smoke)", slug)
		}
		return nil, fmt.Errorf("eval session: %w", err)
	}
	if name == eval.ProfileCurator {
		if err := eval.ResetSessionTask(ctx, svc, tok, slug); err != nil {
			return nil, fmt.Errorf("eval session: %w", err)
		}
	}
	client, err := newSessionClient(c, svc, tok)
	if err != nil {
		return nil, fmt.Errorf("eval session: %w", err)
	}
	defer func() { _ = client.Close() }()
	p, err := eval.RunSession(ctx, client, &eval.SessionOptions{
		Profile: name, Slug: slug, Version: buildVersion(), Commit: buildCommit(), Configuration: recordedConfiguration(&c.cfg),
	}, time.Now())
	if err != nil && !errors.Is(err, eval.ErrSessionCallFailed) {
		return nil, fmt.Errorf("eval session: %w", err)
	}
	// ErrSessionCallFailed stays as it is: the caller reads it.
	return p, err
}

// sessionClient is the profile's caller: capsa's MCP server over a transport of the command's own, in
// process — the tools as an agent's client reaches them, every read a look (mcp.ServeInspected).
type sessionClient struct {
	session *gomcp.ClientSession
	cancel  context.CancelFunc
	done    <-chan error
}

// newSessionClient starts the server over svc and connects a client to it.
func newSessionClient(c *cli, svc *service.Service, tok *store.Token) (*sessionClient, error) {
	srv := mcp.New(svc, &mcp.Options{
		Version: buildVersion(), MaxResultBytes: c.cfg.MaxResultBytes, Groups: c.cfg.Tools,
		Logger: slog.New(slog.DiscardHandler), UnchangedWindow: time.Duration(c.cfg.MCPUnchangedMin) * time.Minute,
	})
	ct, st := gomcp.NewInMemoryTransports()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.ServeInspected(ctx, tok, st) }()
	client := gomcp.NewClient(&gomcp.Implementation{Name: "capsa-eval", Version: buildVersion()}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		cancel()
		return nil, fmt.Errorf("the MCP server in process: %w", err)
	}
	return &sessionClient{session: cs, cancel: cancel, done: done}, nil
}

// Call makes one call and answers the first content's text — the JSON a model reads — and whether the tool
// answered in error.
func (s *sessionClient) Call(ctx context.Context, tool string, args map[string]any) (text string, failed bool, err error) {
	res, err := s.session.CallTool(ctx, &gomcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return "", false, fmt.Errorf("%s: %w", tool, err)
	}
	if res == nil {
		return "", false, fmt.Errorf("%s: no answer", tool)
	}
	for _, content := range res.Content {
		if text, ok := content.(*gomcp.TextContent); ok {
			return text.Text, res.IsError, nil
		}
	}
	return "", res.IsError, nil
}

// Close ends the client's session and waits for the server.
func (s *sessionClient) Close() error {
	_ = s.session.Close()
	s.cancel()
	return <-s.done
}

// compareSessions reads the two documents and sets the after against the before.
func compareSessions(before, after string) (*eval.SessionComparison, error) {
	a, err := readSession(before)
	if err != nil {
		return nil, fmt.Errorf("eval session: %w", err)
	}
	b, err := readSession(after)
	if err != nil {
		return nil, fmt.Errorf("eval session: %w", err)
	}
	cmp, err := eval.CompareSessions(a, b)
	if err != nil {
		// Two documents of another profile or sequence are a usage error: the files are the person's choice.
		if errors.Is(err, eval.ErrSessionNotComparable) {
			return nil, usagef("%s", strings.TrimPrefix(err.Error(), "capsa: "))
		}
		return nil, fmt.Errorf("eval session: %w", err)
	}
	cmp.Before, cmp.After = before, after
	return cmp, nil
}

// readSession reads a session's document: the file is the command's own, as it was written.
func readSession(path string) (*eval.SessionProfile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	var p eval.SessionProfile
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	// A file that is not a session's document is the person's choice, as one of another profile is.
	if err := p.CheckDocument(); err != nil {
		return nil, usagef("%s: %s", path, err)
	}
	return &p, nil
}

// sessionVerdict is the comparison's last line.
func sessionVerdict(cmp *eval.SessionComparison) string {
	lines := strings.Split(strings.TrimRight(cmp.Text(), "\n"), "\n")
	return lines[len(lines)-1]
}

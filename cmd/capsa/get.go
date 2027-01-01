package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
	"github.com/svetlovtech/capsa/okf"
)

// getSeparator is the line before each file in the text form: the path and the version read, as a
// Markdown comment — several files read as one document stay one.
const getSeparator = "# ---- %s (v%d) ----\n"

// getOptions is what `capsa get` is asked beside the paths.
type getOptions struct {
	section     string
	limitBytes  int
	frontmatter bool
	asJSON      bool
}

// gotConcept is one path in the JSON form: the service's answer, with the section read and the cut.
type gotConcept struct {
	*service.ConceptView
	Section     string `json:"section,omitzero"`
	NextSection string `json:"next_section,omitzero"`
	Truncated   bool   `json:"truncated,omitempty"`
}

// gotFailure is a path the JSON form keeps in its place: the others are printed, and the order asked.
type gotFailure struct {
	Bundle string `json:"bundle"`
	Path   string `json:"path"`
	Error  string `json:"error"`
}

// newGetCmd is `capsa get`: the current file of each path of a bundle, on stdout — the one command
// whose stdout is content by design. The files one after another, each after its line; `--json`
// answers the service's reads as one array. The read is the token in CAPSA_TOKEN's, as `capsa hook`
// takes it: its scopes and its restriction by base hold. A path not found is exit 1, the others
// printed; a wrong invocation exit 2, before anything is read.
func newGetCmd(c *cli) *cobra.Command {
	var opts getOptions
	cmd := &cobra.Command{
		Use:   "get BUNDLE PATH...",
		Short: "Print concepts of a bundle: the files one after another, each under a line naming it, or as JSON",
		Long: "capsa get prints the current file of each PATH of BUNDLE, in the order asked — the one command\n" +
			"whose stdout is content by design. Each file follows its line, `# ---- <path> (v<n>) ----`, and\n" +
			"a file is printed even when another path is not found (exit 1 names it on stderr). The read is\n" +
			"the token in CAPSA_TOKEN's: a token restricted to bundles reads those alone, and a bundle it may\n" +
			"not read answers as an unknown one. --json prints the service's answers as one JSON array, a path\n" +
			"an element, in the order asked. With a server named by CAPSA_SERVER_URL alone there is no door:\n" +
			"the command runs where the database is.",
		Args: func(_ *cobra.Command, args []string) error {
			if len(args) < 2 {
				return usagef("get accepts a bundle's slug and at least one path, got %d argument(s)", len(args))
			}
			for _, a := range args {
				if strings.TrimSpace(a) == "" {
					return usagef("get takes a bundle's slug and paths, not a blank")
				}
			}
			return nil
		},
		// The flags are answered before any configuration is read.
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if opts.limitBytes < 0 {
				return usagef("--limit-bytes is 0 (the whole file) or more, got %d", opts.limitBytes)
			}
			if opts.section != "" && strings.TrimSpace(opts.section) == "" {
				return usagef("--section names a heading of the body; a blank is no section")
			}
			return cmd.Parent().PersistentPreRunE(cmd, nil)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			return c.get(cmd, args[0], args[1:], opts)
		},
	}
	cmd.Flags().StringVarP(&opts.section, "section", "s", "", "One section of each file: the text under the heading named, as memory_get reads it; empty: the whole file")
	cmd.Flags().IntVarP(&opts.limitBytes, "limit-bytes", "l", 0, "At most this many bytes of each file's content, cut at a character's end; 0: the whole")
	cmd.Flags().BoolVar(&opts.frontmatter, "frontmatter", true, "false: the body alone, without the frontmatter block")
	cmd.Flags().BoolVarP(&opts.asJSON, "json", "j", false, "The service's answers as one JSON array, a path an element")
	return cmd
}

// get reads every path as the token in CAPSA_TOKEN and prints them. A path not found — or a bundle
// the token may not read, or a section the file has not — is named on stderr and makes the exit 1;
// the other paths are printed first. A token that is not active, or has no read scope, is exit 1
// before anything is printed; no token in the environment is a usage error.
func (c *cli) get(cmd *cobra.Command, slug string, paths []string, opts getOptions) error {
	plain := strings.TrimSpace(os.Getenv(tokenEnv))
	if plain == "" {
		return usagef("%s is not set: capsa get reads as the token in it", tokenEnv)
	}
	if err := c.load(); err != nil {
		return err
	}
	svc, err := c.service()
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	tok, err := svc.Tokens().Authenticate(ctx, plain)
	if err != nil {
		if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrForbidden) {
			return fmt.Errorf("get: %s is not an active token", tokenEnv)
		}
		return errors.New("get: the token could not be read")
	}
	if !tok.HasScope(store.ScopeRead) && !tok.HasScope(store.ScopeAdmin) {
		return fmt.Errorf("get: %s has no read scope", tokenEnv)
	}

	var (
		answer  = make([]any, 0, len(paths))
		missing []string
	)
	for _, asked := range paths {
		path := service.NormalizePath(asked)
		v, sec, err := readForGet(ctx, svc, tok, slug, path, opts.section)
		if err != nil {
			if !errors.Is(err, service.ErrNotFound) && !errors.Is(err, service.ErrNoBundle) && !errors.Is(err, service.ErrInvalidSection) {
				return fmt.Errorf("get %s: %w", asked, err)
			}
			reason := "not found"
			if errors.Is(err, service.ErrInvalidSection) {
				reason = "no such section"
			}
			fmt.Fprintf(os.Stderr, "capsa get: %s: %s\n", asked, reason)
			missing = append(missing, asked)
			answer = append(answer, gotFailure{Bundle: slug, Path: path, Error: reason})
			continue
		}
		content, truncated := getContent(v, sec, opts)
		v.Content = content
		if truncated {
			fmt.Fprintf(os.Stderr, "capsa get: %s: cut at %d bytes (--limit-bytes)\n", asked, opts.limitBytes)
		}
		if !opts.asJSON {
			if err := getPrint(path, v.Version, content); err != nil {
				return fmt.Errorf("get %s: %w", asked, err)
			}
		}
		answer = append(answer, gotConcept{ConceptView: v, Section: sectionHeading(sec), NextSection: nextHeading(sec), Truncated: truncated})
	}
	if opts.asJSON {
		printJSON(answer)
	}
	if len(missing) > 0 {
		return fmt.Errorf("get: %s", strings.Join(missing, ", "))
	}
	return nil
}

// getPrint is one file in the text form: its line, its content and a newline where the content ends
// without one. A write that fails ends the command — a stdout nobody reads has printed no file.
func getPrint(path string, version int, content string) error {
	if _, err := fmt.Fprintf(os.Stdout, getSeparator, path, version); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if _, err := fmt.Print(content); err != nil {
		return fmt.Errorf("write: %w", err)
	}
	if content != "" && !strings.HasSuffix(content, "\n") {
		if _, err := fmt.Println(); err != nil {
			return fmt.Errorf("write: %w", err)
		}
	}
	return nil
}

// readForGet is one path's read: a section's text when one is named, else the whole file.
func readForGet(ctx context.Context, svc *service.Service, tok *store.Token, slug, path, section string) (*service.ConceptView, *service.SectionView, error) {
	if section != "" {
		v, sec, err := svc.ConceptSection(ctx, tok, slug, path, section, 0)
		if err == nil && !sec.Found {
			return nil, nil, fmt.Errorf("%w: %s", service.ErrInvalidSection, section)
		}
		return v, sec, err //nolint:wrapcheck // the service's error is told apart by the caller
	}
	v, err := svc.GetConcept(ctx, tok, slug, path)
	return v, nil, err //nolint:wrapcheck // the service's error is told apart by the caller
}

// getContent is what is printed of a file: the section's text when one was read, the body alone
// without the frontmatter, cut at the limit on a character's end.
func getContent(v *service.ConceptView, sec *service.SectionView, opts getOptions) (string, bool) {
	content := v.Content
	if sec != nil {
		content = sec.Content
	}
	if !opts.frontmatter {
		if _, body, ok := okf.SplitFrontmatter(content); ok {
			content = strings.TrimLeft(body, "\n")
		}
	}
	if opts.limitBytes > 0 && len(content) > opts.limitBytes {
		cut := opts.limitBytes
		for cut > 0 && !utf8.RuneStart(content[cut]) {
			cut--
		}
		return content[:cut], true
	}
	return content, false
}

func sectionHeading(sec *service.SectionView) string {
	if sec == nil {
		return ""
	}
	return sec.Heading
}

func nextHeading(sec *service.SectionView) string {
	if sec == nil {
		return ""
	}
	return sec.Next
}

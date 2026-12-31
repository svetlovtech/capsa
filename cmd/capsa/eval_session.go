package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/svetlovtech/capsa/internal/eval"
)

// newEvalSessionCmd is `capsa eval session`: the price of a session — the bytes of the answers a fixed
// sequence of calls makes and the turns it takes. With --before and --after two kept documents are set
// against each other and the command exits 1 when the bytes grew by more than a tenth: files alone, no
// configuration is read.
func newEvalSessionCmd(_ *cli) *cobra.Command {
	var before, after string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "session --before A.json --after B.json [--json]",
		Short: "The price of a session in bytes and turns, one build against another",
		Args:  cobra.NoArgs,
		// Files alone: no configuration is read.
		PersistentPreRunE: func(*cobra.Command, []string) error { return nil },
		RunE: func(cmd *cobra.Command, _ []string) error {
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
		},
	}
	f := cmd.Flags()
	f.StringVar(&before, "before", "", "the document of the build before the change (capsa eval session -o FILE)")
	f.StringVar(&after, "after", "", "the document of the build after it")
	f.BoolVar(&asJSON, "json", false, "the comparison as one JSON document")
	return cmd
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
	return &p, nil
}

// sessionVerdict is the comparison's last line.
func sessionVerdict(cmp *eval.SessionComparison) string {
	lines := strings.Split(strings.TrimRight(cmp.Text(), "\n"), "\n")
	return lines[len(lines)-1]
}

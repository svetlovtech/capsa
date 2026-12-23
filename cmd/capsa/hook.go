package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/plugin"
	"github.com/svetlovtech/capsa/internal/service"
	"github.com/svetlovtech/capsa/internal/store"
)

// The names of `capsa hook` and its flags.
const (
	cmdHook           = "hook"
	cmdHookSession    = "session-start"
	cmdHookPreCompact = "pre-compact"
	flagBundle        = "--bundle"
	// hookTasksOff is what the brief says where the tasks stand while the tasks plugin is off.
	hookTasksOff = "the tasks plugin is off"
	flagSummary  = "--summary"
)

// hookLines bounds the text a hook prints: a host sets it before the agent's first message.
const hookLines = 40

// summaryLines bounds the instruction of `capsa hook pre-compact --summary`.
const summaryLines = 10

// The last line of each hook: where the skill it leads to is.
const (
	hookResumeSkill    = "skills/capsa-resume/SKILL.md"
	hookResumeLine     = "next: the skill capsa-resume (" + hookResumeSkill + ") finds the thread to take"
	hookCheckpointLine = "before the context is lost: the skill capsa-checkpoint (skills/capsa-checkpoint/SKILL.md) writes where the work stands"
	hookSummaryLast    = "End the summary with: the skill capsa-resume (" + hookResumeSkill + ") finds the thread again after the compaction."
)

// hookSummary is what `capsa hook pre-compact --summary` prints: an instruction for the model that makes
// a compaction summary. The text is fixed: nothing is read and no model is called.
var hookSummary = []string{
	"Keep in the summary of this session:",
	"- The task in progress: what it is, and the path of its task in capsa.",
	"- What this session changed last: each file, and what became of it.",
	"- What is next: the steps that remain, in order.",
	"- The decisions left open: each one, and the question it waits for.",
	hookSummaryLast,
}

// hookTimeout bounds the reads of the brief, so that a session never waits on it.
const hookTimeout = 5 * time.Second

// hookSessionInput is what `capsa hook session-start` is given.
type hookSessionInput struct {
	bundle string
	limit  int
	format string
}

// newHookCmd is `capsa hook`: the two commands a host's hook runs. Both fail open: nothing
// they meet ends a session with an error, and a usage error alone exits 2.
func newHookCmd(c *cli) *cobra.Command {
	root := &cobra.Command{
		Use:   cmdHook,
		Short: "Run a host's hook: where the work stood, or the line before a compaction",
		Args:  cobra.NoArgs,
		RunE:  func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
		// The configuration is read by the command that needs it, so that one it cannot read is no failure.
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error { return nil },
	}
	root.AddCommand(newHookSessionStartCmd(c), newHookPreCompactCmd())
	return root
}

func newHookSessionStartCmd(c *cli) *cobra.Command {
	in := hookSessionInput{format: "text"}
	cmd := &cobra.Command{
		Use:   cmdHookSession,
		Short: "Print where the work stood: the token, the open and the held tasks, the last changes, and the searches of the last seven days that found nothing",
		Long: "capsa hook session-start prints a brief as the token in CAPSA_TOKEN — the open and the held tasks of\n" +
			"the bundle named and the last changes of the token's reach, identifiers and times alone — and what\n" +
			"the agents asked in the last seven days and did not find: the searches that found nothing or weakly,\n" +
			"with their words, for the agent to store what is missing. It reads, writes nothing and calls no model.\n" +
			"It fails open: without a server, without a token, on any error it prints what it could read, says why\n" +
			"on stderr and exits 0.",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runHookSessionStart(cmd, c, in)
		},
	}
	cmd.Flags().StringVarP(&in.bundle, "bundle", "b", "", "the bundle whose tasks the brief lists")
	cmd.Flags().IntVarP(&in.limit, "limit", "n", 0, "how many tasks and how many changes at most (0 is "+strconv.Itoa(service.DefaultResumeLimit)+", at most "+strconv.Itoa(service.MaxResumeLimit)+")")
	cmd.Flags().StringVarP(&in.format, "format", "f", "text", "text (at most 40 lines) or json (one document)")
	return cmd
}

func newHookPreCompactCmd() *cobra.Command {
	var summary bool
	cmd := &cobra.Command{
		Use:   cmdHookPreCompact + " [" + flagSummary + "]",
		Short: "Print the line that names the checkpoint skill, or with --summary the instruction for a compaction summary",
		Long: "capsa hook pre-compact prints one line that names the checkpoint skill. With --summary it prints the\n" +
			"instruction for the model that makes a compaction summary: what the summary keeps for the thread to\n" +
			"survive, and the resume skill that finds the thread again. The text is fixed: nothing is read and\n" +
			"no model is called. It exits 0 always.",
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if summary {
				fmt.Println(strings.Join(hookSummary, "\n"))
			} else {
				fmt.Println(hookCheckpointLine)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&summary, "summary", false,
		"print the instruction for the model that makes a compaction summary, instead of the line")
	return cmd
}

// runHookSessionStart prints the brief, or the one line that always stands with the reason on stderr.
func runHookSessionStart(cmd *cobra.Command, c *cli, in hookSessionInput) error {
	if err := in.validate(); err != nil {
		return err
	}
	plain := strings.TrimSpace(os.Getenv(tokenEnv))
	if plain == "" {
		return hookStops(tokenEnv + " is not set")
	}
	if err := c.load(); err != nil {
		return hookStops("the configuration could not be read")
	}
	svc, err := c.service()
	if err != nil {
		return hookStops("the database could not be reached")
	}
	ctx, cancel := context.WithTimeout(cmd.Context(), hookTimeout)
	defer cancel()
	tok, err := svc.Tokens().Authenticate(ctx, plain)
	if err != nil {
		return hookStops(authReason(err))
	}
	if !tok.HasScope(store.ScopeRead) && !tok.HasScope(store.ScopeAdmin) {
		return hookStops(tokenEnv + " has no read scope")
	}
	b := svc.Resume(ctx, tok, in.bundle, in.limit)
	// The tasks are listed only while the tasks plugin is on: off, one line says so where the list stands.
	tasksOff := !svc.PluginOn(plugin.Tasks.ID)
	if tasksOff {
		b.Tasks = nil
	}
	if in.format == "json" {
		printJSON(b)
		return nil
	}
	fmt.Print(resumeText(b, in.limit, time.Now(), tasksOff))
	return nil
}

// hookStops is the hook failing open: the last line on stdout, the reason on stderr, exit 0.
func hookStops(reason string) error {
	fmt.Println(hookResumeLine)
	fmt.Fprintf(os.Stderr, "capsa hook %s: %s\n", cmdHookSession, reason)
	return nil
}

// authReason is why the token could not be resolved: the token itself, or the read that failed.
// The two are told apart, so that a server that stopped is not blamed on the token.
func authReason(err error) string {
	if errors.Is(err, service.ErrNotFound) || errors.Is(err, service.ErrForbidden) {
		return tokenEnv + " is not an active token"
	}
	return "the database could not be reached"
}

// validate refuses a format that is neither and a limit outside what the brief takes.
func (in hookSessionInput) validate() error {
	if in.format != "text" && in.format != "json" {
		return usagef("--format is text or json, got %q", in.format)
	}
	if in.limit < 0 || in.limit > service.MaxResumeLimit {
		return usagef("--limit is 0 to %d, got %d", service.MaxResumeLimit, in.limit)
	}
	return nil
}

// resumeText is the brief as text: the token, the two lists, what was not read, the skill.
// The two lists share the lines the others leave, at most limit each. While the tasks plugin is
// off, the tasks' place is one line saying so.
func resumeText(b *service.ResumeBrief, limit int, now time.Time, tasksOff bool) string {
	limit = max(limit, service.DefaultResumeLimit)
	fixed := 4
	if len(b.Unread) > 0 {
		fixed++
	}
	if b.Unanswered != nil {
		fixed++
	}
	perList := min(limit, (hookLines-fixed)/2)

	var w strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&w, format+"\n", args...) }
	bundles := "every bundle"
	if len(b.Token.Bundles) > 0 {
		bundles = strings.Join(b.Token.Bundles, ", ")
	}
	line("token %s; bundles: %s", b.Token.Name, bundles)

	if tasksOff {
		line("tasks: %s", hookTasksOff)
	} else {
		list(&w, "tasks", len(b.Tasks), perList, func(i int) string {
			t := &b.Tasks[i]
			when := "not in the last changes"
			switch {
			case t.Holder != "":
				when = "held by " + t.Holder + age(t.ClaimedAt, now)
				if t.ExpiresAt != nil {
					when += ", lease to " + clockTime(*t.ExpiresAt)
				}
			case t.ChangedAt != nil:
				when = "last change" + age(t.ChangedAt, now)
			}
			return fmt.Sprintf("%s  %s  %s", t.Path, t.Status, when)
		})
	}
	list(&w, "changes, newest first", len(b.Changes), perList, func(i int) string {
		c := &b.Changes[i]
		by := ""
		if c.Actor != "" {
			by = "  by " + c.Actor
		}
		return fmt.Sprintf("%s  %s  %s/%s", strings.TrimSpace(age(&c.At, now)), c.Kind, c.Bundle, c.Path) + by
	})
	if b.Unanswered != nil {
		line("%s", unansweredText(b.Unanswered))
	}
	if len(b.Unread) > 0 {
		line("not read: %s", strings.Join(b.Unread, "; "))
	}
	fmt.Fprintln(&w, hookResumeLine)
	return w.String()
}

// list writes a list's line and its first n rows, each on a line of its own.
func list(w *strings.Builder, name string, n, shown int, row func(i int) string) {
	fmt.Fprintf(w, "%s: %d", name, n)
	if n > shown {
		fmt.Fprintf(w, ", showing %d", shown)
	}
	fmt.Fprintln(w)
	for i := range min(n, shown) {
		fmt.Fprintf(w, "  %s\n", row(i))
	}
}

// unansweredWord bounds a word of the line: the rest of a long search is read on the route, not here.
const unansweredWord = 80

// unansweredText is the line of what the agents asked and did not find: the counts of the window and the first
// words of the list, each with how often it was asked, each cut at unansweredWord characters.
func unansweredText(u *service.UnansweredBrief) string {
	var w strings.Builder
	noun := "days"
	if u.Days == 1 {
		noun = "day"
	}
	fmt.Fprintf(&w, "unanswered, last %d %s: %d of %d searches (%d found nothing, %d weakly)", u.Days, noun, u.Empty+u.Weak, u.Searches, u.Empty, u.Weak)
	for i := range u.Rows {
		fmt.Fprintf(&w, "; %s ×%d", cutWord(u.Rows[i].Query), u.Rows[i].Times)
	}
	return w.String()
}

// cutWord is a word of the line, at most unansweredWord characters and an ellipsis where it was cut. A run of
// white space is one space before the cut — a line break among the rest: a search written on many lines is one
// line here, and what is stored is untouched.
func cutWord(word string) string {
	word = strings.Join(strings.Fields(word), " ")
	runes := []rune(word)
	if len(runes) <= unansweredWord {
		return word
	}
	return string(runes[:unansweredWord]) + "…"
}

// age is when something happened, with how long ago it was; nothing for a time the brief lacks.
func age(at *time.Time, now time.Time) string {
	if at == nil {
		return ""
	}
	return " " + clockTime(*at) + ", " + ago(at.Sub(now)) + " ago"
}

// clockTime is a time as the brief writes it: UTC, to the minute.
func clockTime(at time.Time) string { return at.UTC().Format("2006-01-02T15:04Z") }

// ago is a duration in one unit: minutes, hours or days.
func ago(d time.Duration) string {
	switch d := d.Abs(); {
	case d < time.Hour:
		return strconv.FormatInt(int64(d.Minutes()), 10) + "m"
	case d < 24*time.Hour:
		return strconv.FormatInt(int64(d.Hours()), 10) + "h"
	default:
		return strconv.FormatInt(int64(d.Hours()/24), 10) + "d"
	}
}

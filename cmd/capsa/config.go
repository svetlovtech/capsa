package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa"
)

// newConfigCmd is `capsa config show|export|check`: the configuration of one
// installation — seen, carried to another machine, and checked there.
func newConfigCmd(c *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show, export and check the configuration",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(newConfigShowCmd(c), newConfigExportCmd(c), newConfigCheckCmd(c))
	return cmd
}

// ---------------------------------------------------------------------------
// The settings, in one table
// ---------------------------------------------------------------------------

// scope is what `capsa config export` does with a setting.
type scope uint8

const (
	// local is this machine's own — where the server listens, how it logs,
	// a file's path. Never exported; the export names it as left out.
	local scope = iota
	// shared must be the same for the same database to behave the same.
	shared
	// byFile is the path of a file the other machine may not have: written
	// commented out, with the instruction to copy the file.
	byFile
)

// setting is one CAPSA_* variable the server reads, in the order of
// .env.example. The table drives `config show` and `config export`; a test
// binds it to that file and to the loader.
type setting struct {
	name string
	// value is the effective value — what LoadConfig resolved, the default
	// included — or "" when there is none.
	value func(c *capsa.Config) string
	// secret is never shown as its value (set or empty) and is a placeholder
	// in a redacted export. dsn is an address (the server's URL) whose
	// password is treated like one.
	secret bool
	dsn    bool
	scope  scope
	// note is the comment line before the key in an export.
	note string
}

var configSettings = []setting{
	{name: "CAPSA_HELIX_URL", value: func(c *capsa.Config) string { return c.HelixURL }, dsn: true, scope: shared,
		note: "the HelixDB server capsa talks to"},
	{name: "CAPSA_HELIX_API_KEY", value: func(c *capsa.Config) string { return c.HelixAPIKey }, secret: true, scope: shared,
		note: "the bearer key of an authenticating proxy in front of the server; empty for a server reached directly"},
	{name: "CAPSA_HTTP_ADDR", value: func(c *capsa.Config) string { return c.HTTPAddr }, scope: local},
	{name: "CAPSA_LOG_LEVEL", value: func(c *capsa.Config) string { return c.LogLevel }, scope: local},
	{name: "CAPSA_LOG_FORMAT", value: func(c *capsa.Config) string { return c.LogFormat }, scope: local},
	{name: "CAPSA_EMBEDDINGS_BASE_URL", value: func(c *capsa.Config) string { return c.EmbeddingsBaseURL }, scope: shared,
		note: "embeddings: the model the stored vectors were made with — the same on every machine"},
	{name: "CAPSA_EMBEDDINGS_API_KEY", value: func(c *capsa.Config) string { return c.EmbeddingsAPIKey }, secret: true, scope: shared},
	{name: "CAPSA_EMBEDDINGS_MODEL", value: func(c *capsa.Config) string { return c.EmbeddingsModel }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_DIM", value: func(c *capsa.Config) string { return strconv.Itoa(c.EmbeddingsDim) }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", value: func(c *capsa.Config) string { return c.EmbeddingsQueryInstruction }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_DOC_PREFIX", value: func(c *capsa.Config) string { return c.EmbeddingsDocPrefix }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_INPUT_TYPE", value: func(c *capsa.Config) string { return strconv.FormatBool(c.EmbeddingsInputType) }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_DATA_COLLECTION", value: func(c *capsa.Config) string { return c.EmbeddingsDataCollection }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_FALLBACK_URL", value: func(c *capsa.Config) string { return c.EmbeddingsFallbackURL }, scope: shared,
		note: "the second embeddings endpoint: the same model, asked once when the first fails"},
	{name: "CAPSA_EMBEDDINGS_FALLBACK_API_KEY", value: func(c *capsa.Config) string { return c.EmbeddingsFallbackAPIKey }, secret: true, scope: shared},
	{name: "CAPSA_EMBEDDINGS_TIMEOUT_SECONDS", value: func(c *capsa.Config) string { return seconds(c.EmbeddingsTimeout) }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_RECIPE", value: func(c *capsa.Config) string { return c.EmbeddingsRecipe }, scope: shared,
		note: "what text a chunk is embedded as: the model and the recipe are a vector's identity"},
	{name: "CAPSA_FTS_NORM", value: func(c *capsa.Config) string { return strconv.FormatBool(c.FTSNorm) }, scope: shared,
		note: "the word search's opt-in normalisation: a chunk's normalised words under an index of their own"},
	{name: "CAPSA_INDEX_INTERVAL_SECONDS", value: func(c *capsa.Config) string { return seconds(c.IndexInterval) }, scope: shared},
	{name: "CAPSA_TASK_LEASE_SECONDS", value: func(c *capsa.Config) string { return seconds(c.TaskLease) }, scope: shared,
		note: "how long a claim holds a task"},
	{name: "CAPSA_QUERYLOG_RETENTION_DAYS", value: func(c *capsa.Config) string { return strconv.Itoa(c.QueryLogRetentionDays) }, scope: shared,
		note: "how many days the query log keeps a logged search; 0 keeps every row"},
	{name: "CAPSA_RERANK_BASE_URL", value: func(c *capsa.Config) string { return c.RerankBaseURL }, scope: shared,
		note: "reranking: the order a search answers in"},
	{name: "CAPSA_RERANK_API_KEY", value: func(c *capsa.Config) string { return c.RerankAPIKey }, secret: true, scope: shared},
	{name: "CAPSA_RERANK_MODEL", value: func(c *capsa.Config) string { return c.RerankModel }, scope: shared},
	{name: "CAPSA_RERANK_API", value: func(c *capsa.Config) string { return c.RerankAPI }, scope: shared},
	{name: "CAPSA_RERANK_CANDIDATES", value: func(c *capsa.Config) string { return strconv.Itoa(c.RerankCandidates) }, scope: shared},
	{name: "CAPSA_RERANK_MIN_SCORE", value: func(c *capsa.Config) string {
		return strconv.FormatFloat(float64(c.RerankMinScore), 'g', -1, 32)
	}, scope: shared},
	{name: "CAPSA_INSTRUCTIONS_FILE", value: func(c *capsa.Config) string { return c.InstructionsFile }, scope: byFile},
	{name: "CAPSA_MCP_MAX_RESULT_BYTES", value: func(c *capsa.Config) string { return strconv.Itoa(c.MaxResultBytes) }, scope: shared,
		note: "the MCP server's own settings"},
	{name: "CAPSA_TOOLS", value: func(c *capsa.Config) string { return strings.Join(c.Tools, ",") }, scope: shared},
}

// readinessAddrEnvName is not a server setting (`capsa ready` reads it), but
// it belongs to the machine as the local settings do, and an export says so.
const readinessAddrEnvName = "READINESS_ADDR"

// keysOf are the names of the settings of one scope, in the table's order.
func keysOf(s scope) []string {
	var names []string
	for _, k := range configSettings {
		if k.scope == s {
			names = append(names, k.name)
		}
	}
	return names
}

// leftOutKeys are the keys an export never writes: the machine's own.
func leftOutKeys() []string {
	return append(keysOf(local), readinessAddrEnvName)
}

func seconds(d time.Duration) string { return strconv.Itoa(int(d.Seconds())) }

// ---------------------------------------------------------------------------
// config show
// ---------------------------------------------------------------------------

// newConfigShowCmd is `capsa config show`: every setting with the value in
// effect — a secret as set or empty, the database password masked. It needs
// a configuration that loads (the error of one that does not names the
// setting) and never opens the database.
func newConfigShowCmd(c *cli) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Print the effective configuration (secrets masked)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if asJSON {
				shown := map[string]string{}
				for _, k := range configSettings {
					shown[k.name] = shownValue(k, &c.cfg)
				}
				printJSON(shown)
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			p := printer{w: w}
			for _, k := range configSettings {
				value := oneLine(shownValue(k, &c.cfg))
				if value == "" {
					value = "(empty)"
				}
				p.printf("%s\t%s\n", k.name, value)
			}
			if p.err != nil {
				return p.err
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVarP(&asJSON, "json", "j", false, "one JSON document instead of the table")
	return cmd
}

// oneLine is a value with its line breaks written as \n: the default query
// instruction holds one, and a table row is a line.
func oneLine(v string) string {
	return strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(v)
}

// shownValue is a setting as `config show` prints it: a secret as set or
// empty, a URL with its password masked, anything else as it is in effect.
func shownValue(k setting, c *capsa.Config) string {
	v := k.value(c)
	switch {
	case k.secret:
		if v == "" {
			return "empty"
		}
		return "set"
	case k.dsn:
		return maskDSN(v)
	}
	return v
}

// isURL says whether an address is a URL with a host — the only form that
// is ever echoed. Anything else may hold a password in a form nothing here
// parses, so it is not echoed at all.
func isURL(dsn string) bool {
	u, err := url.Parse(dsn)
	return err == nil && u.Host != ""
}

// maskDSN is the server's address with its password under *** — the way
// `capsa doctor` shows one — or a word, when it is not a URL.
func maskDSN(dsn string) string {
	if !isURL(dsn) {
		return "(not a URL)"
	}
	masked, _ := dsnWithPassword(dsn, "***")
	return masked
}

// redactDSN is maskDSN with a placeholder instead of the password, for a
// redacted export; changed says whether there was one to replace.
func redactDSN(dsn string) (string, bool) {
	if !isURL(dsn) {
		return "(not a URL)", true
	}
	return dsnWithPassword(dsn, placeholderPassword)
}

// dsnWithPassword is an address with its password replaced by mark,
// written as it is (not percent-encoded); changed says whether there was
// one. A URL without a password comes back as it is.
func dsnWithPassword(dsn, mark string) (out string, changed bool) {
	u, err := url.Parse(dsn)
	if err != nil || u.User == nil {
		return dsn, false
	}
	if _, set := u.User.Password(); !set {
		return dsn, false
	}
	u.User = url.UserPassword(u.User.Username(), "***")
	// url.String escapes what it does not let through; the doctor's form.
	out = strings.ReplaceAll(u.String(), "%2A%2A%2A", "***")
	if mark != "***" {
		// After the scheme, `:***@` can only be the end of the userinfo:
		// a username escapes a colon, an asterisk or an at-sign.
		i := strings.Index(out, "://")
		j := strings.Index(out[i:], ":***@")
		out = out[:i+j] + ":" + mark + "@" + out[i+j+len(":***@"):]
	}
	return out, true
}

// ---------------------------------------------------------------------------
// config export
// ---------------------------------------------------------------------------

// Formats of `capsa config export --format`.
const (
	exportEnv  = "env"
	exportJSON = "json"
)

// Placeholders of a redacted export, in angle brackets: a server handed one
// refuses to start rather than running with a wrong key or none at all. A
// secret nobody set is not written at all — the file loads as it is, and the
// other machine has no key to put back.
const (
	placeholderSet      = "<set>"
	placeholderPassword = "<password>"
)

// placeholderWarning is what `capsa config check` says of a setting whose
// value in effect is a redacted export's placeholder: the file was used as it
// was written, and this is the one to fill.
func placeholderWarning(name string) string {
	return name + " holds a redacted export's placeholder: put the real value back before use"
}

// placeholders names the settings whose value in effect is a placeholder of a
// redacted export: a secret that was `<set>`, an address with `<password>`.
func placeholders(c *capsa.Config) []string {
	var names []string
	for _, k := range configSettings {
		v := k.value(c)
		if (k.secret && v == placeholderSet) || (k.dsn && strings.Contains(v, ":"+placeholderPassword+"@")) {
			names = append(names, k.name)
		}
	}
	return names
}

// exportSummary is what `config export` prints on stdout once the file is
// written.
type exportSummary struct {
	Path         string   `json:"path"`
	Format       string   `json:"format"`
	Redacted     bool     `json:"redacted"`
	Mode         string   `json:"mode,omitempty"`
	Written      []string `json:"written"`
	RedactedKeys []string `json:"redacted_keys"`
	Commented    []string `json:"commented"`
	LeftOut      []string `json:"left_out"`
	Note         string   `json:"note"`
}

// newConfigExportCmd is `capsa config export`: the shared settings as one
// env file a second machine uses as it is — ENV_FILE=<file> capsa serve, or
// copied as .env next to the binary. The file holds the database password
// and the API keys in clear, so it goes to a file the command creates with
// mode 0600 and never to stdout; --redact writes placeholders instead and
// may go to stdout.
func newConfigExportCmd(c *cli) *cobra.Command {
	var out, format string
	var redact, force bool
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write the shared settings as an env file for another machine",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			// The flags are parsed by now: a mistake in invoking the command
			// is answered before any configuration is read.
			if err := exportUsage(format, out, redact, force); err != nil {
				return err
			}
			return c.load(cmd.Name())
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			text, sum, err := renderExport(&c.cfg, format, redact, time.Now().UTC())
			if err != nil {
				return fmt.Errorf("config export: %w", err)
			}
			if out == "" {
				return printRedacted(text, &sum)
			}
			path, err := filepath.Abs(out)
			if err != nil {
				return fmt.Errorf("config export: %w", err)
			}
			if err := writePrivate(path, text, force); err != nil {
				return fmt.Errorf("config export: %w", err)
			}
			sum.Path, sum.Mode = path, "0600"
			printJSON(sum)
			return nil
		},
	}
	cmd.Flags().StringVarP(&out, "out", "o", "", "the file to write (mode 0600; an existing one is refused unless --force)")
	cmd.Flags().StringVarP(&format, "format", "f", exportEnv, "env (an env file) or json")
	cmd.Flags().BoolVarP(&redact, "redact", "r", false, "write <set> instead of a secret that is set — one that is not set is not written; without --out the file goes to stdout")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing --out file")
	return cmd
}

// exportUsage refuses the flags of `capsa config export` as they cannot go
// together: the format, and a file-less export that is not redacted.
func exportUsage(format, out string, redact, force bool) error {
	switch {
	case format != exportEnv && format != exportJSON:
		return usagef("--format is env or json, got %q", format)
	case out == "" && !redact:
		return usagef("config export needs --out FILE: the file holds the database password and the API keys in clear (mode 0600); --redact writes placeholders instead and may go to stdout")
	case out == "" && force:
		return usagef("--force replaces the file named by --out")
	}
	return nil
}

// printRedacted writes a redacted export to stdout — the file itself is the
// output — and its summary to stderr as a diagnostic.
func printRedacted(text string, sum *exportSummary) error {
	if _, err := os.Stdout.WriteString(text); err != nil {
		return fmt.Errorf("config export: %w", err)
	}
	fmt.Fprintf(os.Stderr, "config export: %d keys to stdout, %d redacted, %d left out: %s\n",
		len(sum.Written), len(sum.RedactedKeys), len(sum.LeftOut), sum.Note)
	return nil
}

// renderExport is the export in either format, and its summary. madeAt is
// in the header: what the file is, when and by which capsa version it was
// made.
func renderExport(c *capsa.Config, format string, redact bool, madeAt time.Time) (string, exportSummary, error) {
	note := "use it with ENV_FILE set to the file (or copy it as .env next to the binary), then run `capsa config check` the same way on the other machine; "
	if redact {
		note += "the placeholders stand for the secrets — put the real values back before use"
	} else {
		note += "it holds secrets in clear — never commit it"
	}
	sum := exportSummary{Format: format, Redacted: redact, LeftOut: leftOutKeys(),
		RedactedKeys: []string{}, Commented: []string{}, Note: note}
	// A value that is the default is written too: an explicit value travels,
	// and a default can change between versions.
	values := map[string]string{}
	for _, k := range configSettings {
		switch k.scope {
		case local:
			// The machine's own: left out, and named so in the header.
		case shared:
			v, placeholder, written := exportValue(k, c, redact)
			if !written {
				continue
			}
			sum.Written = append(sum.Written, k.name)
			values[k.name] = v
			if placeholder {
				sum.RedactedKeys = append(sum.RedactedKeys, k.name)
			}
		case byFile:
			if v := k.value(c); v != "" {
				values[k.name] = v
				sum.Commented = append(sum.Commented, k.name)
			}
		}
	}
	if format == exportJSON {
		return renderJSONExport(values, &sum, madeAt)
	}
	text, err := renderEnv(values, &sum, madeAt)
	return text, sum, err
}

// exportValue is a shared setting's value in an export, whether it is a
// placeholder, and whether it is written at all: under --redact a secret
// that is set is <set>, a database password is <password>, and a secret
// nobody set is not written — `<empty>` read back as a key, and the other
// machine's check refused the file for a key beside no endpoint.
func exportValue(k setting, c *capsa.Config, redact bool) (value string, placeholder, written bool) {
	v := k.value(c)
	switch {
	case redact && k.secret:
		if v == "" {
			return "", false, false
		}
		return placeholderSet, true, true
	case redact && k.dsn:
		out, changed := redactDSN(v)
		return out, changed, true
	}
	return v, false, true
}

// renderEnv is the env file: a header that says what it is, then the shared
// settings in the table's order, each as a double-quoted value godotenv
// reads back exactly — except one that ends with a backslash, which its
// quoting cannot carry: that is an error, and the JSON format has it.
func renderEnv(values map[string]string, sum *exportSummary, madeAt time.Time) (string, error) {
	for _, k := range configSettings {
		if v, written := values[k.name]; written && strings.HasSuffix(v, `\`) {
			return "", fmt.Errorf("%s ends with a backslash, which an env file cannot quote; --format json carries it", k.name)
		}
	}
	var b strings.Builder
	header := []string{
		"capsa — the shared configuration of one installation, for another machine.",
		"Made by capsa " + buildVersion() + " on " + madeAt.Format(time.RFC3339) + ".",
	}
	if sum.Redacted {
		header = append(header, "Redacted: "+placeholderSet+" and "+placeholderPassword+" stand for the secrets —",
			"put the real values back before use; a secret that was not set is not written.")
	} else {
		header = append(header, "It holds the database password and the API keys in clear:",
			"never commit it; keep it readable by its owner alone (0600).")
	}
	header = append(header,
		"Use it: ENV_FILE=/path/to/this-file capsa serve — or copy it as .env next to the binary —",
		"then `ENV_FILE=... capsa config check` on the other machine.",
		"Left out, this machine's own: "+strings.Join(sum.LeftOut, ", ")+".",
	)
	for _, h := range header {
		b.WriteString("# " + h + "\n")
	}
	for _, k := range configSettings {
		v, written := values[k.name]
		if !written {
			continue
		}
		if k.note != "" {
			b.WriteString("\n# " + k.note + ".\n")
		}
		if k.scope == byFile {
			b.WriteString("# " + k.name + " names a file this machine has and another may not: copy the file, then uncomment.\n")
			b.WriteString("# ")
		}
		b.WriteString(k.name + "=" + envQuote(v) + "\n")
	}
	return b.String(), nil
}

// jsonExport is the JSON format of an export: the settings as one object,
// and what the env format says in comments.
type jsonExport struct {
	Export    exportAbout       `json:"export"`
	Settings  map[string]string `json:"settings"`
	Commented map[string]string `json:"commented,omitempty"`
}

// exportAbout is the header of a JSON export.
type exportAbout struct {
	Version  string   `json:"version"`
	MadeAt   string   `json:"made_at"`
	Redacted bool     `json:"redacted"`
	LeftOut  []string `json:"left_out"`
	Warning  string   `json:"warning"`
}

func renderJSONExport(values map[string]string, sum *exportSummary, madeAt time.Time) (string, exportSummary, error) {
	warning := "holds the database password and the API keys in clear: never commit it"
	if sum.Redacted {
		warning = "redacted: the placeholders stand for the secrets — put the real values back before use"
	}
	doc := jsonExport{
		Export: exportAbout{Version: buildVersion(), MadeAt: madeAt.Format(time.RFC3339), Redacted: sum.Redacted, LeftOut: sum.LeftOut,
			Warning: warning},
		Settings: map[string]string{},
	}
	for _, k := range configSettings {
		if v, written := values[k.name]; written {
			if k.scope == byFile {
				if doc.Commented == nil {
					doc.Commented = map[string]string{}
				}
				doc.Commented[k.name] = v
			} else {
				doc.Settings[k.name] = v
			}
		}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // a URL with & stays readable
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return "", *sum, fmt.Errorf("encode the export: %w", err)
	}
	return buf.String(), *sum, nil
}

// envQuote writes v as a double-quoted value of an env file: the one form
// godotenv reads back exactly. An unquoted value loses a `$` (it expands
// variables) and everything after ` #`; in double quotes, backslash, quote,
// newline, carriage return and dollar are the characters it reads.
func envQuote(v string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range v {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '$':
			b.WriteString(`\$`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// writePrivate writes text to path through a temporary file in the same
// directory and a rename: the file is never half-written and is always mode
// 0600 — CreateTemp's — even when it replaces one that was wider. Without
// force an existing file is an error, never overwritten.
func writePrivate(path, text string, force bool) error {
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%s exists: pass --force to replace it", path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("stat %s: %w", path, err)
		}
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return fmt.Errorf("write a temporary file next to %s: %w", path, err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // a no-op once the rename took it
	if _, err := f.WriteString(text); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", tmp, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("move %s to %s: %w", tmp, path, err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// config check
// ---------------------------------------------------------------------------

// checkReport is what `capsa config check` answers: whether this machine, as
// configured, can use the HelixDB server — reached, its indexes built, its
// storage (the doctor's own checks). IndexesBuilt names the indexes this
// check built, as every process does at its start.
type checkReport struct {
	OK           bool          `json:"ok"`
	Version      string        `json:"version"`
	Database     checkDatabase `json:"database"`
	IndexesBuilt []string      `json:"indexes_built"`
	// Warnings are the doctor's warnings: a server that keeps its data in
	// memory, a build the server is not done with.
	Warnings   []string        `json:"warnings"`
	Embeddings checkEmbeddings `json:"embeddings"`
	// Error is why the check failed: the doctor's failed checks, one a line.
	Error string `json:"error,omitempty"`
}

// checkDatabase is the HelixDB server that was checked, its password masked.
type checkDatabase struct {
	URL       string `json:"url"`
	Reachable bool   `json:"reachable"`
}

// checkEmbeddings is what this machine would embed with.
type checkEmbeddings struct {
	BaseURL      string `json:"base_url"`
	Model        string `json:"model"`
	Dim          int    `json:"dim"`
	APIKey       string `json:"api_key"` // set or empty
	VectorSearch bool   `json:"vector_search"`
}

// modelWarning is said on every check: what a second machine can get wrong
// without a word from the database. The model is recorded per chunk — a
// vector another model made is not ranked, and `capsa index` makes it
// again — but the instruction put before a query and the prefix put before
// a document are not recorded anywhere.
const modelWarning = "the database records which embedding model made each vector, but not the instruction or the prefix " +
	"the texts were sent with: compare CAPSA_EMBEDDINGS_QUERY_INSTRUCTION and CAPSA_EMBEDDINGS_DOC_PREFIX with the export " +
	"of the machine that indexed it — a query embedded under another instruction does not compare, and the search degrades without a word"

// newConfigCheckCmd is `capsa config check`: on the other machine, after
// ENV_FILE names the export — the HelixDB server reached, ready, with the
// indexes of the graph built (the doctor's own checks), and the embedding
// model this machine would use. Exit 1 when the server cannot be used.
func newConfigCheckCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Check that this machine can use the configured HelixDB server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r := checkReport{Version: buildVersion(), Warnings: []string{}, IndexesBuilt: []string{},
				Database: checkDatabase{URL: maskDSN(c.cfg.HelixURL)},
				Embeddings: checkEmbeddings{BaseURL: c.cfg.EmbeddingsBaseURL, Model: c.cfg.EmbeddingsModel, Dim: c.cfg.EmbeddingsDim,
					APIKey: "empty", VectorSearch: c.cfg.EmbeddingsBaseURL != ""},
			}
			// A redacted export used as it was written: each placeholder is
			// named here as the one to fill, whatever the server answers.
			for _, name := range placeholders(&c.cfg) {
				r.Warnings = append(r.Warnings, placeholderWarning(name))
			}
			if c.cfg.EmbeddingsAPIKey != "" {
				r.Embeddings.APIKey = "set"
			}
			client, err := c.cfg.NewClient()
			if err != nil {
				r.Error = err.Error()
				return r.finish()
			}
			defer func() { _ = client.Close() }()
			report, err := capsa.Doctor(cmd.Context(), client, c.cfg.VectorWidth(), false, c.logger)
			if err != nil {
				r.Error = err.Error()
				return r.finish()
			}
			if report.IndexesBuilt != nil {
				r.IndexesBuilt = report.IndexesBuilt
			}
			r.Database.Reachable = true
			r.readChecks(report)
			r.Error = strings.TrimSpace(strings.TrimSuffix(r.Error, ";"))
			r.Warnings = append(r.Warnings, modelWarning)
			r.OK = report.Ready
			return r.finish()
		},
	}
}

// readChecks folds the doctor's checks into the report: a failed one is an
// error (the server's own: the database is not reachable), a warning one a
// warning; a passing one is said in full by `capsa doctor` and needs no word
// here.
func (r *checkReport) readChecks(report *capsa.Report) {
	for _, check := range report.Checks {
		switch check.Status {
		case capsa.StatusFailed:
			r.Error += check.Name + ": " + check.Detail + "; "
			if check.Name == "server" {
				r.Database.Reachable = false
			}
		case capsa.StatusWarn:
			r.Warnings = append(r.Warnings, check.Name+": "+check.Detail)
		case capsa.StatusOK:
		}
	}
}

// finish prints the report and turns a failed check into the exit code.
func (r *checkReport) finish() error {
	printJSON(r)
	if r.OK {
		return nil
	}
	return fmt.Errorf("config check failed: %s", r.Error)
}

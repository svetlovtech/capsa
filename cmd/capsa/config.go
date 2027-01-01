package main

import (
	"bytes"
	"context"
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
	"github.com/svetlovtech/capsa/internal/httpx"
)

func newConfigCmd(c *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show, export and check the configuration",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(newConfigShowCmd(c), newConfigExportCmd(c), newConfigCheckCmd(c))
	return cmd
}

// scope is what `capsa config export` does with a setting.
type scope uint8

const (
	// local is this machine's own; an export never writes it.
	local scope = iota
	// shared must be the same for the same database to behave the same.
	shared
	// byFile is a path the other machine may not have: written commented out.
	byFile
)

// setting is one CAPSA_* variable the server reads, in the order of
// .env.example, which a test binds this table to.
type setting struct {
	name string
	// value is the effective value, the default included; "" when there is none.
	value func(c *capsa.Config) string
	// secret is never shown as its value (set or empty). address is an address — the database's, a
	// server's, a provider's — quoted by its scheme and its host alone: its user information, a path
	// and a query are treated like a secret's, since a key travels in each; dsnList is the table of
	// named databases, name=address entries apart by commas, each address treated as address is.
	secret  bool
	address bool
	dsnList bool
	scope   scope
	// note is the comment line before the key in an export.
	note string
}

var configSettings = []setting{
	{name: "CAPSA_DATABASE_URL", value: func(c *capsa.Config) string { return c.DatabaseURL }, address: true, scope: shared,
		note: "the PostgreSQL database capsa opens: a connection string in the URL form"},
	{name: "CAPSA_DATABASES", value: databasesOf, dsnList: true, scope: shared,
		note: "the other databases of the installation, name=address apart by commas, each address a PostgreSQL connection string in the URL form; the database CAPSA_DATABASE_URL names is the home"},
	{name: "CAPSA_DATABASE_PER_BASE", value: func(c *capsa.Config) string { return onOrOff(c.DatabasePerBase) }, scope: shared,
		note: "whether a base made from now on lives in a database of its own in the instance; on by default"},
	{name: "CAPSA_SERVER_URL", value: func(c *capsa.Config) string { return c.ServerURL }, address: true, scope: shared,
		note: "the capsa server this binary is the client of: set alone, `capsa mcp` carries stdio to its /mcp and no database is opened"},
	{name: "CAPSA_SERVERS_FILE", value: func(c *capsa.Config) string { return c.ServersFile }, scope: local,
		note: "the file of the capsa servers `capsa hub` carries a client's stdio to: a path of this machine, naming each server and the variable its token is read from — a token is never in the file"},
	{name: "CAPSA_ADMIN_LOGIN", value: func(c *capsa.Config) string { return c.AdminLogin }, scope: shared,
		note: "the login of the first administrator: with CAPSA_ADMIN_PASSWORD set, the start asserts the account and no hand may change it"},
	{name: "CAPSA_ADMIN_PASSWORD", value: func(c *capsa.Config) string { return c.AdminPassword }, secret: true, scope: shared},
	{name: "CAPSA_HTTP_ADDR", value: func(c *capsa.Config) string { return c.HTTPAddr }, scope: local},
	{name: "CAPSA_LOG_LEVEL", value: func(c *capsa.Config) string { return c.LogLevel }, scope: local},
	{name: "CAPSA_LOG_FORMAT", value: func(c *capsa.Config) string { return c.LogFormat }, scope: local},
	{name: "CAPSA_TRUSTED_PROXIES", value: func(c *capsa.Config) string { return c.TrustedProxies.String() }, scope: shared,
		note: "the proxies whose X-Forwarded-For names the browser to the login's throttle: the proxy's address alone"},
	{name: "CAPSA_EMBEDDINGS_BASE_URL", value: func(c *capsa.Config) string { return c.EmbeddingsBaseURL }, address: true, scope: shared,
		note: "embeddings: the model the stored vectors were made with — the same on every machine"},
	{name: "CAPSA_EMBEDDINGS_API_KEY", value: func(c *capsa.Config) string { return c.EmbeddingsAPIKey }, secret: true, scope: shared},
	{name: "CAPSA_EMBEDDINGS_MODEL", value: func(c *capsa.Config) string { return c.EmbeddingsModel }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_DIM", value: func(c *capsa.Config) string { return strconv.Itoa(c.EmbeddingsDim) }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_QUERY_INSTRUCTION", value: func(c *capsa.Config) string { return c.EmbeddingsQueryInstruction }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_DOC_PREFIX", value: func(c *capsa.Config) string { return c.EmbeddingsDocPrefix }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_INPUT_TYPE", value: func(c *capsa.Config) string { return strconv.FormatBool(c.EmbeddingsInputType) }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_DATA_COLLECTION", value: func(c *capsa.Config) string { return c.EmbeddingsDataCollection }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_FALLBACK_URL", value: func(c *capsa.Config) string { return c.EmbeddingsFallbackURL }, address: true, scope: shared,
		note: "the second embeddings endpoint: the same model, asked once when the first fails"},
	{name: "CAPSA_EMBEDDINGS_FALLBACK_API_KEY", value: func(c *capsa.Config) string { return c.EmbeddingsFallbackAPIKey }, secret: true, scope: shared},
	{name: "CAPSA_EMBEDDINGS_TIMEOUT_SECONDS", value: func(c *capsa.Config) string { return seconds(c.EmbeddingsTimeout) }, scope: shared},
	{name: "CAPSA_EMBEDDINGS_RECIPE", value: func(c *capsa.Config) string { return c.EmbeddingsRecipe }, scope: shared,
		note: "what text a chunk is embedded as: the model and the recipe are a vector's identity"},
	{name: "CAPSA_EMBEDDINGS_USD_PER_MTOK", value: func(c *capsa.Config) string { return price(c.EmbeddingsUSDPerMTok) }, scope: shared,
		note: "the price the embeddings' tokens are estimated at, in USD per million: the operator's figure, since capsa knows no provider's price"},
	{name: "CAPSA_FTS_NORM", value: func(c *capsa.Config) string { return strconv.FormatBool(c.FTSNorm) }, scope: shared,
		note: "the word search's normalisation, on by default: a chunk's normalised words under an index of their own"},
	{name: "CAPSA_FTS_K1", value: func(c *capsa.Config) string { return strconv.FormatFloat(c.FTSK1, 'g', -1, 64) }, scope: shared,
		note: "BM25's k1 for the word search, the engine's own 1.2 by default, 0 to 2: the word indexes' own — a change builds them again"},
	{name: "CAPSA_FTS_B", value: func(c *capsa.Config) string { return strconv.FormatFloat(c.FTSB, 'g', -1, 64) }, scope: shared,
		note: "BM25's b for the word search, 0.75 by default, 0 to 1: the word indexes' own — a change builds them again"},
	{name: "CAPSA_FILE_MAX_MB", value: func(c *capsa.Config) string { return strconv.Itoa(c.FileMaxMB) }, scope: shared,
		note: "the largest file the store takes, in megabytes: a blob over it is refused by its count before a byte is written, and never cut"},
	{name: "CAPSA_TEXT_PDF_COMMAND", value: func(c *capsa.Config) string { return strings.Join(c.TextPDFCommand, " ") }, scope: shared,
		note: "the program that reads a PDF's text when a file is stored, its words apart and never a shell; empty: a PDF is stored as written and its text is not read"},
	{name: "CAPSA_FETCH_ALLOW", value: func(c *capsa.Config) string { return c.FetchAllow.String() }, scope: shared,
		note: "the addresses and ranges memory_attach may fetch a file from although they are not on the public Internet; empty: every one is refused"},
	{name: "CAPSA_FILE_ROOTS", value: func(c *capsa.Config) string { return strings.Join(c.FileRoots, ",") }, scope: shared,
		note: "the absolute paths, apart by commas, memory_attach may read a file from by its path; empty: by URL alone"},
	{name: "CAPSA_FILES_DIR", value: func(c *capsa.Config) string { return c.FilesDir }, scope: local,
		note: "the directory of the file store, where the bytes of a bundle's assets live by their SHA-256; empty: no store, and an upload of bytes is refused by name"},
	{name: "CAPSA_S3_BUCKET", value: func(c *capsa.Config) string { return c.S3Bucket }, scope: local,
		note: "the one bucket of the file store, an object under aa/bb/<sha256>; set, it serves and CAPSA_FILES_DIR must be empty: one store an installation"},
	{name: "CAPSA_S3_ENDPOINT", value: func(c *capsa.Config) string { return c.S3Endpoint }, address: true, scope: local,
		note: "the S3 API's address, a stand-in or another host, the bucket in the path; empty: the service's own"},
	{name: "CAPSA_S3_REGION", value: func(c *capsa.Config) string { return c.S3Region }, scope: local,
		note: "the region the signature names; required beside the bucket"},
	{name: "CAPSA_S3_ACCESS_KEY_ID", value: func(c *capsa.Config) string { return c.S3AccessKeyID }, secret: true, scope: local},
	{name: "CAPSA_S3_SECRET_ACCESS_KEY", value: func(c *capsa.Config) string { return c.S3SecretAccessKey }, secret: true, scope: local},
	{name: "CAPSA_VECTOR_HALF", value: func(c *capsa.Config) string { return strconv.FormatBool(c.VectorHalf) }, scope: shared,
		note: "the index of the vector search over halfvec, off by default: half the bytes a vector in the index, the page ordered again by the full vectors"},
	{name: "CAPSA_INDEX_BUILD_MEM", value: func(c *capsa.Config) string { return c.IndexBuildMem }, scope: shared,
		note: "the memory the build of the vector index takes for itself alone, a size with its unit; empty: the server's own value stands"},
	{name: "CAPSA_INDEX_INTERVAL_SECONDS", value: func(c *capsa.Config) string { return seconds(c.IndexInterval) }, scope: shared},
	{name: "CAPSA_TASK_LEASE_SECONDS", value: func(c *capsa.Config) string { return seconds(c.TaskLease) }, scope: shared,
		note: "how long a claim holds a task"},
	{name: "CAPSA_QUERYLOG_RETENTION_DAYS", value: func(c *capsa.Config) string { return strconv.Itoa(c.QueryLogRetentionDays) }, scope: shared,
		note: "how many days the query log keeps a logged search; 0 keeps every row"},
	{name: "CAPSA_JOURNAL_RETENTION_DAYS", value: func(c *capsa.Config) string { return strconv.Itoa(c.JournalRetentionDays) }, scope: shared,
		note: "how many days the journal keeps a call of a tool or of the API; 0 keeps every row"},
	{name: "CAPSA_TRASH_DAYS", value: func(c *capsa.Config) string { return strconv.Itoa(c.TrashDays) }, scope: shared,
		note: "how many days a deleted concept stays in the trash before the worker purges it; 1 to 3650"},
	{name: "CAPSA_VERSIONS_KEEP", value: func(c *capsa.Config) string { return strconv.Itoa(c.VersionsKeep) }, scope: shared,
		note: "how many versions of a concept are kept, the current one among them; 0 keeps every version"},
	{name: "CAPSA_RERANK_BASE_URL", value: func(c *capsa.Config) string { return c.RerankBaseURL }, address: true, scope: shared,
		note: "reranking: the order a search answers in"},
	{name: "CAPSA_RERANK_API_KEY", value: func(c *capsa.Config) string { return c.RerankAPIKey }, secret: true, scope: shared},
	{name: "CAPSA_RERANK_MODEL", value: func(c *capsa.Config) string { return c.RerankModel }, scope: shared},
	{name: "CAPSA_RERANK_API", value: func(c *capsa.Config) string { return c.RerankAPI }, scope: shared},
	{name: "CAPSA_RERANK_WORDS", value: func(c *capsa.Config) string { return onOrOff(c.RerankWords) }, scope: shared,
		note: "reranking: whether a configured reranker orders the answer of the word search"},
	{name: "CAPSA_RERANK_VECTOR", value: func(c *capsa.Config) string { return onOrOff(c.RerankVector) }, scope: shared,
		note: "reranking: whether a configured reranker orders the answer of the vector search"},
	{name: "CAPSA_RERANK_TIMEOUT_SECONDS", value: func(c *capsa.Config) string { return seconds(c.RerankTimeout) }, scope: shared},
	{name: "CAPSA_RERANK_CANDIDATES", value: func(c *capsa.Config) string { return strconv.Itoa(c.RerankCandidates) }, scope: shared},
	{name: "CAPSA_RERANK_CACHE_MIN", value: func(c *capsa.Config) string { return strconv.Itoa(int(c.RerankCacheTTL.Minutes())) }, scope: shared},
	{name: "CAPSA_CONNECTION_PAGE", value: func(c *capsa.Config) string { return strconv.Itoa(c.ConnectionPage) }, scope: shared},
	{name: "CAPSA_RERANK_MIN_SCORE", value: func(c *capsa.Config) string {
		return strconv.FormatFloat(float64(c.RerankMinScore), 'g', -1, 32)
	}, scope: shared},
	{name: "CAPSA_RERANK_USD_PER_MTOK", value: func(c *capsa.Config) string { return price(c.RerankUSDPerMTok) }, scope: shared,
		note: "the price the reranker's tokens are estimated at, in USD per million: the operator's figure, since capsa knows no provider's price"},
	{name: "CAPSA_INSTRUCTIONS_FILE", value: func(c *capsa.Config) string { return c.InstructionsFile }, scope: byFile},
	{name: "CAPSA_WARM_QUERIES_FILE", value: func(c *capsa.Config) string { return c.WarmQueriesFile }, scope: byFile,
		note: "a file whose lines are the queries the worker warms the vectors of; empty warms nothing"},
	{name: "CAPSA_MCP_MAX_RESULT_BYTES", value: func(c *capsa.Config) string { return strconv.Itoa(c.MaxResultBytes) }, scope: shared,
		note: "the MCP server's own settings"},
	{name: "CAPSA_MCP_UNCHANGED_MIN", value: func(c *capsa.Config) string { return strconv.Itoa(c.MCPUnchangedMin) }, scope: shared,
		note: "minutes a whole file a token read is answered by an unchanged marker on the same token's re-read of the same version; 0 to 1440, 0 turns it off"},
	{name: "CAPSA_TOOLS", value: func(c *capsa.Config) string { return strings.Join(c.Tools, ",") }, scope: shared},
	{name: "CAPSA_PLUGINS", value: pluginsOf, scope: shared, note: "the plugins on: a comma list, none for no plugin, empty for the console's word"},
	{name: "CAPSA_UPDATE_CHECK", value: func(c *capsa.Config) string { return onOrOff(c.UpdateCheck) }, scope: shared,
		note: "whether the server asks GitHub whether a newer release is out: off turns it off"},
}

// pluginsOf writes CAPSA_PLUGINS as the template reads it: nothing for a variable that is unset, and
// `none` for a list that is set and empty — the two mean different things to a server.
func pluginsOf(c *capsa.Config) string {
	if c.Plugins == nil {
		return ""
	}
	if len(c.Plugins) == 0 {
		return "none"
	}
	return strings.Join(c.Plugins, ",")
}

// onOrOff is a setting that takes the two words, as the template writes them.
func onOrOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// databasesOf is the table of named databases as its setting is written: name=address, apart by commas, in the
// order named.
func databasesOf(c *capsa.Config) string {
	entries := make([]string, 0, len(c.Databases))
	for _, db := range c.Databases {
		entries = append(entries, db.Name+"="+db.URL)
	}
	return strings.Join(entries, ",")
}

// readinessAddrEnvName is not a setting, but belongs to the machine as the local ones do.
const readinessAddrEnvName = "READINESS_ADDR"

func keysOf(s scope) []string {
	var names []string
	for _, k := range configSettings {
		if k.scope == s {
			names = append(names, k.name)
		}
	}
	return names
}

func leftOutKeys() []string {
	return append(keysOf(local), readinessAddrEnvName)
}

func seconds(d time.Duration) string { return strconv.Itoa(int(d.Seconds())) }

// price is a price in USD per million tokens as `config show` writes it: "" when none is named.
func price(p *float64) string {
	if p == nil {
		return ""
	}
	return strconv.FormatFloat(*p, 'g', -1, 64)
}

// envFileKey is the row of `capsa config show` that names the env file that was read and the rule that
// chose it. It is no setting of the server's.
const envFileKey = "ENV_FILE"

// newConfigShowCmd is `capsa config show`: no server is opened. The last row names the env file the
// settings were read from, and which wins there: the file or the environment.
func newConfigShowCmd(c *cli) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "show",
		Short: "Print the effective configuration (secrets masked)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			rows := configSettings
			if asJSON {
				shown := map[string]string{}
				for _, k := range rows {
					shown[k.name] = shownValue(k, &c.cfg)
				}
				shown[envFileKey] = c.envFile.String()
				printJSON(shown)
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			p := printer{w: w}
			for _, k := range rows {
				value := oneLine(shownValue(k, &c.cfg))
				if value == "" {
					value = "(empty)"
				}
				p.printf("%s\t%s\n", k.name, value)
			}
			p.printf("%s\t%s\n", envFileKey, c.envFile.String())
			if p.err != nil {
				return p.err
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVarP(&asJSON, "json", "j", false, "one JSON document instead of the table")
	return cmd
}

// oneLine: a table row is a line, and the default query instruction holds a break.
func oneLine(v string) string {
	return strings.NewReplacer("\n", `\n`, "\r", `\r`, "\t", `\t`).Replace(v)
}

// shownValue: a secret as set or empty, an address by its scheme and its host.
func shownValue(k setting, c *capsa.Config) string {
	v := k.value(c)
	switch {
	case k.secret:
		if v == "" {
			return "empty"
		}
		return "set"
	case k.address:
		masked, _ := httpx.MaskUserInfo(v, "***")
		return masked
	case k.dsnList:
		masked, _ := mapAddresses(v, masking("***"))
		return masked
	}
	return v
}

// mapAddresses is a list of name=address entries apart by commas with mask over each address; changed says
// whether one was. An empty list is nobody's, and an entry without = stays as it is.
func mapAddresses(list string, mask func(address string) (string, bool)) (string, bool) {
	if list == "" {
		return "", false
	}
	var changed bool
	entries := strings.Split(list, ",")
	for i, entry := range entries {
		name, address, _ := strings.Cut(entry, "=")
		out, c := mask(address)
		entries[i], changed = name+"="+out, changed || c
	}
	return strings.Join(entries, ","), changed
}

// masking is httpx.MaskUserInfo under mark: what a list of addresses takes.
func masking(mark string) func(address string) (string, bool) {
	return func(address string) (string, bool) {
		shown, changed := httpx.MaskUserInfo(address, mark)
		return shown, changed
	}
}

const (
	exportEnv  = "env"
	exportJSON = "json"
)

// Placeholders of a redacted export: a server handed one refuses to start
// rather than running with a wrong key or none at all. A secret nobody set
// is not written at all. The placeholder of an address stands where its whole
// user information stood, the user name with the password: a key is written
// as the user name as often as the password, and nothing in an address tells
// the two apart. Its characters are ones no user information of a parsed URL
// holds, so the load refuses the address until the real one is put back. An
// address that carries a path, a query or a fragment is written as <set>
// whole: a key travels in them as in the user information, so they are neither
// shown nor carried, and what is cut another machine needs.
const (
	placeholderSet      = "<set>"
	placeholderPassword = "<password>"
)

// placeholderWarning is said of a setting that still holds a placeholder.
func placeholderWarning(name string) string {
	return name + " holds a redacted export's placeholder: put the real value back before use"
}

func placeholders(c *capsa.Config) []string {
	var names []string
	for _, k := range configSettings {
		v := k.value(c)
		if (k.secret && v == placeholderSet) || ((k.address || k.dsnList) && (strings.Contains(v, placeholderSet) || strings.Contains(v, placeholderPassword+"@"))) {
			names = append(names, k.name)
		}
	}
	return names
}

// exportSummary is what `config export` prints on stdout once the file is written.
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

// newConfigExportCmd is `capsa config export`: the shared settings as one env
// file for another machine. It goes to a file of mode 0600; only --redact
// may go to stdout.
func newConfigExportCmd(c *cli) *cobra.Command {
	var out, format string
	var redact, force bool
	cmd := &cobra.Command{
		Use:   "export",
		Short: "Write the shared settings as an env file for another machine",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			// A wrong invocation is answered before any configuration is read.
			if err := exportUsage(format, out, redact, force); err != nil {
				return err
			}
			return c.load()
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
	cmd.Flags().BoolVarP(&redact, "redact", "r", false, "write <set> instead of a secret that is set and instead of an address with a path or a query — a secret that is not set is not written; without --out the file goes to stdout")
	cmd.Flags().BoolVar(&force, "force", false, "replace an existing --out file")
	return cmd
}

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

// printRedacted: the file goes to stdout, its summary to stderr.
func printRedacted(text string, sum *exportSummary) error {
	if _, err := os.Stdout.WriteString(text); err != nil {
		return fmt.Errorf("config export: %w", err)
	}
	fmt.Fprintf(os.Stderr, "config export: %d keys to stdout, %d redacted, %d left out: %s\n",
		len(sum.Written), len(sum.RedactedKeys), len(sum.LeftOut), sum.Note)
	return nil
}

// renderExport is the export in either format, and its summary.
func renderExport(c *capsa.Config, format string, redact bool, madeAt time.Time) (string, exportSummary, error) {
	note := "use it with ENV_FILE set to the file (or copy it as .env next to the binary), then run `capsa config check` the same way on the other machine; "
	if redact {
		note += "the placeholders stand for the secrets, for the user information of an address and for an address with a path or a query — put the real values back before use"
	} else {
		note += "it holds secrets in clear — never commit it"
	}
	sum := exportSummary{Format: format, Redacted: redact, LeftOut: leftOutKeys(),
		RedactedKeys: []string{}, Commented: []string{}, Note: note}
	rows := configSettings
	// A default is written too: it can change between versions.
	values := map[string]string{}
	for _, k := range rows {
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
		return renderJSONExport(rows, values, &sum, madeAt)
	}
	text, err := renderEnv(rows, values, &sum, madeAt)
	return text, sum, err
}

// exportValue is a shared setting's value in an export. Under --redact a
// secret nobody set is not written: `<empty>` reads back as a key beside no
// endpoint.
func exportValue(k setting, c *capsa.Config, redact bool) (value string, placeholder, written bool) {
	v := k.value(c)
	switch {
	case redact && k.secret:
		if v == "" {
			return "", false, false
		}
		return placeholderSet, true, true
	case redact && k.address:
		value, placeholder = redactedAddress(v)
		return value, placeholder, true
	case redact && k.dsnList:
		out, changed := mapAddresses(v, redactedAddress)
		return out, changed, true
	}
	return v, false, true
}

// redactedAddress is an address as a redacted export writes it, and whether
// the setting is one to put back: <set> where the address carries a path, a
// query or a fragment — a key travels in them as in the user information, and
// what is cut another machine needs, so the whole address goes back — and
// elsewhere its scheme and its host, the user information under the
// placeholder. The load refuses both until the real value is put back.
func redactedAddress(address string) (value string, placeholder bool) {
	if hasRest(address) {
		return placeholderSet, true
	}
	return httpx.MaskUserInfo(address, placeholderPassword)
}

// hasRest: an address carries a path, a query or a fragment after its host —
// what httpx.MaskUserInfo cuts and never quotes.
func hasRest(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Host != "" && (u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "")
}

// renderEnv is the env file. A value that ends with a backslash is an error:
// the quoting cannot carry it, and the JSON format has it.
func renderEnv(rows []setting, values map[string]string, sum *exportSummary, madeAt time.Time) (string, error) {
	for _, k := range rows {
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
		header = append(header, "Redacted: "+placeholderSet+" stands for a secret that is set, and for an address that carries a path, a query or a fragment,",
			"where a key may travel: the whole address goes back. "+placeholderPassword+" stands for the user information of an address that carries none of them.",
			"Put the real values back before use. A secret that was not set is not written.")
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
	for _, k := range rows {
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

// jsonExport is the JSON format of an export: the settings as one object.
type jsonExport struct {
	Export    exportAbout       `json:"export"`
	Settings  map[string]string `json:"settings"`
	Commented map[string]string `json:"commented,omitempty"`
}

type exportAbout struct {
	Version  string   `json:"version"`
	MadeAt   string   `json:"made_at"`
	Redacted bool     `json:"redacted"`
	LeftOut  []string `json:"left_out"`
	Warning  string   `json:"warning"`
}

func renderJSONExport(rows []setting, values map[string]string, sum *exportSummary, madeAt time.Time) (string, exportSummary, error) {
	warning := "holds the database password and the API keys in clear: never commit it"
	if sum.Redacted {
		warning = "redacted: the placeholders stand for the secrets, for the user information of an address and for an address with a path or a query — put the real values back before use"
	}
	doc := jsonExport{
		Export: exportAbout{Version: buildVersion(), MadeAt: madeAt.Format(time.RFC3339), Redacted: sum.Redacted, LeftOut: sum.LeftOut,
			Warning: warning},
		Settings: map[string]string{},
	}
	for _, k := range rows {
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
// godotenv reads back exactly. An unquoted value loses a `$` and what follows ` #`.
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

// writePrivate writes text through a temporary file and a rename: the file is
// never half-written and is always mode 0600, even when it replaces one that
// was wider. Without force an existing file is an error.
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

// checkReport is what `capsa config check` answers: whether this machine can
// use the database and every database of the table. IndexesBuilt names
// the indexes this check built on the home.
type checkReport struct {
	OK       bool          `json:"ok"`
	Version  string        `json:"version"`
	Database checkDatabase `json:"database"`
	// Databases is what each database of the table answered, in the order named. The home is asked first
	// and answers in the fields above.
	Databases    []checkNamed `json:"databases,omitempty"`
	IndexesBuilt []string     `json:"indexes_built"`
	// Warnings are the doctor's warnings.
	Warnings   []string        `json:"warnings"`
	Embeddings checkEmbeddings `json:"embeddings"`
	// Error is why the check failed: the doctor's failed checks, one a line; a database of the table is named.
	Error string `json:"error,omitempty"`
}

// checkDatabase is the database that was checked: its address by its scheme and its host, the user information ***.
type checkDatabase struct {
	URL       string `json:"url"`
	Reachable bool   `json:"reachable"`
}

// checkNamed is what one database of the table answered: its address by its scheme and its host, the user information
// ***, whether it was reached and is ready, or why it could not.
type checkNamed struct {
	Name      string `json:"name"`
	URL       string `json:"url"`
	Reachable bool   `json:"reachable"`
	Ready     bool   `json:"ready"`
	Error     string `json:"error,omitempty"`
}

// checkEmbeddings is what this machine would embed with: the address by its scheme and its host, the user
// information ***.
type checkEmbeddings struct {
	BaseURL      string `json:"base_url"`
	Model        string `json:"model"`
	Dim          int    `json:"dim"`
	APIKey       string `json:"api_key"` // set or empty
	VectorSearch bool   `json:"vector_search"`
}

// modelWarning is said on every check: the model is recorded per chunk, but
// the instruction put before a query and the prefix put before a document are
// recorded nowhere.
const modelWarning = "the database records which embedding model made each vector, but not the instruction or the prefix " +
	"the texts were sent with: compare CAPSA_EMBEDDINGS_QUERY_INSTRUCTION and CAPSA_EMBEDDINGS_DOC_PREFIX with the export " +
	"of the machine that indexed it — a query embedded under another instruction does not compare, and the search degrades without a word"

// newConfigCheckCmd is `capsa config check`: the doctor's own checks on the home, and
// what a start asks of every database of the table.
func newConfigCheckCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "check",
		Short: "Check that this machine can use the configured database and every database of the table",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			home, _ := httpx.MaskUserInfo(homeURL(&c.cfg), "***")
			embeddings, _ := httpx.MaskUserInfo(c.cfg.EmbeddingsBaseURL, "***")
			r := checkReport{Version: buildVersion(), Warnings: []string{}, IndexesBuilt: []string{},
				Database: checkDatabase{URL: home},
				// The address as configured is what this machine embeds with; the document names it masked.
				Embeddings: checkEmbeddings{BaseURL: embeddings, Model: c.cfg.EmbeddingsModel, Dim: c.cfg.EmbeddingsDim,
					APIKey: "empty", VectorSearch: c.cfg.EmbeddingsBaseURL != ""},
			}
			// Each placeholder is named as the one to fill, whatever the server answers.
			for _, name := range placeholders(&c.cfg) {
				r.Warnings = append(r.Warnings, placeholderWarning(name))
			}
			if c.cfg.EmbeddingsAPIKey != "" {
				r.Embeddings.APIKey = "set"
			}
			report, err := capsa.DoctorDatabase(cmd.Context(), c.cfg.DatabaseURL, false, c.logger,
				capsa.WithPlugins(c.cfg.Plugins))
			if err != nil {
				r.Error = err.Error()
				return r.finish()
			}
			if report.IndexesBuilt != nil {
				r.IndexesBuilt = report.IndexesBuilt
			}
			r.Database.Reachable = true
			r.readChecks(report)
			// Every database of the table is asked after the home; one that is not ready fails the check.
			ready := report.Ready
			for _, db := range c.cfg.Databases {
				if !r.askNamed(cmd.Context(), db) {
					ready = false
				}
			}
			r.Error = strings.TrimSpace(strings.TrimSuffix(r.Error, ";"))
			r.Warnings = append(r.Warnings, modelWarning)
			r.OK = ready
			return r.finish()
		},
	}
}

// homeURL is the address of the home as it was named: the PostgreSQL connection string. Its value is masked
// wherever it is quoted.
func homeURL(c *capsa.Config) string {
	return c.DatabaseURL
}

// askNamed asks one database of the table what a start asks of it, and folds the answer into its row: reached,
// ready, or why not — which fails the check, named. The home is the doctor's and is not among them. The bool is
// the database's readiness. A migration this binary carries and the database does not hold yet is not ready:
// `capsa doctor --fix` applies it.
func (r *checkReport) askNamed(ctx context.Context, db capsa.Database) bool {
	masked, _ := httpx.MaskUserInfo(db.URL, "***")
	row := checkNamed{Name: db.Name, URL: masked}
	ready := func() bool {
		facts, state, err := capsa.InspectDatabase(ctx, db.URL)
		row.Reachable = facts.Version != ""
		if err != nil {
			row.Error = err.Error()
			return false
		}
		if err := facts.Require(); err != nil {
			row.Error = err.Error()
			return false
		}
		if len(state.Pending) > 0 {
			row.Error = fmt.Sprintf("the schema ledger is behind this binary by %d migration(s): capsa doctor --fix applies them", len(state.Pending))
			return false
		}
		row.Ready = true
		return true
	}()
	r.Databases = append(r.Databases, row)
	if !ready && row.Error != "" {
		r.Error += db.Name + ": " + row.Error + "; "
	}
	return ready
}

// readChecks folds the doctor's checks into the report; a passing one is said
// in full by `capsa doctor`.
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

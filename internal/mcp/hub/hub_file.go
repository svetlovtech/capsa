package hub

// The hub's file: what CAPSA_SERVERS_FILE names. The servers `capsa hub` carries stdio to, in the
// file's order, each with the name of the variable its token is read from — a token is never in the
// file. Every defect of the file, and of a variable its servers name, is a usage error of `capsa
// hub`: it names the server and its field, never a value.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

// ServersFileEnv names the hub's file (CAPSA_SERVERS_FILE).
const ServersFileEnv = "CAPSA_SERVERS_FILE"

// maxHubServers is how many servers the file names at the most.
const maxHubServers = 16

// The shape of a server's name and of the variable its token is read from.
var (
	hubName     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
	hubTokenEnv = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)
)

// hubServerKeys are the keys of a server the file knows. Any other — `token` among them — is
// refused, the key named.
var hubServerKeys = map[string]bool{"name": true, "url": true, "token_env": true}

// HubFileError is a defect of the hub's file or of a variable its servers name: a usage error of
// `capsa hub` (exit 2).
type HubFileError struct{ err error }

func (e *HubFileError) Error() string { return e.err.Error() }

func (e *HubFileError) Unwrap() error { return e.err }

func hubFileErrorf(format string, args ...any) error {
	return &HubFileError{err: fmt.Errorf(format, args...)}
}

// HubServer is one server of the hub's file.
type HubServer struct {
	// Name is what a call names as `server`.
	Name string
	// URL is the server's base address: a scheme, a host and a port at most.
	URL string
	// TokenEnv is the variable the token is read from.
	TokenEnv string
	// Token is the value of TokenEnv, read where the hub reads its settings. It reaches a request
	// and nothing else: no log line, no error, no answer.
	Token string
}

// ReadHubServers reads the hub's file: its servers in the file's order, each with the token of the
// variable it names — lookup answers a variable's value as the hub reads its settings. A token is
// never in the file: a key the file does not know is refused with the key named. No server is named
// `all`: the word asks every server at once. Every error is a *HubFileError naming the server and
// its field, never a value.
func ReadHubServers(path string, lookup func(string) string) ([]HubServer, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, hubFileErrorf("%s names a file that cannot be read: %v", ServersFileEnv, cause(err))
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, hubFileErrorf("%s is not the hub's file: a JSON object of one key, servers — an array of {name, url, token_env}", ServersFileEnv)
	}
	list, err := hubList(doc)
	if err != nil {
		return nil, err
	}
	servers := make([]HubServer, 0, len(list))
	seen := make(map[string]bool, len(list))
	for i, entry := range list {
		s, err := readHubServer(i, entry, lookup)
		if err != nil {
			return nil, err
		}
		if seen[s.Name] {
			return nil, hubFileErrorf("%s: server %q stands twice: a name stands once", ServersFileEnv, s.Name)
		}
		seen[s.Name] = true
		servers = append(servers, s)
	}
	return servers, nil
}

// HubLine is a server's line of the hub's file — the three keys the file knows, as `capsa token create
// --hub` prints it, to be pasted under servers. A token is never in it: TokenEnv names its variable.
type HubLine struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	TokenEnv string `json:"token_env"`
}

// hubTokenPrefix is what the variable of a server's token is called by; the rest is the server's name.
const hubTokenPrefix = tokenEnv + "_"

// NewHubLine is the line `capsa token create --hub` prints for a server: its name and its address, and
// the variable the token goes into — CAPSA_TOKEN_ and the name in capitals, a hyphen an underscore, so
// no two names share one. The line is read back as the hub's file reads it, before any token exists (a
// stand-in stands for the one to be minted): a name or an address the file refuses is the file's own
// error, a *HubFileError naming the field and never a value, and no token is minted for it.
func NewHubLine(name, address string) (HubLine, error) {
	line := HubLine{Name: name, URL: address, TokenEnv: hubTokenPrefix + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))}
	raw, _ := json.Marshal(line) // three strings: it cannot fail
	var entry map[string]json.RawMessage
	_ = json.Unmarshal(raw, &entry)
	if _, err := readHubServer(0, entry, mintable); err != nil {
		return HubLine{}, err
	}
	return line, nil
}

// mintable stands for the token a line's variable will hold: a line is read back before any token
// exists, and the file's reader refuses a variable that is empty.
func mintable(string) string { return "a token" }

// hubList is the array under the file's one key: no other key is known, and one to sixteen servers.
func hubList(doc map[string]json.RawMessage) ([]map[string]json.RawMessage, error) {
	for key := range doc {
		if key != "servers" {
			return nil, hubFileErrorf("%s: an unknown key, %q — the file has the one key, servers", ServersFileEnv, key)
		}
	}
	raw, ok := doc["servers"]
	if !ok {
		return nil, hubFileErrorf("%s names no server: servers is an array of one to sixteen", ServersFileEnv)
	}
	var list []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, hubFileErrorf("%s is not the hub's file: servers must be an array of {name, url, token_env}", ServersFileEnv)
	}
	switch {
	case len(list) == 0:
		return nil, hubFileErrorf("%s names no server: one to sixteen", ServersFileEnv)
	case len(list) > maxHubServers:
		return nil, hubFileErrorf("%s names %d servers: %d at the most", ServersFileEnv, len(list), maxHubServers)
	}
	return list, nil
}

// readHubServer is one entry of the file, at its place i. An error names the server by its name
// when the name is one, else by its place; and the field, never its value.
func readHubServer(i int, entry map[string]json.RawMessage, lookup func(string) string) (HubServer, error) {
	who := fmt.Sprintf("server %d", i+1)
	if name, ok := fieldOf(entry, "name"); ok && hubName.MatchString(name) {
		who = fmt.Sprintf("server %q", name)
	}
	for key := range entry {
		if !hubServerKeys[key] {
			return HubServer{}, hubFileErrorf("%s: %s: an unknown key, %q — the keys are name, url and token_env; a token is never in the file",
				ServersFileEnv, who, key)
		}
	}
	var s HubServer
	var err error
	if s.Name, err = hubField(entry, who, "name"); err != nil {
		return HubServer{}, err
	}
	if !hubName.MatchString(s.Name) {
		return HubServer{}, hubFileErrorf("%s: %s: name must match [a-z][a-z0-9-]{0,31}", ServersFileEnv, who)
	}
	if s.Name == allServers {
		// The word asks every server at once: a server so named would never be asked alone.
		return HubServer{}, hubFileErrorf("%s: %s: name is not the hub's own word %q — it asks every server at once, never one: name this server otherwise",
			ServersFileEnv, who, allServers)
	}
	if s.URL, err = hubField(entry, who, "url"); err != nil {
		return HubServer{}, err
	}
	if err := hubAddress(who, s.URL); err != nil {
		return HubServer{}, err
	}
	if s.TokenEnv, err = hubField(entry, who, "token_env"); err != nil {
		return HubServer{}, err
	}
	if !hubTokenEnv.MatchString(s.TokenEnv) {
		return HubServer{}, hubFileErrorf("%s: %s: token_env must match [A-Z][A-Z0-9_]* and name the variable the server's token is read from",
			ServersFileEnv, who)
	}
	if s.Token = strings.TrimSpace(lookup(s.TokenEnv)); s.Token == "" {
		return HubServer{}, hubFileErrorf("%s: %s: token_env names %s, which is empty: set it where the hub reads its settings — the process's environment, or an env file",
			ServersFileEnv, who, s.TokenEnv)
	}
	return s, nil
}

// hubField is a server's field as a string: present, and a string.
func hubField(entry map[string]json.RawMessage, who, key string) (string, error) {
	raw, ok := entry[key]
	if !ok {
		return "", hubFileErrorf("%s: %s: %s is required", ServersFileEnv, who, key)
	}
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", hubFileErrorf("%s: %s: %s must be a string", ServersFileEnv, who, key)
	}
	return value, nil
}

// fieldOf is a server's field when it is a string, whatever its shape.
func fieldOf(entry map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := entry[key]
	if !ok {
		return "", false
	}
	var value string
	if json.Unmarshal(raw, &value) != nil {
		return "", false
	}
	return value, true
}

// hubAddress: a server's address is checked as CAPSA_SERVER_URL is — a scheme, a host and a port at
// most; no user information, no path, no query, no fragment.
func hubAddress(who, address string) error {
	u, err := url.Parse(address)
	switch {
	case err != nil, (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "":
		return hubFileErrorf("%s: %s: url must be a base address with the scheme http or https and a host (http://127.0.0.1:8116, https://capsa.example.com)",
			ServersFileEnv, who)
	case u.User != nil:
		return hubFileErrorf("%s: %s: url must not carry user information: the token is read from the variable token_env names", ServersFileEnv, who)
	case u.Path != "" || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(address, "?#"):
		return hubFileErrorf("%s: %s: url must name the server alone: no path, no query, no fragment", ServersFileEnv, who)
	}
	return nil
}

// ByName answers the server of a name; ok is false when the file does not have it.
func ByName(servers []HubServer, name string) (HubServer, bool) {
	for _, s := range servers {
		if s.Name == name {
			return s, true
		}
	}
	return HubServer{}, false
}

// Names is the servers' names in the file's order.
func Names(servers []HubServer) []string {
	names := make([]string, len(servers))
	for i, s := range servers {
		names[i] = s.Name
	}
	return names
}

package store

import "strings"

// usageKeySep joins a row's five names into its key.
const usageKeySep = "|"

// UsageKey is the key of a row: its five names, in the order of the graph's contract.
func UsageKey(day, role, kind, model, host string) string {
	return strings.Join([]string{day, role, kind, model, host}, usageKeySep)
}

// UsageRow is one row of use — a day, a provider, a kind, a model and a host, with their counts — as the route
// answers it.
type UsageRow struct {
	Day   string `json:"day"`
	Role  string `json:"role"`
	Kind  string `json:"kind"`
	Model string `json:"model"`
	Host  string `json:"host"`
	// Calls is the HTTP exchanges, Errors the ones that failed, Texts what they carried, Tokens what the answers
	// reported and NoUsage the calls whose answer reported none.
	Calls   int64 `json:"calls"`
	Errors  int64 `json:"errors"`
	Texts   int64 `json:"texts"`
	Tokens  int64 `json:"tokens"`
	NoUsage int64 `json:"no_usage"`
}

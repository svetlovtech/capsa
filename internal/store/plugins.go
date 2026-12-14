package store

import "time"

// PluginState is one plugin's row in the store: whether the console turned it on, when and by whose hand. A row
// stands for a plugin a hand has set alone — one never set stands in no row and is in its default. Where
// CAPSA_PLUGINS is set the configuration is the whole truth and the table counts for nothing.
type PluginState struct {
	ID        string    `json:"id"`
	Enabled   bool      `json:"enabled"`
	ChangedAt time.Time `json:"changed_at"`
	ChangedBy string    `json:"changed_by"`
}

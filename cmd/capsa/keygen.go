package main

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"

	"github.com/spf13/cobra"
)

// keyLen is the content key's size in bytes: AES-256 needs 32.
const keyLen = 32

// newKeygenCmd is `capsa keygen`: print a fresh content key. A key is made
// deliberately, never at a first start: one that was generated and then lost
// takes the database with it. It needs no configuration.
func newKeygenCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "keygen",
		Short: "Print a fresh content key (CAPSA_CONTENT_KEY)",
		Args:  cobra.NoArgs,
		PersistentPreRunE: func(_ *cobra.Command, _ []string) error {
			return nil // no configuration needed
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			key := make([]byte, keyLen)
			if _, err := rand.Read(key); err != nil {
				return fmt.Errorf("keygen: %w", err)
			}
			printJSON(map[string]any{
				"CAPSA_CONTENT_KEY": base64.StdEncoding.EncodeToString(key),
				"note": "keep it in a password manager before anything is sealed with it: a lost key is a lost database. " +
					"CAPSA_CONTENT_KEY_FILE pointing at a chmod 600 file is preferred over the variable.",
			})
			return nil
		},
	}
}

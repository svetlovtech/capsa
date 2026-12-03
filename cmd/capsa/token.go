package main

import (
	"fmt"

	"github.com/spf13/cobra"
)

// newTokenCmd is `capsa token create|revoke`.
func newTokenCmd(c *cli) *cobra.Command {
	var tokenName, tokenScopes, tokenBundles string
	cmd := &cobra.Command{
		Use:   "token",
		Short: "Create and revoke bearer tokens",
		Args:  cobra.NoArgs,
	}
	create := &cobra.Command{
		Use:   "create",
		Short: "Create a token; the secret is shown once",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			plaintext, tok, err := svc.CreateToken(cmd.Context(), "cli", tokenName, split(tokenScopes), split(tokenBundles))
			if err != nil {
				return fmt.Errorf("token create: %w", err)
			}
			printJSON(map[string]any{"token": plaintext, "note": "shown once; store it now",
				"id": tok.ID, "name": tok.Name, "scopes": tok.Scopes, "bundles": tok.BundleIDs})
			return nil
		},
	}
	create.Flags().StringVarP(&tokenName, "name", "n", "", "token name (shown in logs)")
	create.Flags().StringVarP(&tokenScopes, "scopes", "s", "read", "comma-separated scopes: read,write,admin,skills (skills writes Skill concepts; write alone does not)")
	create.Flags().StringVarP(&tokenBundles, "bundles", "b", "", "comma-separated bundle slugs the token may touch (empty = all)")

	var revokeName string
	revoke := &cobra.Command{
		Use:   "revoke",
		Short: "Revoke a token by name",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			if err := svc.RevokeTokenByName(cmd.Context(), "cli", revokeName); err != nil {
				return fmt.Errorf("token revoke: %w", err)
			}
			printJSON(map[string]string{"revoked": revokeName})
			return nil
		},
	}
	revoke.Flags().StringVarP(&revokeName, "name", "n", "", "token name")
	cmd.AddCommand(create, revoke)
	return cmd
}

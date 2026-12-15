package main

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/svetlovtech/capsa/internal/plugin"
)

// cliPlugin is the audit actor of `capsa plugin on` and `capsa plugin off`:
// the command line holds no token of its own.
const cliPlugin = "cli:plugin"

// newPluginCmd is `capsa plugin`: the plugins' switches from the command line
// — the console's two, for an installation without a browser and for a script.
// Alone, it prints this help.
func newPluginCmd(c *cli) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "plugin",
		Short: "The plugins: list, on, off",
		Args:  cobra.NoArgs,
	}
	cmd.AddCommand(newPluginListCmd(c), newPluginSetCmd(c, true), newPluginSetCmd(c, false))
	return cmd
}

// newPluginListCmd is `capsa plugin list`: every plugin's status in the
// registry's order, under the admin API's key.
func newPluginListCmd(c *cli) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List the plugins and whether each is on, as the admin API answers them",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			statuses, err := svc.Plugins(cmd.Context())
			if err != nil {
				return fmt.Errorf("plugin list: %w", err)
			}
			printJSON(map[string]any{"plugins": statuses})
			return nil
		},
	}
}

// newPluginSetCmd is `capsa plugin on ID` and `capsa plugin off ID`: the
// console's switch, through the service, with the command line as the audit's
// actor. An id no plugin has is a usage error, before any configuration is
// read; a plugin the configuration fixed is refused by the service, and its
// sentence names the setting.
func newPluginSetCmd(c *cli, on bool) *cobra.Command {
	name, short := "off", "Turn a plugin off: its tools, its routes and its screen are gone until it is on again"
	if on {
		name, short = "on", "Turn a plugin on again"
	}
	return &cobra.Command{
		Use:       name + " ID",
		Short:     short,
		ValidArgs: pluginIDs(),
		Args: cobra.MatchAll(cobra.ExactArgs(1), func(_ *cobra.Command, args []string) error {
			if _, ok := plugin.Lookup(args[0]); !ok {
				return usagef("plugin %s takes a plugin's id (%s), not %q", name, strings.Join(pluginIDs(), ", "), args[0])
			}
			return nil
		}),
		RunE: func(cmd *cobra.Command, args []string) error {
			svc, err := c.service()
			if err != nil {
				return err
			}
			status, err := svc.SetPlugin(cmd.Context(), cliPlugin, args[0], on)
			if err != nil {
				return fmt.Errorf("plugin %s: %w", name, err)
			}
			printJSON(status)
			return nil
		},
	}
}

// pluginIDs is every plugin's id in the registry's order: what `on` and `off`
// complete, and what an unknown id is refused beside.
func pluginIDs() []string {
	out := make([]string, 0, len(plugin.All))
	for _, p := range plugin.All {
		out = append(out, p.ID)
	}
	return out
}

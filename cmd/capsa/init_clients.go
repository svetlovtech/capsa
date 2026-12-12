package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// The clients of a terminal's setup: found on this machine, offered by name; their entries are the ones
// `capsa token create --client` draws, written by each client's own command. No shape is written a second time.

// initFound are the clients the setup offers: what is looked for on the PATH, by the OS's rule, and the name
// --client knows the client by.
var initFound = []struct{ exe, name, label string }{
	{"claude", "claude-code", "Claude Code"},
	{"opencode", "opencode", "OpenCode"},
	{"codex", "codex", "Codex"},
}

// initLookPath is how a name is looked for on the PATH; a test points it at a directory of its own.
var initLookPath = exec.LookPath

// foundClient is a client the setup offers: --client's name for it, the command looked for, and whether
// that command is on the PATH.
type foundClient struct {
	name  string
	exe   string
	label string
	found bool
}

// foundClients lists the clients the setup offers, in their order, each as the PATH has it or not.
func foundClients() []foundClient {
	out := make([]foundClient, 0, len(initFound))
	for _, c := range initFound {
		_, err := initLookPath(c.exe)
		out = append(out, foundClient{name: c.name, exe: c.exe, label: c.label, found: err == nil})
	}
	return out
}

// chosenClient is a client the person chose in the setup. Its entry is written by the client's own command
// when writeNow is set, as --apply does; otherwise the entry is printed, to be added by hand.
type chosenClient struct {
	name     string
	writeNow bool
}

// askClients asks which of the clients found on this machine reach capsa — any number of them; a client not
// found is offered too, said as not found, and its entry is printed. A client found and chosen is asked one
// thing more: whether its entry is written now. Where Claude Code is on the PATH, its plugin is asked of.
func (in *initOptions) askClients(ask initAsker) error {
	found := foundClients()
	ask.say("Which clients should reach capsa? (any number, like 1,3; Enter: none)")
	for i, c := range found {
		ask.say("  " + strconv.Itoa(i+1) + ") " + clientLabel(c) + ": " + initFoundWord(c.found))
	}
	var chosen []int
	for {
		line, err := ask.ask("Choose", "")
		if err != nil {
			return err
		}
		var ok bool
		if chosen, ok = initChoice(line, len(found)); ok {
			break
		}
		ask.say("choose numbers from 1 to " + strconv.Itoa(len(found)) + ", apart by commas, all, or press Enter")
	}
	for _, i := range chosen {
		c := chosenClient{name: found[i].name}
		if found[i].found {
			now, err := ask.confirm("Write the entry into "+clientLabel(found[i])+" now, with its own command? (no: the entry is printed, to add by hand)", true)
			if err != nil {
				return err
			}
			c.writeNow = now
		} else {
			ask.say(clientLabel(found[i]) + " is not on the PATH: its entry is printed, to add once the client is installed")
		}
		in.clients = append(in.clients, c)
	}
	return in.askPlugin(ask, found)
}

// askPlugin asks for the plugin of Claude Code — its two hooks — when claude is on the PATH. Asked, never
// forced: the default is no.
func (in *initOptions) askPlugin(ask initAsker, found []foundClient) error {
	if !slices.ContainsFunc(found, func(c foundClient) bool { return c.name == "claude-code" && c.found }) {
		return nil
	}
	yes, err := ask.confirm("Install capsa's plugin for Claude Code too (its two hooks), by claude's own commands?", false)
	if err != nil {
		return err
	}
	in.plugin = yes
	return nil
}

// clientLabel is a client as the setup names it: its name and the command looked for.
func clientLabel(c foundClient) string {
	return c.label + " (" + c.exe + ")"
}

// initClientLabel is a client as the end of a run names it: its name among those the setup offers, elsewhere
// the name --client knows it by.
func initClientLabel(name string) string {
	for _, c := range initFound {
		if c.name == name {
			return c.label
		}
	}
	return name
}

func initFoundWord(found bool) string {
	if found {
		return "found"
	}
	return "not found"
}

// initChoice reads a line that chooses any number of n options: their numbers apart by commas or spaces, `all`,
// or nothing. A number outside 1 to n is no choice; one chosen twice is taken once.
func initChoice(line string, n int) ([]int, bool) {
	line = strings.ToLower(strings.TrimSpace(line))
	if line == "" {
		return nil, true
	}
	if line == "all" {
		return everyOption(n), true
	}
	var out []int
	for _, word := range strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		k, err := strconv.Atoi(word)
		if err != nil || k < 1 || k > n {
			return nil, false
		}
		if !slices.Contains(out, k-1) {
			out = append(out, k-1)
		}
	}
	slices.Sort(out)
	return out, true
}

func everyOption(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// The plugin of Claude Code: the repository's marketplace, and the plugin in it.
const (
	initPluginMarketplace = "svetlovtech/capsa"
	initPluginName        = "capsa@capsa"
)

// initPluginInstall installs capsa's plugin for Claude Code by the client's own two commands: the marketplace
// added, then the plugin installed at user scope. The client's output goes to out as it comes. A test
// replaces it.
var initPluginInstall = func(ctx context.Context, out io.Writer) error {
	for _, argv := range [][]string{{"plugin", "marketplace", "add", initPluginMarketplace}, {"plugin", "install", initPluginName}} {
		cmd := exec.CommandContext(ctx, "claude", argv...) // #nosec G204 -- claude's documented commands, arguments built here
		cmd.Stdout, cmd.Stderr = out, out
		if err := cmd.Run(); err != nil {
			if _, exited := errors.AsType[*exec.ExitError](err); !exited {
				return fmt.Errorf("`claude %s` did not run", strings.Join(argv, " "))
			}
			return fmt.Errorf("`claude %s` exited %d", strings.Join(argv, " "), exitStatus(err))
		}
	}
	return nil
}

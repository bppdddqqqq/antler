package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
)

// completionRegistration puts `antler completion <shell>` in the registry rather
// than letting cobra add its own.
//
// Cobra adds one automatically and it worked -- but it never reached
// registry(), and registry() is what rootSpec() renders the help from. The
// result was a command that existed, ran, and appeared nowhere in `antler --help`.
// Registering it here is what keeps the tree and the help from disagreeing.
//
// Disabling cobra's version does NOT remove the hidden `__complete` command the
// generated scripts call: ExecuteC adds that unconditionally and gates only the
// user-facing one. Losing it would break completion in every shell while the
// scripts still looked correct, so TestTheHiddenCompleteCommandStillAnswers
// pins it.
func completionRegistration() registration {
	const short = "print the shell completion script for bash, zsh or fish"
	return registration{
		spec: Spec{
			Name: "completion",
			Args: []Arg{{Name: "shell", Metavar: "SHELL", Help: "bash, zsh or fish"}},
		},
		help: short,
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, short, runCompletion)
		},
	}
}

// The script this prints is not a snapshot of the command tree. Every
// completion it offers is fetched by calling this binary back (`antler __complete
// ...`) at the moment you press tab, so it describes whatever tree the binary
// has right now.
//
// That is the whole reason it replaced a shtab dump of the Python implementation's argparse
// parser: a snapshot taken from the retired Python implementation could not
// know about a Go-only command, and `context` and `tui` were uncompletable in
// all three shells because of it. A script that delegates cannot drift.
func runCompletion(env *Env, spec Spec, flags flagLookup, args []string) error {
	if len(args) != 1 {
		return errors.New("completion takes exactly one shell: bash, zsh or fish")
	}
	// A freshly built tree rather than the running command: the run signature
	// carries no *cobra.Command, and the tree is a pure function of the config,
	// so rebuilding it yields the same script.
	root := newRoot(env.Cfg, env.Opts, env.Stdout, env.Stderr, env.IsTTY)
	switch args[0] {
	case "bash":
		return root.GenBashCompletionV2(render.Unwrap(env.Stdout), true)
	case "zsh":
		return root.GenZshCompletion(render.Unwrap(env.Stdout))
	case "fish":
		return root.GenFishCompletion(render.Unwrap(env.Stdout), true)
	default:
		return fmt.Errorf("unsupported shell %q: bash, zsh or fish", args[0])
	}
}

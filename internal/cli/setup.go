package cli

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// ---------- setup ----------
//
// `antler setup` connects antler to a person's Jira, Confluence, GitHub,
// GitLab or Bitbucket. Everything it decides lives in internal/setup; this is
// the command line around it: `setup detect`, a read that asks a server which
// deployment answers at an address, and the flag commands that write a
// workspace -- an ordinary profile, `defaultOrganisation`, nothing else -- each
// through the write gate, like `pack add` (A12). Bare `antler setup` is the
// wizard that asks the same engine's questions at a terminal
// (setup_wizard.go).

const setupHelp = "connect antler to your Jira, Confluence, GitHub, GitLab, Bitbucket or CI, a question at a time"

// setupRegistration is the wizard, and the noun the setup verbs hang under.
// A read, as `antler tui` is (A13): it asks before every write it makes and
// writes through the flag commands' engine, so it is in no write list itself,
// and it is excluded from the MCP server, which has no terminal to ask at.
func setupRegistration() registration {
	return registration{
		spec: Spec{Name: "setup"},
		help: setupHelp,
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, setupHelp, runSetup)
		},
	}
}

// prober is detection's way out: each probe on a fresh anonymous client for
// its host, so the only thing setup ever sends a host a person names is an
// unauthenticated GET.
func (e *Env) prober() setup.Prober { return envProber{e} }

type envProber struct{ e *Env }

func (p envProber) Probe(ctx context.Context, host, path string) (transport.ProbeAnswer, error) {
	return p.e.anonymousClient(host).Probe(ctx, path)
}

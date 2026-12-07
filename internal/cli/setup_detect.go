package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func setupDetectRegistration() registration {
	const help = "ask a server, without signing in, which product and deployment answers at an address"
	return registration{
		spec: Spec{
			Name: "detect",
			Args: []Arg{
				{Name: "product", Help: "jira, confluence, github, gitlab, bitbucket or jenkins"},
				{Name: "address", Nargs: "?", Help: "the server's address, a URL or a link into it; " +
					"github.com and gitlab.com when left out for github and gitlab"},
			},
		},
		help:  help,
		group: "setup",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runSetupDetect)
		},
	}
}

// runSetupDetect prints the detection and exits by its outcome: 0 for found
// and for ask (a question is an answer the person gives with --deployment),
// 3 for a host that did not answer, 1 for every other, after printing -- the
// --json document too, so a program reads the why either way.
func runSetupDetect(env *Env, spec Spec, flags flagLookup, args []string) error {
	p, err := setup.ParseProduct(args[0])
	if err != nil {
		return err
	}
	address := ""
	if len(args) > 1 {
		address = args[1]
	}
	if address == "" {
		switch p {
		case setup.GitHub, setup.Actions:
			address = "github.com"
		case setup.GitLab:
			address = setup.GitLabComHost
		default:
			return fmt.Errorf("setup detect %s needs the server's address: antler setup detect %s <address>", p, p)
		}
	}
	var d setup.Detection
	host, err := setup.HostOf(p, address)
	var unsupported *setup.UnsupportedError
	switch {
	case errors.As(err, &unsupported):
		d = setup.Detection{Product: p, Host: unsupported.Host, Outcome: setup.Unsupported, Why: unsupported.Why, Probes: []setup.Probe{}}
	case err != nil:
		return err
	default:
		d = setup.Detect(context.Background(), p, host, env.prober())
	}

	if asJSON, _ := env.jsonMode(); asJSON {
		if _, err := render.Emit(env.Stdout, d, true); err != nil {
			return err
		}
	} else {
		printDetection(env, d)
	}
	switch d.Outcome {
	case setup.Found, setup.Ask:
		return nil
	case setup.Unreachable:
		// Exit 3, as every command exits for a host that does not answer
		// (#220): a script retries that, where a host that answered as
		// something else is a verdict a retry will not change.
		return fmt.Errorf("%w: %s at %s: %s", transport.ErrUnreachable, d.Product, render.Line(d.Host), render.Line(d.Phrase()))
	}
	return fmt.Errorf("%s at %s: %s", d.Product, render.Line(d.Host), render.Line(d.Phrase()))
}

// printDetection is the verdict, its evidence, and one line per request sent:
// the status and content type each answered with, and whether it redirected --
// never where to, and never a body.
func printDetection(env *Env, d setup.Detection) {
	out := env.Stdout
	fmt.Fprintf(out, "%s at %s: %s\n", d.Product, render.Line(d.Host), render.Line(d.Phrase()))
	fmt.Fprintf(out, "  %s\n", render.Line(d.Why))
	if d.ConfluenceOnSite {
		fmt.Fprintf(out, "  Confluence answers on %s too\n", render.Line(d.Host))
	}
	for _, p := range d.Probes {
		if p.Error != "" {
			fmt.Fprintf(out, "  %s  no answer\n", p.Path)
			continue
		}
		line := fmt.Sprintf("  %s  %d", p.Path, p.Status)
		if p.ContentType != "" {
			line += " " + render.Line(p.ContentType)
		}
		if p.Redirect != "" {
			line += " -> " + p.Redirect + " redirect"
		}
		fmt.Fprintln(out, strings.TrimRight(line, " "))
	}
}

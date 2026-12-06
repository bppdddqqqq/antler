package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// ciParamsDescShown caps a description in `ci params`: it is often a
// paragraph of HTML, and --json carries it whole.
const ciParamsDescShown = 200

func ciParamsRegistration() registration {
	const help = "list the parameters a job defines: name, type, default, choices and description"
	return registration{
		spec: Spec{
			Name: "params",
			Args: []Arg{{Name: "job", Help: "a job path, without #<n>"}},
			Keys: ciKeys(),
		},
		help:  help,
		group: "ci",
		build: func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runCIParams) },
	}
}

// ciParamsResult is `ci params --json`.
type ciParamsResult struct {
	Job        ci.JobPath    `json:"job"`
	Parameters []ci.ParamDef `json:"parameters"`
}

func runCIParams(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	if _, n, err := ci.ParseRef(args[0]); err != nil {
		return err
	} else if n != 0 {
		return fmt.Errorf("ci params takes a job path, not a build; give it without #%d", n)
	}
	c, p, _, err := ciTarget(ctx, env, args[0])
	if err != nil {
		return err
	}
	pr, ok := c.(ci.ParamReader)
	if !ok {
		// Unreachable with jenkins-2, which reads them; a second CI kind
		// without them is refused by name, never approximated.
		s, _ := env.source(config.RoleCI)
		return fmt.Errorf("source %q is kind %q, which cannot list a job's parameters", s.Name, s.Kind)
	}
	defs, err := pr.Params(ctx, p)
	if errors.Is(err, ci.ErrNoSuchJob) {
		return ciJobMissing(p)
	}
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, c, ciParamsResult{Job: p, Parameters: defs}); handled {
		return err
	}
	if len(defs) == 0 {
		fmt.Fprintf(env.Stdout, "  %s: no parameters\n", ciPath(p))
		return nil
	}
	fmt.Fprintf(env.Stdout, "  %s: %d parameters\n", ciPath(p), len(defs))
	for _, d := range defs {
		fmt.Fprintf(env.Stdout, "    %s  %s\n", render.Line(d.Name), ciParamLine(d))
		if desc := strings.TrimSpace(render.Line(d.Description)); desc != "" {
			fmt.Fprintf(env.Stdout, "      %s\n", render.Trunc(desc, ciParamsDescShown))
		}
	}
	return nil
}

// ciParamLine is a definition's kind, default and choices. Values are quoted,
// so an empty default reads as "" rather than as nothing.
func ciParamLine(d ci.ParamDef) string {
	if d.Kind == ci.KindUnsupported {
		return fmt.Sprintf("unsupported (%s): ci run refuses this job", render.Line(d.Class))
	}
	s := d.Kind
	if d.Default == nil {
		s += "  no default"
	} else {
		s += "  default " + ciQuote(*d.Default)
	}
	if d.Kind == ci.KindChoice {
		q := make([]string, len(d.Choices))
		for i, c := range d.Choices {
			q[i] = ciQuote(c)
		}
		s += "  choices " + strings.Join(q, ", ")
	}
	return s
}

func ciQuote(s string) string {
	return fmt.Sprintf("%q", render.Trunc(s, ciParamShown))
}

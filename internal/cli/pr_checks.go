package cli

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// ---------- pr checks ----------

func prChecksRegistration() registration {
	const blurb = "the CI checks the code host has for a pull request's head commit"
	return registration{
		spec: Spec{
			Name:  "checks",
			Args:  []Arg{{Name: "id"}},
			Keys:  []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: bbFlags(),
		},
		help:  blurb,
		group: "pr",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runPRChecks)
		},
	}
}

// prChecksJSON is `pr checks`' --json document. Checks is always an array:
// [] is the server saying no CI reported anything on Commit, and a read that
// failed is an error and a non-zero exit, never an empty list.
type prChecksJSON struct {
	ID     int64         `json:"id"`
	Commit string        `json:"commit"`
	Checks []forge.Check `json:"checks"`
}

func runPRChecks(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	repo, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	c, src, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	if !canReadChecks(c) {
		return noCommitChecksErr(src)
	}
	pr, _, err := c.PR(ctx, repo, args[0], false)
	if err != nil {
		return err
	}
	head := pr.Source.Commit
	checks, err := readPRChecks(ctx, c, src, repo, pr)
	if err != nil {
		return err
	}
	// The adapter is not offered to --json-raw: the checks are one or two
	// reads of their own (two on GitHub), and the only raw bytes an adapter
	// keeps are the pull request's, which are not this answer. So --json-raw
	// falls through to the model, as it does for any kind without raw bytes.
	if handled, err := emitModelOrRaw(env, nil, prChecksJSON{ID: pr.ID, Commit: head, Checks: checks}); handled {
		return err
	}

	out := env.Stdout
	fmt.Fprintf(out, "\nchecks on PR #%d at %s: %s\n", pr.ID, render.Line(short7(head)), forge.CheckSummary(checks))
	if len(checks) == 0 {
		return nil
	}
	fmt.Fprintln(out)
	for _, ch := range checks {
		line := fmt.Sprintf("  %-9s  %s", ch.State, render.Line(render.Fit(ch.Name, 60)))
		if ch.Description != "" {
			line += "  " + render.Line(render.Fit(ch.Description, 60))
		}
		if ch.Commit != "" {
			// Reported on a commit the host made for the pull request (a
			// GitLab merged-results pipeline), not on the head itself.
			line += "  [on " + render.Line(short7(ch.Commit)) + "]"
		}
		fmt.Fprintln(out, line)
		if ch.URL != "" {
			fmt.Fprintf(out, "             %s\n", render.Line(ch.URL))
		}
	}
	return nil
}

func noCommitChecksErr(src config.Source) error {
	return fmt.Errorf("%s (%s) reports no commit checks antler can read", src.Name, src.Kind)
}

// prChecksLine is `antler pr`'s checks line: the summary, or why there is
// none. Unavailable is the reason a read that was attempted failed.
func prChecksLine(checks *[]forge.Check, unavailable string) string {
	if checks != nil {
		return "checks: " + forge.CheckSummary(*checks)
	}
	return "checks: unavailable (" + render.Line(unavailable) + ")"
}

// prChecks reads the checks of pr's head commit for `antler pr`. It never
// fails the read it decorates: a host without the capability, a pull request
// with no head commit, or a read that failed all come back as a reason, and
// the checks as nil -- while a read that succeeded with nothing reported is a
// non-nil pointer to an empty slice. That pointer is what keeps "none
// reported" and "could not read" apart all the way to --json.
func prChecks(ctx context.Context, c forge.Code, src config.Source, repo forge.RepoRef, pr *forge.PullRequest) (*[]forge.Check, string) {
	checks, err := readPRChecks(ctx, c, src, repo, pr)
	if err != nil {
		return nil, render.Line(err.Error())
	}
	return &checks, ""
}

func canReadChecks(c forge.Code) bool {
	_, pcr := c.(forge.PRChecksReader)
	_, ccr := c.(forge.CommitChecksReader)
	return pcr || ccr
}

// readPRChecks is the one place a pull request's checks are read from: the
// host's own pull-request-aware reading where it has one (GitLab, whose
// pipeline may not run on the head commit), and the head commit's checks
// otherwise. A host with neither is refused by name.
func readPRChecks(ctx context.Context, c forge.Code, src config.Source, repo forge.RepoRef, pr *forge.PullRequest) ([]forge.Check, error) {
	if pcr, ok := c.(forge.PRChecksReader); ok {
		return pcr.PRChecks(ctx, repo, pr)
	}
	cr, ok := c.(forge.CommitChecksReader)
	if !ok {
		return nil, noCommitChecksErr(src)
	}
	if pr.Source.Commit == "" {
		return nil, fmt.Errorf("%s did not say what pull request #%d's head commit is, so there is no commit to read the checks of", src.Name, pr.ID)
	}
	return cr.CommitChecks(ctx, repo, pr.Source.Commit)
}

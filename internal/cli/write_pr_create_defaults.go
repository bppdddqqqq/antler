package cli

import (
	"context"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// prCreateDefaults reads what a pull-request template is pre-filled with:
// the default branch, the server's default reviewers for this source and that
// branch without the caller, and the reviewer groups. These are the same
// optional interfaces planPRCreate asks, asked earlier, so the person sees
// the answers as text they can change rather than having them applied after
// the editor closes.
//
// A failed read is a Problems line and never an error: the template still
// opens, and the planner resolves that default itself at plan time. It reads
// and never prints, for the reason planPRCreate does not.
func (e *Env) prCreateDefaults(ctx context.Context, c forge.Code, repo forge.RepoRef, source string) create.PRDefaults {
	var d create.PRDefaults
	if dbr, ok := c.(forge.DefaultBranchReader); ok {
		switch b, err := dbr.DefaultBranch(ctx, repo); {
		case err != nil:
			d.Problems = append(d.Problems, "the default branch: "+err.Error())
		case b == "":
			// An empty answer with no error is still no target: writing it
			// into the template would aim the pull request at nothing.
			d.Problems = append(d.Problems, "the default branch: the server named none")
		default:
			d.Target = b
		}
	} else {
		d.Problems = append(d.Problems, "the default branch: this code host cannot report it")
	}
	if _, ok := c.(forge.ReviewerGroupReader); ok {
		d.HasGroups = true
		if gs, err := reviewerGroupsOf(ctx, c, repo); err != nil {
			d.Problems = append(d.Problems, "the reviewer groups: "+err.Error())
		} else {
			d.Groups = gs
		}
	}
	dr, ok := c.(forge.DefaultReviewersReader)
	switch {
	case !ok:
		// A host with no default reviewers has an answer, and it is nobody.
		d.ReviewersKnown = true
	case d.Target == "":
		d.Problems = append(d.Problems, "the default reviewers: they depend on the target branch, which could not be read")
	default:
		names, err := dr.DefaultReviewers(ctx, repo, "refs/heads/"+source, "refs/heads/"+d.Target)
		if err != nil {
			d.Problems = append(d.Problems, "the default reviewers: "+err.Error())
			break
		}
		me, err := c.Me(ctx)
		if err != nil {
			d.Problems = append(d.Problems, "who you are, to leave you off the reviewers: "+err.Error())
			break
		}
		d.Reviewers, d.ReviewersKnown = dedupeExcept(names, me.Name), true
	}
	return d
}

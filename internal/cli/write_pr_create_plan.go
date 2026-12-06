package cli

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// planPRCreate is everything `antler pr create` decides before it asks: the
// target, the refs, whether the branch is on the server, the reviewers, and
// the summary the confirmation prints.
//
// It is the TUI's too, reached through Options.PlanPRCreate. The TUI used to
// call CreatePR without any of this, and so sent an empty target, a bare
// source and no default reviewers -- a second implementation of a create,
// which is the drift CLAUDE.md calls not negotiable.
//
// It reads and never prints: the TUI runs it under the alt screen, where a
// line on stderr scribbles over the frame. The reviewer warning is therefore
// runPRCreate's, after this returns. c is asked for the optional interfaces
// by type assertion, so it must be the adapter itself (a CodeWriter is one)
// rather than a wrapper around it.
func (e *Env) planPRCreate(ctx context.Context, c forge.Code, r create.PRRequest) (create.PRPlan, error) {
	// Default branch, reviewer groups and default reviewers are each an
	// optional interface on the adapter, asked for by type assertion (#89).
	// They were Bitbucket requests made through Bitbucket's own client, so
	// this command refused every other code host before asking anything;
	// now a host without one contributes nothing, or -- for a flag that
	// names the concept -- is refused by name.
	if _, ok := c.(forge.ReviewerGroupReader); len(r.Groups) > 0 && !ok {
		return create.PRPlan{}, errNoReviewerGroups
	}
	if r.Source == "" {
		return create.PRPlan{}, errors.New("no source branch to create a pull request from")
	}
	ref := r.Repo
	toBranch := r.Target
	if toBranch == "" {
		dbr, ok := c.(forge.DefaultBranchReader)
		if !ok {
			return create.PRPlan{}, fmt.Errorf("this code host cannot report its default branch. Pass --to <branch>.")
		}
		// A failed or empty lookup falls back to master, which is what this
		// command has always done; the server then refuses a branch that is
		// not there by name.
		var err error
		if toBranch, err = dbr.DefaultBranch(ctx, ref); err != nil || toBranch == "" {
			toBranch = "master"
		}
	}
	if r.Source == toBranch {
		return create.PRPlan{}, fmt.Errorf("source and target are both %s", pyRepr(r.Source))
	}
	fromRef, toRef := "refs/heads/"+r.Source, "refs/heads/"+toBranch

	// Fail early and clearly if the branch was never pushed. An exact lookup
	// where the host has one: the substring listing below loses a short name
	// to a hundred longer ones containing it (#252), and is kept only for a
	// host that cannot be asked about one branch.
	onServer := false
	if bf, ok := c.(forge.BranchFinder); ok {
		var err error
		if onServer, err = bf.HasBranch(ctx, ref, r.Source); err != nil {
			return create.PRPlan{}, err
		}
	} else {
		branches, err := c.Branches(ctx, ref, forge.BranchQuery{Match: r.Source, Limit: 100})
		if err != nil {
			return create.PRPlan{}, err
		}
		for _, b := range branches {
			if b.Display == r.Source {
				onServer = true
			}
		}
	}
	if !onServer {
		return create.PRPlan{}, fmt.Errorf("branch %s is not on the server in %s. Push it first:\n"+
			"  git push -u origin %s", pyRepr(r.Source), ref, r.Source)
	}

	title := r.Title
	if title == "" {
		title = r.Source
	}

	reviewers := append([]string{}, r.Reviewers...)
	if len(r.Tags) > 0 {
		tagged, err := e.reviewersForTags(r.Tags)
		if err != nil {
			return create.PRPlan{}, err
		}
		reviewers = append(reviewers, tagged...)
	}
	groups, err := reviewerGroupsOf(ctx, c, ref)
	if err != nil {
		return create.PRPlan{}, err
	}
	members, err := groupMembers(groups, ref, r.Groups)
	if err != nil {
		return create.PRPlan{}, err
	}
	reviewers = append(reviewers, members...)
	if len(reviewers) == 0 && !r.NoDefaultReviewers {
		if dr, ok := c.(forge.DefaultReviewersReader); ok {
			if reviewers, err = dr.DefaultReviewers(ctx, ref, fromRef, toRef); err != nil {
				return create.PRPlan{}, err
			}
		}
	}

	me, err := c.Me(ctx)
	if err != nil {
		return create.PRPlan{}, err
	}
	reviewers = dedupeExcept(reviewers, me.Name)

	note := ""
	if len(groups) > 0 && len(r.Groups) == 0 && len(r.Reviewers) == 0 && len(r.Tags) == 0 {
		byName := make([]forge.ReviewerGroup, len(groups))
		copy(byName, groups)
		sort.Slice(byName, func(i, j int) bool { return byName[i].Name < byName[j].Name })
		parts := make([]string, 0, len(byName))
		for _, g := range byName {
			parts = append(parts, fmt.Sprintf("%s (%d)", g.Name, len(g.Members)))
		}
		note = fmt.Sprintf("\n    note: this repo also defines reviewer group(s) %s."+
			"\n          Bitbucket may not apply them to API-created PRs; add one with"+
			"\n          --reviewer-group <name> if the created PR looks short-handed.",
			strings.Join(parts, ", "))
	}

	kind := "a pull request"
	if r.Draft {
		kind = "a DRAFT pull request"
	}
	summary := fmt.Sprintf("  CREATE %s in %s?\n    %s -> %s\n    title: %s\n"+
		"    reviewers: %s%s", kind, ref, r.Source, toBranch, title,
		joinOrNone(reviewers), note)

	return create.PRPlan{
		Intent: forge.CreateIntent{
			Title:       title,
			Description: r.Body,
			Source:      fromRef,
			Target:      toRef,
			Reviewers:   reviewers,
			Draft:       r.Draft,
		},
		Summary: summary,
	}, nil
}

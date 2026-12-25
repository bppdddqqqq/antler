package githubv3

import (
	"context"
	"net/url"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

var (
	_ forge.HeadGuard     = (*Adapter)(nil)
	_ forge.VerdictReader = (*Adapter)(nil)
)

// headIs refuses when the pull request's head is not the commit asked for.
func (a *Adapter) headIs(ctx context.Context, repo forge.RepoRef, id, head string) error {
	now, err := a.headSHA(ctx, repo, id)
	if err != nil {
		return err
	}
	if now != head {
		return forge.ErrHeadMoved
	}
	return nil
}

// MergeAt sends the head as `sha`, which GitHub answers 409 to when a push
// arrived in between, so the check holds on the server too.
func (a *Adapter) MergeAt(ctx context.Context, repo forge.RepoRef, id, head, message string) error {
	if err := a.headIs(ctx, repo, id, head); err != nil {
		return err
	}
	method, _, err := a.ChooseMergeMethod(ctx, repo, "")
	if err != nil {
		return err
	}
	err = a.merge(ctx, repo, id, message, method, head)
	if transport.StatusOf(err) == 409 {
		return forge.ErrHeadMoved
	}
	return err
}

// ReviewAt pins the review to head: one that a push overtook is recorded on
// the commit that was read, never on the newer one.
func (a *Adapter) ReviewAt(ctx context.Context, repo forge.RepoRef, id, head, status, message string) (*forge.Reviewer, error) {
	if err := a.headIs(ctx, repo, id, head); err != nil {
		return nil, err
	}
	return a.review(ctx, repo, id, status, head, message)
}

// reviewPages bounds the walk over a pull request's reviews, a hundred each.
const reviewPages = 10

// Verdicts reads the reviews. A person's latest verdict stands: a review that
// only comments changes nothing, a dismissed one withdraws it, and being asked
// again -- which puts them back among the requested -- is waiting once more.
func (a *Adapter) Verdicts(ctx context.Context, repo forge.RepoRef, pr *forge.PullRequest) ([]forge.Reviewer, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	type review struct {
		User   *wireUser `json:"user"`
		State  string    `json:"state"`
		Commit string    `json:"commit_id"`
	}
	out := make([]forge.Reviewer, 0, len(pr.Reviewers))
	place := map[string]int{}
	for _, r := range pr.Reviewers {
		r.Status = "unapproved"
		place[r.User.Name] = len(out)
		out = append(out, r)
	}
	asked := len(out)
	for page := 1; page <= reviewPages; page++ {
		var batch []review
		q := url.Values{"per_page": {strconv.Itoa(ghMaxPerPage)}, "page": {strconv.Itoa(page)}}
		path := base + "/pulls/" + strconv.FormatInt(pr.ID, 10) + "/reviews"
		if _, _, err := a.c.JSONRaw(ctx, path, q, &batch); err != nil {
			return nil, a.notFound(repo, err)
		}
		for _, r := range batch {
			status := map[string]string{"APPROVED": "approved", "CHANGES_REQUESTED": "needs-work", "DISMISSED": "unapproved"}[r.State]
			if status == "" || r.User == nil {
				continue
			}
			i, known := place[r.User.Login]
			if known && i < asked {
				continue
			}
			if !known {
				i = len(out)
				place[r.User.Login] = i
				out = append(out, forge.Reviewer{User: r.User.toUser(a.source)})
			}
			out[i].Status, out[i].Approved, out[i].LastReviewedCommit = status, status == "approved", r.Commit
		}
		if len(batch) < ghMaxPerPage {
			break
		}
	}
	return out, nil
}

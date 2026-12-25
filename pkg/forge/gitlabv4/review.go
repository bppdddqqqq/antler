package gitlabv4

import (
	"context"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

var (
	_ forge.HeadGuard     = (*Adapter)(nil)
	_ forge.VerdictReader = (*Adapter)(nil)
)

// headIs refuses when the merge request's head is not the commit asked for.
func (a *Adapter) headIs(ctx context.Context, repo forge.RepoRef, id, head string) error {
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo)+"/merge_requests/"+id, nil, &d); err != nil {
		return err
	}
	if str(d["sha"]) != head {
		return forge.ErrHeadMoved
	}
	return nil
}

// moved is a 409 to a request carrying `sha`, which GitLab documents as the
// head not matching. Its answers have not been measured on a live server.
func moved(err error) error {
	if transport.StatusOf(err) == 409 {
		return forge.ErrHeadMoved
	}
	return err
}

func (a *Adapter) MergeAt(ctx context.Context, repo forge.RepoRef, id, head, message string) error {
	if err := a.headIs(ctx, repo, id, head); err != nil {
		return err
	}
	return moved(a.merge(ctx, repo, id, message, "", head))
}

func (a *Adapter) ReviewAt(ctx context.Context, repo forge.RepoRef, id, head, status, _ string) (*forge.Reviewer, error) {
	if err := a.headIs(ctx, repo, id, head); err != nil {
		return nil, err
	}
	r, err := a.review(ctx, repo, id, status, head)
	return r, moved(err)
}

func (a *Adapter) Verdicts(ctx context.Context, repo forge.RepoRef, pr *forge.PullRequest) ([]forge.Reviewer, error) {
	var d map[string]any
	if _, _, err := a.c.JSONRaw(ctx, a.base(repo)+"/merge_requests/"+strconv.FormatInt(pr.ID, 10)+"/approvals", nil, &d); err != nil {
		return nil, err
	}
	out := append([]forge.Reviewer{}, pr.Reviewers...)
	for _, raw := range sliceOf(d["approved_by"]) {
		u := a.decodeUser(mapOf(mapOf(raw)["user"]))
		i := 0
		for i < len(out) && out[i].User.Name != u.Name {
			i++
		}
		if i == len(out) {
			out = append(out, forge.Reviewer{User: u})
		}
		out[i].Approved, out[i].Status = true, "approved"
	}
	return out, nil
}

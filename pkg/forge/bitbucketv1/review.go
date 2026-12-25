package bitbucketv1

import (
	"context"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

var _ forge.HeadGuard = (*Adapter)(nil)

// MergeAt compares the head in the same read the merge takes its version from,
// so a change the version covers is refused by the server as well.
func (a *Adapter) MergeAt(ctx context.Context, repo forge.RepoRef, id, head, message string) error {
	return a.merge(ctx, repo, id, message, head)
}

// ReviewAt compares and then reviews: the participants endpoint takes no
// version, so a push between the two requests is not seen.
func (a *Adapter) ReviewAt(ctx context.Context, repo forge.RepoRef, id, head, status, _ string) (*forge.Reviewer, error) {
	base, err := a.base(repo)
	if err != nil {
		return nil, err
	}
	d, err := a.rawPR(ctx, base, id)
	if err != nil {
		return nil, err
	}
	if headOf(d) != head {
		return nil, forge.ErrHeadMoved
	}
	return a.Review(ctx, repo, id, status)
}

// headOf is a raw pull request's source commit.
func headOf(d map[string]any) string {
	from, _ := d["fromRef"].(map[string]any)
	return str(from["latestCommit"])
}

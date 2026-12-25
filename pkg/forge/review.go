package forge

import (
	"context"
	"errors"
)

// ErrHeadMoved is a merge or a verdict refused because the pull request has
// commits newer than the one it was asked for.
var ErrHeadMoved = errors.New("the pull request has new commits since it was read; look at them first")

// HeadGuard ties a merge and a verdict to the commit the person was looking
// at. A client that shows a pull request and acts on it later -- a screen left
// open over lunch -- would otherwise merge what nobody read.
//
// Optional, and asked for by type assertion. Each method refuses with
// ErrHeadMoved, before sending when the read already shows a newer head.
type HeadGuard interface {
	// MergeAt is Merge, for head only.
	MergeAt(ctx context.Context, repo RepoRef, id, head, message string) error
	// ReviewAt is Review, for head only. message goes with the verdict on a
	// host that keeps one, which is GitHub: it takes no request for changes
	// without. The others leave it out.
	ReviewAt(ctx context.Context, repo RepoRef, id, head, status, message string) (*Reviewer, error)
}

// VerdictReader is a host whose pull request does not carry who approved it,
// and which answers that at the price of a request more. Bitbucket's does, so
// its adapter has none.
type VerdictReader interface {
	// Verdicts is pr's reviewers, each with a Status, and anyone else who
	// gave a verdict.
	Verdicts(ctx context.Context, repo RepoRef, pr *PullRequest) ([]Reviewer, error)
}

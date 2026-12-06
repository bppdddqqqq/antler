package tui

import (
	"strings"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// prFilter turns a code section into the filter its adapter reads.
//
// It is a pure function of the section, and that is D6 carried through to its
// end: none of the three "who" fields needs a login resolved first. code.mine
// becomes AuthorMine and code.reviewerMine becomes ReviewerMine, each a bool an
// adapter answers in its own server's terms or refuses by name. It used to take
// a `me` argument for code.mine alone, a login the caller had to resolve
// through Bitbucket's X-AUSERNAME header -- which is why the shipped "Mine" tab
// would have answered wrongly on a GitLab or GitHub source rather than refusing
// (#131, and #122's gate on it).
//
// The state is what `antler pr list --state` would be handed for it: lower-cased,
// as runPRs does before it asks anything, and "open" when the section states
// none, which is that flag's own default. An unstated state sent as "" instead
// is refused by Bitbucket's state table and read as open by GitHub's, so the
// same section would fail on one host and answer on another -- the dashboard
// mirrors the command so that it answers the way the command does.
//
// The repositories a section covers are NOT here: PRs takes one repository per
// call, so which repositories to walk is the dashboard's loop rather than a
// field of one filter.
func prFilter(s config.Section) forge.PRFilter {
	state := strings.ToLower(s.Code.State)
	if state == "" {
		state = "open"
	}
	return forge.PRFilter{
		State:        state,
		Limit:        s.Limit,
		AuthorMine:   s.Code.Mine,
		Reviewer:     s.Code.Reviewer,
		ReviewerMine: s.Code.ReviewerMine,
	}
}

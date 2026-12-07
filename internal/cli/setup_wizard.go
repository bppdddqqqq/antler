package cli

import (
	"context"
	"errors"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// errSetupNeedsATerminal is the wizard's door (D1, Review Focus 1). It is
// said before any question, so a pipe or an agent sees no prompt it could be
// tempted to answer, and it names the commands that do each step with no
// terminal: an agent runs those, the person types the token.
var errSetupNeedsATerminal = errors.New("antler setup asks questions, so it needs a terminal: stdin is not one.\n" +
	"  every step is also a command: antler setup detect, antler setup add, antler setup edit, antler setup remove, " +
	"antler setup default, and antler auth add for the token")

// runSetup is bare `antler setup`: the first run when no organisation is
// installed anywhere antler reads, the menu otherwise.
//
// Refused without a terminal, as `antler tui` is: a wizard waits for answers
// that never come, and the caller left waiting could be an agent whose next
// step is a write.
func runSetup(env *Env, spec Spec, flags flagLookup, args []string) error {
	if !env.StdinIsTTY {
		return errSetupNeedsATerminal
	}
	ctx := context.Background()
	found, err := config.DiscoverAll()
	if err != nil {
		return err
	}
	if !anyOrganisation(found) {
		return env.firstRun(ctx)
	}
	return env.menu(ctx)
}

// firstRun is the guided connection (D3 as amended): no menu, since there
// is nothing installed to choose among.
func (e *Env) firstRun(ctx context.Context) error {
	return e.addFlow(ctx, nil)
}

// setupProductsQuestion is the first question (A1): what the person uses,
// which decides the workspace's roles the way examples/profiles fills them.
const setupProductsQuestion = "What do you use? Type the numbers, separated by spaces."

func setupProductOptions() []string {
	return []string{
		"Jira", "Confluence", "GitHub (github.com)", "GitLab (gitlab.com)",
		"GitLab on your company's own server", "Bitbucket (your company's own server)",
	}
}

// setupBuildsQuestion is C1's, straight after the products: what fills the
// workspace's ci role, in the words of somebody who has never heard of one.
const setupBuildsQuestion = "What runs your builds?"

// setupBuildsOptions are its choices. GitHub Actions runs only beside GitHub,
// so it is offered only then, and no answer can be a pair Roles refuses; it
// carries its support tier as the README's table does (C8).
func setupBuildsOptions(github bool) []string {
	if github {
		return []string{"Jenkins", "GitHub Actions (experimental)"}
	}
	return []string{"Jenkins"}
}

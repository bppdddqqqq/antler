package cli

import (
	"context"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// checksStubCode is a code host that reads a commit's checks, recording which
// commit it was asked about.
type checksStubCode struct {
	tuiStubCode
	asked *[]string
}

func (c checksStubCode) CommitChecks(_ context.Context, _ forge.RepoRef, commit string) ([]forge.Check, error) {
	*c.asked = append(*c.asked, commit)
	return []forge.Check{{Key: "build", Name: "build", State: forge.CheckSuccess}}, nil
}

// G-P4: the TUI's pull request overview reads its checks through the one
// reading `antler pr checks` makes (readPRChecks), handed over as
// Options.PRChecks rather than rewritten in internal/tui: the head commit's
// checks on a host that reads those, and the CLI's own refusal, by the
// source's name, on a host that reads none.
func TestTheTUIReadsChecksAsAntlerPRChecksDoes(t *testing.T) {
	pr := &forge.PullRequest{ID: 823, Source: forge.Ref{Display: "feature/x", Commit: "abc1234"}}
	repo := forge.ParseRepoRef("PROJ/repo-one")

	w := newTUIWiring(t, hideDerivedBlock)
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	if w.opts.PRChecks == nil {
		t.Fatal("the program was handed no checks reader")
	}
	_, err := w.opts.PRChecks(context.Background(), repo, pr)
	if err == nil || !strings.Contains(err.Error(), "reports no commit checks antler can read") ||
		!strings.Contains(err.Error(), "bitbucket") {
		t.Fatalf("a host reading no checks answered %v, want antler pr checks' own refusal", err)
	}

	var asked []string
	w = newTUIWiring(t, hideDerivedBlock)
	code := checksStubCode{tuiStubCode: tuiStubCode{caps: forge.Capabilities{Features: []string{forge.FeatureAuthorMine}}}, asked: &asked}
	w.env.tuiAdapters = func(string) (forge.Code, tracker.Issues, wiki.Wiki, error) {
		return code, tuiStubIssues{caps: tracker.Capabilities{Language: tracker.LanguageJQL}}, nil, nil
	}
	if err := w.run(t); err != nil {
		t.Fatal(err)
	}
	checks, err := w.opts.PRChecks(context.Background(), repo, pr)
	if err != nil || len(checks) != 1 || len(asked) != 1 || asked[0] != "abc1234" {
		t.Fatalf("checks %v, err %v, commits asked %v: want the head commit's", checks, err, asked)
	}
}

package cli

import (
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// tuiFlags binds `antler tui`'s own declared flags, so the body reads them with
// the kinds a real invocation gives them rather than ones a test chose.
func tuiFlags(t *testing.T, set map[string]string) flagLookup {
	t.Helper()
	cmd := &cobra.Command{Use: "tui"}
	tuiRegistration().spec.bind(cmd)
	for name, v := range set {
		if err := cmd.Flags().Set(name, v); err != nil {
			t.Fatal(err)
		}
	}
	return flagLookup{fs: cmd.Flags()}
}

func (w *tuiWiring) runWith(t *testing.T, set map[string]string) error {
	t.Helper()
	return runTUI(w.env, Spec{Name: "tui"}, tuiFlags(t, set), nil)
}

func TestTUIIssueFlagOpensThatIssue(t *testing.T) {
	w := newTUIWiring(t, "")
	if err := w.runWith(t, map[string]string{"issue": "PROJ-7"}); err != nil {
		t.Fatal(err)
	}
	if w.opts.Open != (tui.Open{Issue: "PROJ-7"}) {
		t.Fatalf("Open = %+v, want the issue", w.opts.Open)
	}
}

// With no --repo the pull request is looked for where `antler pr` would look: the
// configured project's first repository.
func TestTUIPRFlagDefaultsToTheConfiguredRepository(t *testing.T) {
	w := newTUIWiring(t, "")
	if err := w.runWith(t, map[string]string{"pr": "12"}); err != nil {
		t.Fatal(err)
	}
	want := tui.Open{PR: "12", Repo: forge.ParseRepoRef("PROJ/repo-one")}
	if w.opts.Open != want {
		t.Fatalf("Open = %+v, want %+v", w.opts.Open, want)
	}
}

// --repo resolves as `antler pr --repo` does -- a slug joins the configured
// project, a path is taken whole -- and qualifies the pull request ALONE. Read
// as every other command reads it, it would also narrow the dashboard and the
// menus to that one repository, and Esc would land on a screen the person
// never sees without the flag.
func TestTUIRepoFlagQualifiesThePullRequestAndNothingElse(t *testing.T) {
	for _, tc := range []struct{ repo, want string }{
		{"repo-two", "PROJ/repo-two"},
		{"OTHER/repo-three", "OTHER/repo-three"},
	} {
		w := newTUIWiring(t, "")
		if err := w.runWith(t, map[string]string{"pr": "12", "repo": tc.repo}); err != nil {
			t.Fatal(err)
		}
		if got := w.opts.Open.Repo; got != forge.ParseRepoRef(tc.want) {
			t.Errorf("--repo %s: the pull request's repository is %v, want %s", tc.repo, got, tc.want)
		}
		if got := w.opts.Repo; got != forge.ParseRepoRef("PROJ/repo-one") {
			t.Errorf("--repo %s moved the browser's own repository to %v", tc.repo, got)
		}
		if len(w.opts.Repos) != 1 || w.opts.Repos[0] != forge.ParseRepoRef("PROJ/repo-one") {
			t.Errorf("--repo %s changed the configured repositories to %v", tc.repo, w.opts.Repos)
		}
	}
}

func TestTUIRepoFlagWithoutPRIsRefused(t *testing.T) {
	w := newTUIWiring(t, "")
	err := w.runWith(t, map[string]string{"repo": "repo-two"})
	if err == nil || !strings.Contains(err.Error(), "--pr") {
		t.Fatalf("--repo alone must be refused by naming --pr; got %v", err)
	}
	if w.ran {
		t.Fatal("the program started on a refused flag")
	}
}

// A role nothing fills is refused before the program starts, rather than
// opened as a screen that can only fail.
func TestTUIOpenOnAnUnfilledRoleIsRefusedByName(t *testing.T) {
	for _, tc := range []struct {
		flag string
		set  map[string]string
	}{
		{"--issue", map[string]string{"issue": "PROJ-7"}},
		{"--pr", map[string]string{"pr": "12"}},
	} {
		w := newTUIWiring(t, "")
		w.env.tuiAdapters = func(string) (forge.Code, tracker.Issues, wiki.Wiki, error) {
			return nil, nil, nil, nil
		}
		err := w.runWith(t, tc.set)
		if err == nil || !strings.Contains(err.Error(), tc.flag) || !strings.Contains(err.Error(), "fills no") {
			t.Errorf("%s with no adapter: got %v, want a refusal naming the flag", tc.flag, err)
		}
		if w.ran {
			t.Errorf("%s: the program started anyway", tc.flag)
		}
	}
}

func TestTUIIssueAndPRAreMutuallyExclusive(t *testing.T) {
	_, errb, code := runAntler(t, "tui", "--issue", "PROJ-7", "--pr", "12")
	if code != 2 || !strings.Contains(errb, "not allowed with") {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
}

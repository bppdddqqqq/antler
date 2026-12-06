package cli

import (
	"net/http"
	"strings"
	"testing"
)

// A dry run of pr decline or pr reopen sends nothing, so it has no outcome to
// report. On GitHub it reported one anyway: SetState handed back the state it
// was asked for, and the command printed "PR #5 is now DECLINED" under
// "[dry-run] nothing was sent." -- and under --json emitted {"state":
// "declined"}, which an agent reads as done. Graded on both outputs, for both
// verbs, because the text line and the document are two readers of one value.
func TestADryRunDeclineOrReopenOnGitHubReportsNoOutcome(t *testing.T) {
	for _, c := range []struct {
		action, state string
	}{
		{"decline", "open"},
		{"reopen", "closed"},
	} {
		for _, asJSON := range []bool{false, true} {
			name := c.action
			if asJSON {
				name += " --json"
			}
			t.Run(name, func(t *testing.T) {
				h := newCodeWriteHarness(t, "github", "acme/widgets", map[string]http.HandlerFunc{
					"GET /repos/acme/widgets/pulls/5": serve([]byte(`{"number": 5, "title": "T", "state": "` + c.state + `",
					  "head": {"ref": "feature/x"}, "base": {"ref": "trunk"}, "user": {"login": "author-dev"}}`)),
				})
				args := []string{"5", "--dry-run"}
				if asJSON {
					args = append(args, "--json")
				}
				verb := strings.ToUpper(c.action)
				if err := h.run(t, prStateChangeRegistration(c.action, verb, ""), c.action, args...); err != nil {
					t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
				}
				if n := h.count("PATCH"); n != 0 {
					t.Fatalf("--dry-run sent %d PATCHes", n)
				}
				all := h.stdout.String() + h.stderr.String()
				if !strings.Contains(all, "[dry-run] nothing was sent.") {
					t.Fatalf("the dry run did not say it sent nothing:\n%s", all)
				}
				if strings.Contains(all, "is now") {
					t.Errorf("a dry run reported an outcome:\n%s", all)
				}
				if asJSON {
					assertOneDocument(t, h.stdout.String(), false)
					if strings.Contains(h.stdout.String(), `"state"`) {
						t.Errorf("--json under --dry-run emitted a state:\n%s", h.stdout.String())
					}
				}
			})
		}
	}
}

package cli

import (
	"net/http"
	"strings"
	"testing"
)

func issueWithPeople(reporter, creator string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body := `{"key":"PROJ-100","fields":{"summary":"s","issuetype":{"name":"Bug"},` +
			`"status":{"name":"Open"},"reporter":{"name":"r","displayName":"` + reporter + `"}`
		if creator != "" {
			body += `,"creator":{"name":"c","displayName":"` + creator + `"}`
		}
		_, _ = w.Write([]byte(body + `}}`))
	}
}

// #215: who filed the issue is said when it is not the reporter -- and only
// then, since it usually is.
func TestIssueSaysTheCreatorOnlyWhenItIsNotTheReporter(t *testing.T) {
	h := newIssueModelHarness(t, issueWithPeople("Reporter One", "Creator Two"))
	out := h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100")
	if !strings.Contains(out, "reporter=Reporter One  creator=Creator Two") {
		t.Fatalf("the creator is not said beside the reporter:\n%s", out)
	}
	for _, same := range []string{"Reporter One", ""} {
		h := newIssueModelHarness(t, issueWithPeople("Reporter One", same))
		if out := h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100"); strings.Contains(out, "creator=") {
			t.Fatalf("creator %q was said though it adds nothing:\n%s", same, out)
		}
	}
}

package cli

import (
	"net/http"
	"strings"
	"testing"
)

func allFieldsServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"key":"PROJ-100","fields":{"summary":"s",
		"customfield_10804":"Example Product","customfield_10500":null},
		"names":{"customfield_10804":"Product"}}`))
}

// #216: which custom fields an issue uses, by name and by the id --field takes.
func TestIssueAllFieldsListsEverySetCustomFieldByNameAndID(t *testing.T) {
	h := newIssueModelHarness(t, allFieldsServer)
	out := h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100", "--all-fields")
	for _, want := range []string{"PROJ-100: 1 custom field(s) with a value", "Product  (customfield_10804)", "Example Product"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "customfield_10500") {
		t.Fatalf("an empty field was listed:\n%s", out)
	}
}

// `issue --help` names `--all-fields --json-raw` as the raw read that carries
// every field, so it has to be: the issue asked for with fields=*all, and the
// server's answer whole -- an empty custom field and the names map included.
func TestIssueAllFieldsJSONRawIsEveryField(t *testing.T) {
	var asked string
	h := newIssueModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query().Get("fields")
		allFieldsServer(w, r)
	})
	out := h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100", "--all-fields", "--json-raw")
	if asked != "*all" {
		t.Errorf("asked for fields=%q, want *all", asked)
	}
	for _, want := range []string{`"customfield_10500": null`, `"names"`, `"customfield_10804": "Example Product"`} {
		if !strings.Contains(out, want) {
			t.Errorf("--json-raw lacks %s:\n%s", want, out)
		}
	}
}

func TestIssueAllFieldsIsRefusedByNameWhereThereAreNoCustomFields(t *testing.T) {
	h := newListHarness(t, "gitlab", []string{"acme/widgets"}, gitlabListReply)
	err := h.run(t, issueRegistration(h.env.Cfg), "issue", "acme/widgets#1", "--all-fields")
	if err == nil || !strings.Contains(err.Error(), "no custom fields") {
		t.Fatalf("err = %v", err)
	}
}

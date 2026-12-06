package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/write"
)

type coerceCase struct {
	Field map[string]any `json:"field"`
	Raw   string         `json:"raw"`
	JSON  string         `json:"json"`
	Error string         `json:"error"`
}

// Every branch of _coerce, against what the Python implementation actually returned for the same
// field and the same string. A --field value that comes out the wrong shape is
// not rejected by Jira with a useful message -- it is rejected with a 400 whose
// body names an internal field id, or accepted and stored as something else.
func TestCoerceMatchesThePythonTable(t *testing.T) {
	raw, err := os.ReadFile("../../tests/fixtures/jira/coerce-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []coerceCase
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 20 {
		t.Fatalf("only %d cases in the table", len(cases))
	}
	for _, c := range cases {
		got, err := coerce(c.Field, c.Raw)
		label := str(c.Field["fieldId"]) + "=" + c.Raw
		if c.Error != "" {
			if err == nil {
				t.Errorf("%s: no error, want %q", label, c.Error)
				continue
			}
			// The table holds die()'s whole line, "antler: " and all.
			want := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(c.Error), "antler:"))
			if err.Error() != want {
				t.Errorf("%s:\n got %q\nwant %q", label, err, want)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", label, err)
			continue
		}
		if s := write.PyJSON(got); s != c.JSON {
			t.Errorf("%s: got %s, want %s", label, s, c.JSON)
		}
	}
}

// The map underneath fieldMeta sorts and the server's order is what
// reportMissing prints -- including which field the closing hint names. Two
// required fields missing is the case that tells them apart.
func TestReportMissingKeepsTheServersFieldOrder(t *testing.T) {
	meta, err := fieldMetaFromFieldsObject(json.RawMessage(`{
		"summary":     {"name": "Summary",   "required": true},
		"customfield_10007": {"name": "Sample Criteria", "required": true},
		"assignee":    {"name": "Assignee",  "required": false},
		"components":  {"name": "Component/s", "required": true,
		                "allowedValues": [{"name": "ui"}, {"name": "api"}]}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	env := &Env{Stdout: &out}
	if err := reportMissing(env, meta, newOrdered().set("assignee", "x"), "create PROJ/Defect"); err == nil {
		t.Fatal("three required fields are missing and it did not refuse")
	}
	got := out.String()
	lines := []string{}
	for _, l := range strings.Split(got, "\n") {
		if strings.HasPrefix(l, "  ") && strings.TrimSpace(l) != "" &&
			!strings.HasPrefix(strings.TrimSpace(l), "supply") {
			lines = append(lines, strings.Fields(l)[0])
		}
	}
	want := []string{"summary", "customfield_10007", "components"}
	if len(lines) != len(want) {
		t.Fatalf("printed %v, want %v\n%s", lines, want, got)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("printed %v, want %v\n%s", lines, want, got)
		}
	}
	// The hint names the first missing field, which is only stable if the
	// order is.
	if !strings.Contains(got, "--field summary=<value>") {
		t.Fatalf("the hint must name the first missing field:\n%s", got)
	}
	// An allowedValues list rides along on the field that has one.
	if !strings.Contains(got, "allowed: ui, api") {
		t.Fatalf("the allowed values must be listed:\n%s", got)
	}
}

// A field that is not on the screen is refused by name, with the real ids
// sorted -- which is what tells someone they used a field id from another
// project.
func TestApplyFieldsRefusesAFieldThatIsNotOnTheScreen(t *testing.T) {
	meta := fieldMetaFromValues([]any{
		map[string]any{"fieldId": "summary"},
		map[string]any{"fieldId": "customfield_10007"},
		map[string]any{"fieldId": "assignee"},
	})
	err := applyFields(meta, []string{"customfield_99=x"}, newOrdered(), "the edit screen for X-1")
	if err == nil {
		t.Fatal("no error")
	}
	want := "field 'customfield_99' is not available on the edit screen for X-1.\n" +
		"  Available: assignee, customfield_10007, summary"
	if err.Error() != want {
		t.Fatalf("got %q, want %q", err, want)
	}
}

func TestApplyFieldsNeedsAnEqualsSign(t *testing.T) {
	err := applyFields(newFieldMeta(), []string{"summary"}, newOrdered(), "x")
	if err == nil || err.Error() != "--field expects <fieldId>=<value>, got 'summary'" {
		t.Fatalf("got %v", err)
	}
}

// --field entries land in the payload in the order they were given, after
// whatever the command put there first. json.dumps prints a dict in insertion
// order and the dry-run body line is diffed.
func TestApplyFieldsKeepsTheOrderTheyWereGivenIn(t *testing.T) {
	meta := fieldMetaFromValues([]any{
		map[string]any{"fieldId": "customfield_1"},
		map[string]any{"fieldId": "customfield_2"},
	})
	payload := newOrdered().set("summary", "s")
	if err := applyFields(meta, []string{"customfield_2=b", "customfield_1=a"}, payload, "x"); err != nil {
		t.Fatal(err)
	}
	want := `{"summary": "s", "customfield_2": "b", "customfield_1": "a"}`
	if got := write.PyJSON(payload); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// #213, #266: a write takes a field by its NAME, as a read always has --
// resolved against this screen's own names, case aside.
func TestApplyFieldsTakesAFieldByItsScreenName(t *testing.T) {
	meta := fieldMetaFromValues([]any{
		map[string]any{"fieldId": "summary", "name": "Summary", "schema": map[string]any{"type": "string"}},
		map[string]any{"fieldId": "customfield_10008", "name": "Epic Link", "schema": map[string]any{"type": "string"}},
	})
	payload := newOrdered()
	if err := applyFields(meta, []string{"epic link=PROJ-1"}, payload, "the create screen"); err != nil {
		t.Fatal(err)
	}
	if !payload.has("customfield_10008") || payload.has("epic link") {
		t.Fatalf("payload = %v; the name must land under its id", payload.Object)
	}
}

func TestApplyFieldsRefusesANameTwoFieldsShare(t *testing.T) {
	meta := fieldMetaFromValues([]any{
		map[string]any{"fieldId": "customfield_1", "name": "Team"},
		map[string]any{"fieldId": "customfield_2", "name": "team"},
	})
	err := applyFields(meta, []string{"Team=x"}, newOrdered(), "the create screen")
	if err == nil || !strings.Contains(err.Error(), "names 2 fields") ||
		!strings.Contains(err.Error(), "Team (customfield_1)") || !strings.Contains(err.Error(), "--field customfield_1=") {
		t.Fatalf("err = %v", err)
	}
}

// The refusal names what a person can read, beside what --field takes.
func TestApplyFieldsListsNamesBesideIDsWhenItRefuses(t *testing.T) {
	meta := fieldMetaFromValues([]any{
		map[string]any{"fieldId": "summary", "name": "Summary"},
		map[string]any{"fieldId": "customfield_10804", "name": "Product"},
	})
	err := applyFields(meta, []string{"Prodcut=x"}, newOrdered(), "the create screen")
	if err == nil || !strings.Contains(err.Error(), "Available: Product (customfield_10804), summary") {
		t.Fatalf("err = %v", err)
	}
}

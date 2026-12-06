package cli

// --json emits the model and --json-raw emits the server's payload. Nothing
// else asserts this now that `issue json` and `mine json` are retired from
// dev/parity-cases.json (task 12's brief): the Python implementation answered both with the
// server's own document under --json, antler now answers with the normalised
// pkg/tracker model, and dev/parity.py cannot compare two things that
// are deliberately different on purpose. This file is what stands behind
// that divergence instead.

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// oneIssueServerPayload is a Data Center GET /rest/api/2/issue/{key}
// response, the exact shape jirav2.wireIssue decodes. --json now emits
// tracker.Issue -- a flat "summary" key at the top level, no "fields"
// wrapper -- while --json-raw still hands this same payload back, read off
// the adapter's own LastRaw() rather than reissuing the request.
//
// The description is a single unstyled line on purpose: markup.WikiToLines
// has no heading or bullet to interpret in it, so tracker.Doc.Text() gives
// back exactly this string, and a mismatch cannot be blamed on the wiki
// parser rather than on the description key itself.
const oneIssueServerPayload = `{
  "key": "PROJ-100",
  "fields": {
    "summary": "Wire the events grid to the paging API",
    "issuetype": {"name": "Story"},
    "status": {"name": "In Progress", "statusCategory": {"key": "indeterminate"}},
    "priority": {"name": "Major"},
    "assignee": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid"},
    "reporter": {"name": "b.dev", "displayName": "B Dev", "emailAddress": "b@example.invalid"},
    "labels": [],
    "components": [],
    "fixVersions": [],
    "updated": "2026-09-19T10:00:00.000+0000",
    "created": "2026-09-01T10:00:00.000+0000",
    "description": "It broke, badly.",
    "attachment": [],
    "issuelinks": [],
    "subtasks": [],
    "watches": {"watchCount": 1, "isWatching": false},
    "votes": {"votes": 0, "hasVoted": false}
  }
}`

// mineSearchServerPayload is a Data Center POST /rest/api/2/search response,
// the envelope jirav2.wireSearchPage decodes: an "issues" array plus "total".
// --json now emits []tracker.Issue -- a bare array, no "issues"/"total"
// envelope -- while --json-raw still hands this same document back.
const mineSearchServerPayload = `{
  "issues": [
    {
      "key": "PROJ-100",
      "fields": {
        "summary": "Wire the events grid to the paging API",
        "status": {"name": "In Progress", "statusCategory": {"key": "indeterminate"}},
        "issuetype": {"name": "Story"},
        "assignee": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid"},
        "priority": {"name": "Major"},
        "updated": "2026-09-19T10:00:00.000+0000"
      }
    }
  ],
  "total": 1
}`

// issueModelHarness starts an httptest server and points a real Env's issues
// role directly at it -- built by hand rather than through config.Assemble
// and a profile, the way roles_tracker_test.go's envForIssuesKind builds one.
// That matters here specifically: a shipped profile's own alwaysShowFields
// (the shipped profiles/ confidential organisation entries carry
// one) would otherwise ride along into `want` in runIssue and force an
// unrelated GET /rest/api/2/field this harness has no reason to answer.
// Building the Resolution directly leaves AlwaysShowFields at its zero value
// (nil), so `antler issue` here asks for nothing beyond issueFields' own
// baseline.
type issueModelHarness struct {
	env    *Env
	stdout *bytes.Buffer
	stderr *bytes.Buffer
}

func newIssueModelHarness(t *testing.T, handler http.HandlerFunc) *issueModelHarness {
	t.Helper()
	h := &issueModelHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	// runIssue's own markSeen call is a no-op whenever Env.IsTTY is false
	// (rail: the isatty gate documented on (*Env).markSeen, internal/cli/refs.go),
	// and it defaults to false here -- so this is belt and braces, not
	// load-bearing, but it keeps the test from ever touching a real user's
	// state file if that default is ever read differently.
	t.Setenv("ANTLER_STATE", t.TempDir())
	h.env = &Env{
		Opts:   &Options{MaxChars: 6000},
		Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		Cfg: &config.Config{
			Resolution: &config.Resolution{
				Org: "test-org",
				Roles: map[config.Role]config.Source{
					config.RoleIssues: {Name: "test-issues", Kind: "jira", Host: host, CredentialKey: "svc"},
				},
			},
		},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

// run mirrors modelHarness.run (pr_model_test.go): a throwaway root carrying
// only the persistent flags a real `antler` root binds at Env.Opts, since
// reg.build alone never registers those.
func (h *issueModelHarness) run(t *testing.T, reg registration, verb string, args ...string) string {
	t.Helper()
	root := &cobra.Command{Use: "antler", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&h.env.Opts.JSON, "json", false, "")
	root.PersistentFlags().BoolVar(&h.env.Opts.JSONRaw, "json-raw", false, "")
	root.PersistentFlags().IntVar(&h.env.Opts.MaxChars, "max-chars", 6000, "")
	sub := reg.build(h.env, reg.spec)
	root.AddCommand(sub)
	root.SetArgs(append([]string{verb}, args...))
	root.SetOut(h.stdout)
	root.SetErr(h.stderr)
	if err := root.Execute(); err != nil {
		t.Fatalf("antler %s %s: %v (stderr: %s)", verb, strings.Join(args, " "), err, h.stderr.String())
	}
	return h.stdout.String()
}

func issueServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(oneIssueServerPayload))
}

func issueHarness(t *testing.T, args ...string) string {
	t.Helper()
	h := newIssueModelHarness(t, issueServer)
	return h.run(t, issueRegistration(h.env.Cfg), "issue", append([]string{"PROJ-100"}, args...)...)
}

func mineServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(mineSearchServerPayload))
}

func mineHarness(t *testing.T, args ...string) string {
	t.Helper()
	h := newIssueModelHarness(t, mineServer)
	return h.run(t, mineRegistration(), "mine", args...)
}

// sameJSONValue decodes both sides and compares the resulting values rather
// than the raw bytes: render.EmitRaw re-pretty-prints whatever LastRaw()
// held (internal/render/ordered.go's OrderedJSON, 2-space indent, original
// key order) rather than echoing it byte for byte, so a literal string
// comparison against the server's own (differently-indented) payload would
// fail even when --json-raw is doing exactly what it promises: handing back
// the same document the server sent, "the output as it was" per CLAUDE.md's
// own wording for --json-raw, not one endpoint's bytes reproduced letter for
// letter.
func sameJSONValue(t *testing.T, got, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal([]byte(got), &g); err != nil {
		t.Fatalf("--json-raw output does not parse as JSON: %v\noutput: %s", err, got)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("test payload does not parse as JSON: %v", err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("--json-raw value differs from the server's own payload:\ngot:  %s\nwant: %s", got, want)
	}
}

// TestIssueJSONEmitsTheModelAndJSONRawEmitsTheServerPayload is task 12's
// Go-side replacement for the retired `issue json` parity case: with
// the Python implementation answering the server's own document under --json and antler
// answering the normalised model, dev/parity.py has nothing left to compare,
// so this is what grades the contract from here on.
func TestIssueJSONEmitsTheModelAndJSONRawEmitsTheServerPayload(t *testing.T) {
	t.Run("--json gives the model's keys, including the flattened description", func(t *testing.T) {
		out := issueHarness(t, "--json")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("--json output does not parse as JSON: %v\noutput: %s", err, out)
		}
		if _, ok := d["summary"]; !ok {
			t.Errorf("model JSON is missing \"summary\" at the top level; got keys %v", keysOf(d))
		}
		if _, ok := d["fields"]; ok {
			t.Error("model JSON should not carry the server's own \"fields\" wrapper")
		}
		// Task 7 added tracker.Doc.MarshalJSON so Issue.Description flattens
		// to its rendered text, but the reviewer who checked that change
		// found its own pinning test (TestDocMarshalsToItsFlattenedTextNotItsRows,
		// pkg/tracker/tracker_test.go) does not actually bind against
		// the regression it exists to catch: that test marshals a local
		// `holder` type with its OWN "description" tag, so reverting
		// Issue.Description's real struct tag back to `json:"-"` leaves it
		// green -- encoding/json drops a `json:"-"` field before
		// MarshalJSON is ever consulted, and nothing in that test ever
		// touches the real tracker.Issue type. This assertion is the fix:
		// it reads the RENDERED `antler issue --json` output -- the real
		// tracker.Issue, marshalled through runIssue exactly as a caller
		// would see it -- and requires a "description" key holding the
		// flattened text, so a reverted tag fails here instead of nowhere.
		desc, ok := d["description"]
		if !ok {
			t.Fatalf("model JSON is missing \"description\" entirely (reverting Issue.Description's "+
				"struct tag to json:\"-\" reproduces exactly this); got keys %v", keysOf(d))
		}
		if desc != "It broke, badly." {
			t.Errorf("description = %v, want the flattened text %q", desc, "It broke, badly.")
		}
	})

	// The text rendering has always printed url=; the model did not carry it,
	// so a program reading --json (an MCP client, say) had to
	// rebuild Jira's /browse/ route itself -- and get GitLab and GitHub wrong.
	t.Run("--json carries the browse url the text rendering prints", func(t *testing.T) {
		out := issueHarness(t, "--json")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("--json output does not parse as JSON: %v\noutput: %s", err, out)
		}
		u, _ := d["url"].(string)
		if !strings.HasPrefix(u, "https://") || !strings.HasSuffix(u, "/browse/PROJ-100") {
			t.Errorf("url = %q, want https://<issues host>/browse/PROJ-100", u)
		}
	})

	t.Run("--json-raw gives the server's own payload", func(t *testing.T) {
		out := issueHarness(t, "--json-raw")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("--json-raw output does not parse as JSON: %v\noutput: %s", err, out)
		}
		if _, ok := d["fields"]; !ok {
			t.Error("raw JSON should carry the server's own \"fields\" wrapper")
		}
		sameJSONValue(t, out, oneIssueServerPayload)
	})

	t.Run("plain text still renders", func(t *testing.T) {
		out := issueHarness(t)
		if !strings.Contains(out, "PROJ-100") {
			t.Errorf("text output lost the issue key:\n%s", out)
		}
		if !strings.Contains(out, "It broke, badly.") {
			t.Errorf("text output lost the description:\n%s", out)
		}
	})
}

// TestMineJSONEmitsTheModelAndJSONRawEmitsTheServerPayload is the same
// three-way contract for `mine`, task 12's second retired case. `mine`'s
// --json is a bare array ([]tracker.Issue) rather than issue's single
// object, so the model-side assertions are per-element rather than
// top-level, and --json-raw still carries the Python implementation's own "issues"/"total"
// search envelope.
func TestMineJSONEmitsTheModelAndJSONRawEmitsTheServerPayload(t *testing.T) {
	t.Run("--json gives a bare array of the model's keys", func(t *testing.T) {
		out := mineHarness(t, "--json")
		var arr []map[string]any
		if err := json.Unmarshal([]byte(out), &arr); err != nil {
			t.Fatalf("--json output is not a bare JSON array: %v\noutput: %s", err, out)
		}
		if len(arr) != 1 {
			t.Fatalf("model JSON has %d issue(s), want 1: %s", len(arr), out)
		}
		one := arr[0]
		if _, ok := one["summary"]; !ok {
			t.Errorf("model JSON entry is missing \"summary\"; got keys %v", keysOf(one))
		}
		if _, ok := one["fields"]; ok {
			t.Error("model JSON entry should not carry the server's own \"fields\" wrapper")
		}
	})

	t.Run("--json-raw gives the server's own search envelope", func(t *testing.T) {
		out := mineHarness(t, "--json-raw")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatalf("--json-raw output does not parse as a JSON object: %v\noutput: %s", err, out)
		}
		if _, ok := d["issues"]; !ok {
			t.Error("raw JSON should carry the server's own \"issues\" envelope key")
		}
		if _, ok := d["total"]; !ok {
			t.Error("raw JSON should carry the server's own \"total\" envelope key")
		}
		sameJSONValue(t, out, mineSearchServerPayload)
	})

	t.Run("plain text still renders", func(t *testing.T) {
		out := mineHarness(t)
		if !strings.Contains(out, "PROJ-100") {
			t.Errorf("text output lost the issue key:\n%s", out)
		}
	})
}

// idFieldServer answers for an issue whose custom fields hold objects with an
// id beside a name: an Advanced Roadmaps Team, a version picker and a
// component picker. The first is written by its id, the other two by name.
func idFieldServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/rest/api/2/field":
		_, _ = w.Write([]byte(`[{"id":"customfield_10500","name":"Team","custom":true},
			{"id":"customfield_10600","name":"Fix build","custom":true},
			{"id":"customfield_10700","name":"Area","custom":true}]`))
	case "/rest/api/2/issue/PROJ-100":
		if r.URL.Query().Get("fields") == "*all" {
			_, _ = w.Write([]byte(`{"key":"PROJ-100","fields":{"summary":"one",
				"customfield_10500":{"id":1460,"name":"Synthetic Team"},
				"customfield_10600":{"id":"10100","name":"2.0"}},
				"names":{"customfield_10500":"Team","customfield_10600":"Fix build"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"key":"PROJ-100","fields":{"summary":"one",
			"customfield_10500":{"id":1460,"name":"Synthetic Team"},
			"customfield_10600":{"id":"10100","name":"2.0"},
			"customfield_10700":[{"id":"10200","name":"Core"}]}}`))
	default:
		http.Error(w, "unexpected "+r.URL.Path, http.StatusTeapot)
	}
}

// I3: a field whose value is an object with an id beside its name reads as
// its name, in text and in --json's `extra`, as it did before c10906eb: a
// version or a component is written back by that name, and `2.0 (id 10100)`
// was refused. The id is carried beside it instead, in `extraIds`, which is
// where a Team's -- written by its id -- is read from. The text shows no id:
// the read does not know which fields are Teams (it asks for no schema).
func TestAFieldWithAnIdAndANameReadsAsItsNameWithTheIdBeside(t *testing.T) {
	// The field-name map is cached per source name, which every harness here
	// shares: a cache left by another test would answer "no field named Team".
	t.Setenv("ANTLER_CACHE", t.TempDir())
	h := newIssueModelHarness(t, idFieldServer)
	out := h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100", "--field", "Team")
	if !strings.Contains(out, "--- team ---\nSynthetic Team\n") || strings.Contains(out, "(id ") {
		t.Errorf("text is not the name alone:\n%s", out)
	}

	h = newIssueModelHarness(t, idFieldServer)
	out = h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100", "--field", "Team", "--json")
	var got struct {
		Extra    map[string]string   `json:"extra"`
		ExtraIDs map[string][]string `json:"extraIds"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got.Extra["customfield_10500"] != "Synthetic Team" {
		t.Errorf("--json extra = %v, want the name as it was", got.Extra)
	}
	if !reflect.DeepEqual(got.ExtraIDs, map[string][]string{"customfield_10500": {"1460"}}) {
		t.Errorf("--json extraIds = %v, want the Team's id beside its name", got.ExtraIDs)
	}
}

// What a version or a component picker reads back is what the write path
// takes: `--field` coerces it against the allowed values by name, so the
// name -- not the name with an id -- is the value that round-trips.
func TestAVersionOrComponentReadBackIsWhatItsWriteTakes(t *testing.T) {
	t.Setenv("ANTLER_CACHE", t.TempDir())
	h := newIssueModelHarness(t, idFieldServer)
	out := h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100",
		"--field", "Fix build", "--field", "Area", "--json")
	var got struct {
		Extra map[string]string `json:"extra"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, c := range []struct {
		id     string
		schema map[string]any
		want   string
	}{
		{"customfield_10600", map[string]any{"type": "version"}, `{"name": "2.0"}`},
		{"customfield_10700", map[string]any{"type": "array", "items": "component"}, `[{"name": "Core"}]`},
	} {
		field := map[string]any{
			"fieldId": c.id, "name": c.id, "schema": c.schema,
			"allowedValues": []any{
				map[string]any{"id": "10100", "name": "2.0"},
				map[string]any{"id": "10200", "name": "Core"},
			},
		}
		v, err := coerce(field, got.Extra[c.id])
		if err != nil {
			t.Errorf("%s read back as %q, which its write refuses: %v", c.id, got.Extra[c.id], err)
			continue
		}
		if s := write.PyJSON(v); s != c.want {
			t.Errorf("%s read back as %q writes %s, want %s", c.id, got.Extra[c.id], s, c.want)
		}
	}
}

// `issue query --field` carries the same `extraIds` on each issue that has
// one: a search over a Team field is how a person finds the id to file with.
func TestAQueryCarriesATeamsIdBesideItsName(t *testing.T) {
	t.Setenv("ANTLER_CACHE", t.TempDir())
	h := newIssueModelHarness(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/rest/api/2/field":
			_, _ = w.Write([]byte(`[{"id":"customfield_10500","name":"Team","custom":true}]`))
		case "/rest/api/2/search":
			_, _ = w.Write([]byte(`{"total":2,"issues":[
				{"key":"PROJ-1","fields":{"summary":"one","customfield_10500":{"id":1460,"name":"Synthetic Team"}}},
				{"key":"PROJ-2","fields":{"summary":"two"}}]}`))
		default:
			http.Error(w, "unexpected "+r.URL.Path, http.StatusTeapot)
		}
	})
	out := h.run(t, queryRegistration(), "query", "project = PROJ", "--field", "Team", "--json")
	var got []struct {
		Key      string              `json:"key"`
		Extra    map[string]string   `json:"extra"`
		ExtraIDs map[string][]string `json:"extraIds"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got) != 2 || got[0].Extra["customfield_10500"] != "Synthetic Team" ||
		!reflect.DeepEqual(got[0].ExtraIDs, map[string][]string{"customfield_10500": {"1460"}}) || got[1].ExtraIDs != nil {
		t.Fatalf("--json = %s", out)
	}
}

// --all-fields --json says each value as its name too, and the ids of a
// name-and-id value in `valueIds` beside it.
func TestAllFieldsJSONCarriesTheValuesIdBesideItsName(t *testing.T) {
	h := newIssueModelHarness(t, idFieldServer)
	out := h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100", "--all-fields", "--json")
	var got []struct {
		ID       string   `json:"id"`
		Name     string   `json:"name"`
		Value    string   `json:"value"`
		ValueIDs []string `json:"valueIds"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := map[string]struct {
		value string
		ids   []string
	}{
		"customfield_10500": {"Synthetic Team", []string{"1460"}},
		"customfield_10600": {"2.0", []string{"10100"}},
	}
	if len(got) != len(want) {
		t.Fatalf("--all-fields --json = %+v", got)
	}
	for _, f := range got {
		w := want[f.ID]
		if f.Value != w.value || !reflect.DeepEqual(f.ValueIDs, w.ids) {
			t.Errorf("%s = value %q, valueIds %v; want %q, %v", f.ID, f.Value, f.ValueIDs, w.value, w.ids)
		}
	}
	if !strings.Contains(h.run(t, issueRegistration(h.env.Cfg), "issue", "PROJ-100", "--all-fields"), "    Synthetic Team\n") {
		t.Error("--all-fields text is not the name alone")
	}
}

// `issue query --field <name>` resolves the name as `issue --field` does and
// carries each issue's value in the search's own answer: a report over a
// custom field is one search rather than one `issue` read per row. Under
// --json the value is in each issue's `extra`, keyed by id; in text it is a
// line under the row. A name this instance has no field for is said once.
func TestAQueryCarriesTheFieldsItWasAskedFor(t *testing.T) {
	var sentFields []string
	serve := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/rest/api/2/field":
			_, _ = w.Write([]byte(`[{"id":"customfield_10106","name":"Story Points","custom":true}]`))
		case "/rest/api/2/search":
			var body struct {
				Fields []string `json:"fields"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			sentFields = body.Fields
			_, _ = w.Write([]byte(`{"total":2,"issues":[
				{"key":"PROJ-1","fields":{"summary":"one","customfield_10106":5}},
				{"key":"PROJ-2","fields":{"summary":"two"}}]}`))
		default:
			http.Error(w, "unexpected "+r.URL.Path, http.StatusTeapot)
		}
	}

	h := newIssueModelHarness(t, serve)
	out := h.run(t, queryRegistration(), "query", "project = PROJ", "--field", "Story Points", "--json")
	if len(sentFields) == 0 || sentFields[len(sentFields)-1] != "customfield_10106" {
		t.Fatalf("search asked for %v, want customfield_10106 last", sentFields)
	}
	var got []struct {
		Key   string            `json:"key"`
		Extra map[string]string `json:"extra"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(got) != 2 || got[0].Extra["customfield_10106"] != "5" {
		t.Fatalf("--json = %s", out)
	}

	h = newIssueModelHarness(t, serve)
	out = h.run(t, queryRegistration(), "query", "project = PROJ", "--field", "Story Points", "--field", "Nope")
	if !strings.Contains(out, "story points: 5") || !strings.Contains(out, "story points: (empty)") {
		t.Errorf("text listing lacks the field lines:\n%s", out)
	}
	if strings.Count(out, "no field named 'Nope'") != 1 {
		t.Errorf("an absent field should be said once:\n%s", out)
	}
}

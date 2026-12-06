package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// onePRServerPayload is Bitbucket's own shape for PR #932 -- fromRef/toRef,
// an upper-case state, a status per reviewer. prHarness answers both the PR
// route and its merge check with it (the merge check gets its own small
// body below), so a plain `antler pr 932` renders exactly the way it always has
// while --json now reads the normalised model instead.
const onePRServerPayload = `{
  "id": 932, "version": 4, "state": "OPEN", "draft": false,
  "title": "Wire the events grid to the paging API",
  "description": "Closes SAMPLE-355.",
  "updatedDate": 1757000000000,
  "fromRef": {"displayId": "feature/x", "id": "refs/heads/feature/x"},
  "toRef":   {"displayId": "master",    "id": "refs/heads/master"},
  "author":  {"user": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true}},
  "reviewers": [
    {"user": {"name": "b.dev", "displayName": "B Dev", "emailAddress": "b@example.invalid", "active": true}, "status": "APPROVED"}
  ]
}`

const oneMergeCheckPayload = `{"canMerge": true, "conflicted": false, "vetoes": []}`

// modelHarness starts an httptest server answering the Bitbucket PR routes,
// and points a real Env at it -- built on prEditHarness's shape
// (write_pr_edit_test.go): config goes through config.Load/config.Assemble
// rather than being hand-built, so the command bodies read the effective
// config the real tool reads, and aimClientAtTest points the one client
// transport.New ever builds at the test server rather than the network.
type modelHarness struct {
	env    *Env
	stdout *bytes.Buffer
	stderr *bytes.Buffer
}

func newModelHarness(t *testing.T, handler http.HandlerFunc) *modelHarness {
	t.Helper()
	h := &modelHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	path := filepath.Join(t.TempDir(), "config.json")
	// jira.issueKeyPrefixes lets the fixtures' PROJ-* keys count for
	// `pr --issue`, which keeps only the organisation's own projects.
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{
	  "bitbucket": {"project": "OTHER", "repos": ["repo-one"]},
	  "jira": {"issueKeyPrefixes": ["PROJ"]},
	  "targets": [{"name": "bitbucket", "host": %q, "credentialKey": "svc", "kind": "bitbucket"}]
	}`, host)), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", path)
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := cfg.Resolution.Source(config.RoleCode); ok {
		s.Host, s.CredentialKey = host, "svc"
		cfg.Resolution.Roles[config.RoleCode] = s
	}
	h.env = &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

// run builds a throwaway root carrying only the persistent flags a real `antler`
// root would (--json, --json-raw, --max-chars) bound at Env.Opts, the same
// fields jsonMode() reads -- reg.build alone (as prEditHarness uses it) never
// registers those, because they are persistent flags on the REAL root and
// this test never builds one. verb is the built command's own Use, since a
// grouped registration's Use is its bare verb ("list"), not its retired flat
// name ("prs") -- routing itself is group_test.go's job, not this one's.
func (h *modelHarness) run(t *testing.T, reg registration, verb string, args ...string) string {
	t.Helper()
	if err := h.try(reg, verb, args...); err != nil {
		t.Fatalf("antler %s %s: %v (stderr: %s)", verb, strings.Join(args, " "), err, h.stderr.String())
	}
	return h.stdout.String()
}

// try is run for a test whose subject is the command's refusal.
func (h *modelHarness) try(reg registration, verb string, args ...string) error {
	root := &cobra.Command{Use: "antler", SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().BoolVar(&h.env.Opts.JSON, "json", false, "")
	root.PersistentFlags().BoolVar(&h.env.Opts.JSONRaw, "json-raw", false, "")
	root.PersistentFlags().IntVar(&h.env.Opts.MaxChars, "max-chars", 6000, "")
	sub := reg.build(h.env, reg.spec)
	root.AddCommand(sub)
	root.SetArgs(append([]string{verb}, args...))
	root.SetOut(h.stdout)
	root.SetErr(h.stderr)
	return root.Execute()
}

func prServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-AUSERNAME", "pat.sample")
	if strings.HasSuffix(r.URL.Path, "/merge") {
		_, _ = w.Write([]byte(oneMergeCheckPayload))
		return
	}
	_, _ = w.Write([]byte(onePRServerPayload))
}

func prHarness(t *testing.T, args ...string) string {
	t.Helper()
	h := newModelHarness(t, prServer)
	return h.run(t, prRegistration(), "pr", append([]string{"932"}, args...)...)
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func repoKeys(m map[string][]map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestJSONEmitsTheModelAndJSONRawEmitsTheServerPayload(t *testing.T) {
	// prHarness starts an httptest server answering the Bitbucket PR route
	// with onePRServerPayload and runs `antler pr 932` with the given flags,
	// returning stdout. Built on write_pr_edit_test.go's harness shape.
	t.Run("--json gives the model's keys", func(t *testing.T) {
		out := prHarness(t, "--json")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"id", "title", "state", "draft", "source", "target", "reviewers"} {
			if _, ok := d[k]; !ok {
				t.Errorf("model JSON is missing %q; got keys %v", k, keysOf(d))
			}
		}
		// Key presence alone cannot tell [] from null -- unmarshaling a JSON
		// null into `any` also leaves the key present with a nil value, so a
		// membership check on its own pins nothing about which one this is.
		// The type assertion below only succeeds for an actual JSON array:
		// a null value's dynamic type is not []any, so it fails and reports
		// a useful message instead of silently passing.
		if _, ok := d["reviewers"].([]any); !ok {
			t.Errorf("reviewers = %v (%T), want a JSON array, not null", d["reviewers"], d["reviewers"])
		}
		// prJSON embeds forge.PullRequest plain, with no MarshalJSON of its
		// own on either type -- a custom MarshalJSON on a type meant to be
		// embedded is a trap, because Go promotes an embedded type's
		// MarshalJSON to the outer struct when the outer struct defines none
		// of its own, which would silently drop merge from --json entirely
		// rather than merely omitting it. This assertion is what would catch
		// that regression returning (it did, once, while forge.PullRequest
		// briefly had a MarshalJSON of its own -- see the fix-round history
		// in this ticket's report for why that approach was reverted).
		// onePRServerPayload is open and prHarness answers /merge, so merge
		// should always be here.
		merge, ok := d["merge"].(map[string]any)
		if !ok {
			t.Fatalf("model JSON is missing \"merge\" entirely; got keys %v", keysOf(d))
		}
		if _, ok := merge["canMerge"]; !ok {
			t.Errorf("merge is missing \"canMerge\"; got %v", merge)
		}
		if _, ok := d["fromRef"]; ok {
			t.Error("model JSON should not carry Bitbucket's fromRef")
		}
		if d["state"] != "open" {
			t.Errorf("state = %v, want the normalised \"open\"", d["state"])
		}
	})

	t.Run("--json-raw gives the server's keys", func(t *testing.T) {
		out := prHarness(t, "--json-raw")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		if _, ok := d["fromRef"]; !ok {
			t.Error("raw JSON should carry Bitbucket's own fromRef")
		}
		if d["state"] != "OPEN" {
			t.Errorf("state = %v, want the server's \"OPEN\"", d["state"])
		}
	})

	t.Run("plain text still renders", func(t *testing.T) {
		out := prHarness(t)
		if !strings.Contains(out, "PR #932") {
			t.Errorf("text output lost its heading:\n%s", out)
		}
	})

	// The other half of the merge-key assertion above: --no-merge-check
	// means Merge is nil, and its `json:"merge,omitempty"` tag means nil
	// should OMIT the key rather than print it as null.
	t.Run("--json omits merge when --no-merge-check was passed", func(t *testing.T) {
		out := prHarness(t, "--json", "--no-merge-check")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		if _, ok := d["merge"]; ok {
			t.Errorf("model JSON carries \"merge\" despite --no-merge-check; got %v", d["merge"])
		}
	})
}

// ---------- the same three-way contract for `prs` ----------

const twoPRsServerPayload = `{"values": [
  {
    "id": 41, "state": "OPEN", "draft": false, "title": "First PR", "updatedDate": 1757000000000,
    "fromRef": {"displayId": "feature/a", "id": "refs/heads/feature/a"},
    "toRef":   {"displayId": "master",    "id": "refs/heads/master"},
    "author":  {"user": {"name": "a.dev", "displayName": "A Dev", "emailAddress": "a@example.invalid", "active": true}},
    "reviewers": []
  },
  {
    "id": 42, "state": "OPEN", "draft": false, "title": "Second PR", "updatedDate": 1757000001000,
    "fromRef": {"displayId": "feature/b", "id": "refs/heads/feature/b"},
    "toRef":   {"displayId": "master",    "id": "refs/heads/master"},
    "author":  {"user": {"name": "b.dev", "displayName": "B Dev", "emailAddress": "b@example.invalid", "active": true}},
    "reviewers": []
  }
]}`

// prsServer answers repo-one with twoPRsServerPayload and every other repo
// with an empty values list, so a test can ask for both and see one repo
// come back with matches and the other come back empty rather than absent.
func prsServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-AUSERNAME", "pat.sample")
	if strings.Contains(r.URL.Path, "/repos/repo-two/") {
		_, _ = w.Write([]byte(`{"values": []}`))
		return
	}
	_, _ = w.Write([]byte(twoPRsServerPayload))
}

// prsHarness runs the `prs` command body (registered as `list` under the `pr`
// group; the retired flat name "prs" is group_test.go's concern, not this
// one's) with the given extra flags, against a fixed two-repo config so the
// per-repo grouping in the text renderer has something to group.
func prsHarness(t *testing.T, args ...string) string {
	t.Helper()
	h := newModelHarness(t, prsServer)
	return h.run(t, prsRegistration(), "list", append([]string{"--repo", "repo-one"}, args...)...)
}

// TestPRsByRepoNeverMarshalsANilSliceAsNull pins prsByRepo.MarshalJSON's own
// nil-guard directly, independent of whether the adapter happens to always
// return a non-nil (if empty) slice today: a repo entry that is nil for any
// reason must still serialise as [], never as null, because a piped
// `antler prs --json | jq '.["some-repo"][]'` errors on null but not on [].
func TestPRsByRepoNeverMarshalsANilSliceAsNull(t *testing.T) {
	m := prsByRepo{
		repos:     []string{"has-prs", "nil-slice"},
		collected: map[string][]forge.PullRequest{"has-prs": {{ID: 1}}, "nil-slice": nil},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]json.RawMessage
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	got, ok := d["nil-slice"]
	if !ok {
		t.Fatalf("\"nil-slice\" should still be a key; got %s", raw)
	}
	if string(got) != "[]" {
		t.Errorf("\"nil-slice\" marshaled as %s, want the literal []", got)
	}
}

func TestPRsJSONEmitsTheModelAndJSONRawEmitsTheServerPayload(t *testing.T) {
	// antler prs is inherently multi-repo. --json keeps the Python implementation's per-repo map
	// shape rather than flattening into one list: a flat list cannot say
	// "repo-two had none" as opposed to "repo-two was not asked", and the
	// model carries no per-PR repo field to recover which repo a pull
	// request came from at all. --repo repo-two asks for a second repo the
	// server answers with zero matches, to pin both that it still appears as
	// a key and that it serialises as [] rather than the zero value of a Go
	// slice, which encoding/json would otherwise print as null.
	t.Run("--json keeps the per-repo map shape, with empty repos included", func(t *testing.T) {
		out := prsHarness(t, "--json", "--repo", "repo-two")
		var d map[string][]map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		one, ok := d["repo-one"]
		if !ok {
			t.Fatalf("model JSON should keep the per-repo map shape; got keys %v", repoKeys(d))
		}
		if len(one) != 2 {
			t.Fatalf("repo-one = %d PRs, want 2: %s", len(one), out)
		}
		for _, k := range []string{"id", "title", "state", "draft", "source", "target", "reviewers"} {
			if _, ok := one[0][k]; !ok {
				t.Errorf("model JSON is missing %q; got keys %v", k, keysOf(one[0]))
			}
		}
		// twoPRsServerPayload's PRs both have zero reviewers -- the case that
		// exposed forge.PullRequest.Reviewers marshaling as null. Key
		// presence alone cannot tell [] from null (a JSON null unmarshals
		// into `any` as a present key with a nil value), so this asserts the
		// stronger thing: the value's dynamic type is actually []any, which
		// only a real JSON array produces.
		if _, ok := one[0]["reviewers"].([]any); !ok {
			t.Errorf("reviewers = %v (%T), want a JSON array, not null", one[0]["reviewers"], one[0]["reviewers"])
		}
		if _, ok := one[0]["fromRef"]; ok {
			t.Error("model JSON should not carry Bitbucket's fromRef")
		}
		if one[0]["state"] != "open" {
			t.Errorf("state = %v, want the normalised \"open\"", one[0]["state"])
		}
		two, ok := d["repo-two"]
		if !ok {
			t.Fatal("repo-two had no matches but should still be a key in the map, not omitted")
		}
		if two == nil {
			t.Error("repo-two unmarshalled as null (a nil slice), want [] (a non-nil empty one)")
		}
		if len(two) != 0 {
			t.Errorf("repo-two = %v, want no PRs", two)
		}
		if !strings.Contains(out, `"repo-two": []`) {
			t.Errorf("repo-two should serialise literally as [], not null:\n%s", out)
		}
	})

	t.Run("--json-raw gives the server's keys, grouped per repo", func(t *testing.T) {
		out := prsHarness(t, "--json-raw")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		repo, ok := d["repo-one"].([]any)
		if !ok {
			t.Fatalf("raw JSON should still be the old per-repo map; got keys %v", keysOf(d))
		}
		first, _ := repo[0].(map[string]any)
		if _, ok := first["fromRef"]; !ok {
			t.Error("raw JSON should carry Bitbucket's own fromRef")
		}
		if first["state"] != "OPEN" {
			t.Errorf("state = %v, want the server's \"OPEN\"", first["state"])
		}
	})

	t.Run("plain text still renders", func(t *testing.T) {
		out := prsHarness(t)
		if !strings.Contains(out, "First PR") || !strings.Contains(out, "Second PR") {
			t.Errorf("text output lost a title:\n%s", out)
		}
	})
}

// A listing that filled -n says so under --json too, on stderr: the per-repo
// map has no room for it, and without it a pull request missing from a full
// page read as absent (the MCP tool passes stderr on as a note). Text says it
// as it always did; a last page says nothing in either.
func TestAPRListThatFilledTheLimitSaysSoUnderJSON(t *testing.T) {
	page := func(last bool) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"isLastPage": %t, "values": [{"id": 7, "state": "OPEN", "title": "t", "updatedDate": 1}]}`, last)
		}
	}
	h := newModelHarness(t, page(false))
	out := h.run(t, prsRegistration(), "list", "--repo", "repo-one", "-n", "1", "--json")
	var m map[string]any
	if err := json.Unmarshal([]byte(out), &m); err != nil {
		t.Fatalf("stdout is not the JSON map: %v\n%s", err, out)
	}
	if !strings.Contains(h.stderr.String(), "stopped at -n 1") {
		t.Fatalf("--json said nothing about the limit; stderr %q", h.stderr.String())
	}

	h = newModelHarness(t, page(false))
	if out := h.run(t, prsRegistration(), "list", "--repo", "repo-one", "-n", "1"); !strings.Contains(out, "stopped at -n 1") {
		t.Fatalf("text said nothing about the limit:\n%s", out)
	}

	h = newModelHarness(t, page(true))
	h.run(t, prsRegistration(), "list", "--repo", "repo-one", "-n", "1", "--json")
	if strings.Contains(h.stderr.String(), "stopped at") {
		t.Fatalf("a last page was called cut: %q", h.stderr.String())
	}
}

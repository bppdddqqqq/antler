package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// A flag naming something on one server -- a repository, a project, a
// login -- is refused under --all-orgs (final review I2): the same value
// would be sent to every bound organisation's host, so the primary's
// private repository name reached a public one. The refusal comes before
// anything is resolved: no credential is read and no request is built.
func TestAllOrgsRefusesAFlagNamingOneServersThings(t *testing.T) {
	cases := [][]string{
		{"pr", "list", "--all-orgs", "--repo", "inhouse/app"},
		{"pr", "list", "--all-orgs", "--project", "inhouse"},
		{"pr", "list", "--all-orgs", "--reviewer", "house.me"},
		{"issues", "--all-orgs", "--project", "inhouse/app"},
		{"issues", "--all-orgs", "--assignee", "house.me"},
		{"mine", "--all-orgs", "--project", "inhouse/app"},
		{"log", "--all-orgs", "--repo", "inhouse/app"},
		{"log", "--all-orgs", "--project", "inhouse"},
	}
	t.Run("no credential", func(t *testing.T) {
		noCredentialRead(t)
		t.Chdir(cliMainlineClone(t))
		for _, args := range cases {
			_, stderr, code := runAntler(t, args...)
			if code != 1 || !strings.Contains(stderr, "and --all-orgs would send it to every one; "+
				"scope the run to one organisation with --for <org> instead") {
				t.Fatalf("%v: code %d\n%s", args, code, stderr)
			}
		}
	})
	t.Run("no request", func(t *testing.T) {
		h := twoHostHarness(t)
		t.Chdir(cliMainlineClone(t))
		for _, args := range cases {
			out, stderr, code := h.run(args...)
			if code != 1 || len(h.hosts) != 0 || strings.Contains(out, "──") {
				t.Fatalf("%v: code %d, requests %v\n%s\n%s", args, code, h.paths, out, stderr)
			}
		}
		// The flags still scope an ordinary run.
		if _, stderr, code := h.run("issues", "--project", "inhouse/app"); code != 0 {
			t.Fatalf("issues --project without --all-orgs: %d %s", code, stderr)
		}
	})
}

// Every flag the four listings take that names one server's things is
// marked, so a new one has to be looked at: the list is pinned by value.
func TestTheScopingFlagsOfTheFanningListingsArePinned(t *testing.T) {
	want := map[string][]string{
		"issues":  {"--project", "--assignee"},
		"mine":    {"--project"},
		"pr list": {"--project", "--repo", "--reviewer"},
		"log":     {"--project", "--repo"},
	}
	for _, r := range registry(config.Builtin()) {
		if !r.spec.FansOut {
			continue
		}
		name := strings.TrimSpace(r.group + " " + r.spec.Name)
		var got []string
		for _, f := range r.spec.Flags {
			if f.Scopes {
				got = append(got, f.Long)
			}
		}
		if strings.Join(got, ",") != strings.Join(want[name], ",") {
			t.Errorf("%s: scoping flags %v, want %v", name, got, want[name])
		}
	}
}

func TestEveryFanningListingDeclaresTheRolesItReads(t *testing.T) {
	for _, r := range registry(config.Builtin()) {
		if r.spec.FansOut && len(r.spec.Reads) == 0 {
			t.Errorf("%s %s fans out but declares no role it reads", r.group, r.spec.Name)
		}
		if !r.spec.FansOut && len(r.spec.Reads) != 0 {
			t.Errorf("%s %s declares roles but does not fan out", r.group, r.spec.Name)
		}
	}
}

// --for naming the primary narrows to the organisation --all-orgs starts
// from, so nothing was taken out of the run: allowed (final review M6). An
// MCP call passing its default organisation as `project` beside all_orgs
// is exactly this. Narrowed to another organisation is still refused.
func TestAllOrgsUnderANarrowingToThePrimaryReadsEveryOrganisation(t *testing.T) {
	h := duoHarness(t)
	out, stderr, code := h.run("--for", "alpha", "pr", "list", "--all-orgs")
	if code != 0 || !strings.Contains(out, "── alpha  (primary) ──") || !strings.Contains(out, "── beta ──") {
		t.Fatalf("code %d\n%s\n%s", code, out, stderr)
	}
	if h.requestsTo("127.0.0.1:7202") == 0 {
		t.Fatalf("beta was not read: %v", h.paths)
	}
	if _, stderr, code := h.run("--for", "beta", "pr", "list", "--all-orgs"); code != 1 ||
		!strings.Contains(stderr, `--for narrowed this run to "beta"`) {
		t.Fatalf("narrowed away from the primary: %d %s", code, stderr)
	}
}

// tagalongProfile fills only the issues role, with the primary alpha's own
// Jira: it has no code host, and its tracker is one alpha's block reads.
const tagalongProfile = `{"schema":"3.3","name":"tagalong",` +
	`"organisations":{"tagalong":{"roles":{"issues":"alpha-jira"},"trace":"tracked","defaults":{"jira":{"project":"ALPHA"}}}}}`

func tagalongHarness(t *testing.T) *fanHarness {
	t.Helper()
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"duo","organisations":{"primary":"alpha","also":["beta","tagalong"]}}`,
		alphaProfile, betaProfile, tagalongProfile))
	empty := answer(`{"total":0,"issues":[]}`)
	return newFanHarness(t, map[string]http.HandlerFunc{
		"127.0.0.1:7101 POST /rest/api/2/search":    empty,
		"127.0.0.1:7201 POST /rest/api/2/search":    empty,
		"127.0.0.1:7102 GET /user":                  answer(`{"login":"alpha.me"}`),
		"127.0.0.1:7202 GET /user":                  answer(`{"login":"beta.me"}`),
		"127.0.0.1:7102 GET /repos/alpha/app/pulls": answer(`[]`),
		"127.0.0.1:7202 GET /repos/beta/app/pulls":  answer(`[]`),
	})
}

// An organisation filling none of the roles a listing reads is SKIPPED, not
// failed (final review I4): that is a permanent fact of the configuration,
// and failing on it left the exit code non-zero on every run. Under --json
// its group says why in "skipped", with no result and no error.
func TestAllOrgsSkipsAnOrganisationFillingNoRoleTheListingReads(t *testing.T) {
	h := tagalongHarness(t)
	for _, cmd := range [][]string{{"pr", "list", "--all-orgs"}, {"log", "--all-orgs"}} {
		out, stderr, code := h.run(cmd...)
		if code != 0 || stderr != "" {
			t.Fatalf("%v: code %d\n%s\n%s", cmd, code, out, stderr)
		}
		if !strings.Contains(out, "── tagalong ──\n  (fills no code role)\n") {
			t.Fatalf("%v: no skip line:\n%s", cmd, out)
		}
	}

	out, stderr, code := h.run("--json", "pr", "list", "--all-orgs")
	var doc struct {
		Organisations []map[string]json.RawMessage `json:"organisations"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || len(doc.Organisations) != 3 {
		t.Fatalf("code %d %v\n%s\n%s", code, err, out, stderr)
	}
	g := doc.Organisations[2]
	if string(g["organisation"]) != `"tagalong"` || string(g["skipped"]) != `"fills no code role"` ||
		g["result"] != nil || g["error"] != nil {
		t.Fatalf("tagalong's group: %s", out)
	}
	if doc.Organisations[0]["skipped"] != nil || doc.Organisations[1]["skipped"] != nil {
		t.Fatalf("a block that ran says skipped: %s", out)
	}
}

// A block whose source an earlier block already read is skipped too, naming
// who read it: two organisations on one tracker list its issues once.
func TestAllOrgsListsASharedSourceOnceUnderTheFirstOrganisation(t *testing.T) {
	h := tagalongHarness(t)
	out, stderr, code := h.run("issues", "--all-orgs")
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, out, stderr)
	}
	if !strings.Contains(out, "── tagalong ──\n  (source alpha-jira read under alpha)\n") {
		t.Fatalf("no skip line:\n%s", out)
	}
	if n := h.requestsTo("127.0.0.1:7101"); n != 1 {
		t.Fatalf("the shared tracker was asked %d times: %v", n, h.paths)
	}
	out, _, code = h.run("--json", "issues", "--all-orgs")
	if code != 0 || !strings.Contains(out, `"skipped": "source alpha-jira read under alpha"`) {
		t.Fatalf("code %d\n%s", code, out)
	}
}

// A plain `antler log` reads a watched ref from the organisation owning its
// source (ruling 15), and that row names its server (final review M1): its
// title follows its ref, and the chase line prints the ref -- the
// <slug>/<id> it used to print is claimed by every bound code host and
// refused as ambiguous when typed back.
func TestAPlainLogNamesAnotherOrganisationsRowByItsRef(t *testing.T) {
	h := duoHarness(t)
	const watched = "beta-github:beta/app#2"
	setWatch(t, watched)
	// Seen, so it is judged for waiting -- which is where a chase line comes from.
	st := state.Load(state.Path(), io.Discard)
	st.SetSeen(watched, 9999999999999)
	st.Save(state.Path(), io.Discard)
	out, stderr, code := h.run("log")
	if code != 0 {
		t.Fatalf("code %d\n%s\n%s", code, out, stderr)
	}
	if !strings.Contains(out, "PR #2         "+watched+"  watched two\n") {
		t.Fatalf("the foreign row's title does not follow its ref:\n%s", out)
	}
	if !strings.Contains(out, "chase one with:  antler log ping "+watched+"\n") {
		t.Fatalf("the chase line does not print the ref:\n%s", out)
	}
	if strings.Contains(out, "── ") {
		t.Fatalf("a plain run printed fan-out headings:\n%s", out)
	}
}

// gammaProfile shares alpha's Jira with a project of its own, and beta's
// GitHub with a repository of its own.
const gammaProfile = `{"schema":"3.3","name":"gamma",` +
	`"organisations":{"gamma":{"roles":{"issues":"alpha-jira","code":"beta-github"},"trace":"tracked",` +
	`"defaults":{"jira":{"project":"GAMMA"},"github":{"repos":["gamma/app"]}}}}}`

// Two organisations on one source with different scopes list different
// rows, so neither block is skipped (re-review N1): gamma's project and
// repository are each asked for, and nothing claims they were read under
// another organisation. `mine` names no project, so the same tracker
// answers it the same for both, and that block is still skipped.
func TestAllOrgsReadsASharedSourceAgainWhenTheScopeDiffers(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"trio","organisations":{"primary":"alpha","also":["beta","gamma"]}}`,
		alphaProfile, betaProfile, gammaProfile))
	var jql []string
	search := func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		jql = append(jql, string(b))
		w.Write([]byte(`{"total":0,"issues":[]}`))
	}
	h := newFanHarness(t, map[string]http.HandlerFunc{
		"127.0.0.1:7101 POST /rest/api/2/search":    search,
		"127.0.0.1:7201 POST /rest/api/2/search":    search,
		"127.0.0.1:7102 GET /repos/alpha/app/pulls": answer(`[]`),
		"127.0.0.1:7202 GET /repos/beta/app/pulls":  answer(`[]`),
		"127.0.0.1:7202 GET /repos/gamma/app/pulls": answer(`[]`),
	})
	out, stderr, code := h.run("issues", "--all-orgs")
	if code != 0 || strings.Contains(out, "read under") {
		t.Fatalf("code %d\n%s\n%s", code, out, stderr)
	}
	if !strings.Contains(strings.Join(jql, "\n"), "project = GAMMA") {
		t.Fatalf("gamma's project was never asked for: %q", jql)
	}

	out, stderr, code = h.run("pr", "list", "--all-orgs")
	if code != 0 || strings.Contains(out, "read under") {
		t.Fatalf("code %d\n%s\n%s", code, out, stderr)
	}
	asked := false
	for _, p := range h.paths {
		asked = asked || p == "GET /repos/gamma/app/pulls"
	}
	if !asked {
		t.Fatalf("gamma's repository was never asked for: %v", h.paths)
	}

	jql = nil
	out, _, code = h.run("mine", "--all-orgs")
	if code != 0 || !strings.Contains(out, "── gamma ──\n  (source alpha-jira read under alpha)\n") {
		t.Fatalf("mine: code %d\n%s", code, out)
	}
	if len(jql) != 2 {
		t.Fatalf("mine asked %d searches, want alpha's and beta's: %q", len(jql), jql)
	}
}

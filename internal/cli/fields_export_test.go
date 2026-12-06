package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/cache"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// fieldsExportHarness runs `antler fields export` against a resolved "house"
// configuration whose Jira role is redirected at a local server -- exactly
// the seam write_pr_edit_test.go uses, reused here for a read command's own
// untested body.
//
// The server is there to be caught doing something wrong: fields.Map should
// answer entirely from the seeded cache, so hits is asserted at zero rather
// than merely unused.
type fieldsExportHarness struct {
	env    *Env
	stdout *bytes.Buffer
	stderr *bytes.Buffer
	hits   int
}

func newFieldsExportHarness(t *testing.T, cachedFields map[string]string) *fieldsExportHarness {
	t.Helper()
	h := &fieldsExportHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.hits++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")

	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", "")
	antlerCache := t.TempDir()
	t.Setenv("ANTLER_CACHE", antlerCache)

	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Resolution == nil {
		t.Fatalf("nothing resolved: %v", cfg.ResolutionErr)
	}
	// Point the issues role at the local server rather than the real Jira,
	// keeping the rest of the resolution -- org, kind -- intact.
	s, ok := cfg.Resolution.Source(config.RoleIssues)
	if !ok {
		t.Fatal("the resolved organisation fills no issues role")
	}
	s.Host, s.CredentialKey = host, "svc"
	cfg.Resolution.Roles[config.RoleIssues] = s

	// jira.Fields keys its cache file by the resolved source's name (see
	// jiraClient), so the seeded cache has to sit at that same per-source
	// path -- the unkeyed "jira-fields.json" is a different, and now unread,
	// file.
	cachePath := cache.Dir("jira-fields-" + s.Name + ".json")
	if err := os.MkdirAll(filepath.Dir(cachePath), 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(cachedFields)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cachePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}

	h.env = &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

func (h *fieldsExportHarness) run(t *testing.T, args ...string) error {
	t.Helper()
	reg := fieldsExportRegistration()
	cmd := reg.build(h.env, reg.spec)
	cmd.SetArgs(args)
	cmd.SetOut(h.stdout)
	cmd.SetErr(h.stderr)
	return cmd.Execute()
}

// Covers --org, -o, the "wrote N" line, and above all the key-form join:
// fragmentFrom is exercised elsewhere only against a hand-written map
// literal, never against what Fields.Map actually returns and runFieldsExport
// actually passes it. A server name with a space has to survive that whole
// path as an underscored key, not just fragmentFrom's own unit test.
func TestFieldsExportJoinsCacheIntoFragmentKeyForm(t *testing.T) {
	h := newFieldsExportHarness(t, map[string]string{
		"summary":             "summary", // system field: filtered out
		"acceptance criteria": "customfield_11005",
		"a b":                 "customfield_11010", // the space must become an underscore
	})

	out := filepath.Join(t.TempDir(), "acme-fields.json")
	if err := h.run(t, "--org", "acme", "-o", out); err != nil {
		t.Fatalf("export failed: %v\nstderr: %s", err, h.stderr.String())
	}
	if h.hits != 0 {
		t.Fatalf("the server was hit %d times -- the cache should have answered instead", h.hits)
	}

	if got := h.stdout.String(); !strings.Contains(got, "wrote 2 custom fields for acme to "+out) {
		t.Errorf("stdout does not report what was written:\n%s", got)
	}

	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	var frag fieldsFragment
	if err := json.Unmarshal(raw, &frag); err != nil {
		t.Fatalf("the written fragment is not valid JSON: %v\n%s", err, raw)
	}
	if frag.Schema != 2 {
		t.Errorf("schema %d, want 2", frag.Schema)
	}
	if frag.Name != "acme-fields" {
		t.Errorf("name %q, want acme-fields", frag.Name)
	}
	fields := frag.Organisations["acme"].Defaults.Jira.Fields
	if len(fields) != 2 {
		t.Fatalf("want exactly the 2 custom fields, got %v", fields)
	}
	if fields["acceptance_criteria"] != "customfield_11005" {
		t.Errorf("acceptance_criteria: got %v", fields)
	}
	if fields["a_b"] != "customfield_11010" {
		t.Errorf("the space in the server name did not become an underscore: got %v", fields)
	}
	// The written fragment must itself be importable -- proving the whole
	// export -> import round trip agrees on the key form, not just this
	// command's own view of it.
	if _, err := validateFragment(raw, map[string]bool{"acme": true}); err != nil {
		t.Errorf("what export wrote, import would refuse: %v", err)
	}
}

// An organisation with only system fields resolves to an empty custom-field
// map, and encoding/json renders a nil map as `null`, not `{}`. fragmentFrom
// initialises Fields as map[string]string{} for exactly this reason; this
// pins the shape at the export command's own output, on stdout, where a human
// or a script reading the fragment would see one or the other.
func TestFieldsExportEmptyMapEmitsEmptyObjectNotNull(t *testing.T) {
	h := newFieldsExportHarness(t, map[string]string{
		"summary":   "summary",
		"issuetype": "issuetype",
	})

	if err := h.run(t, "--org", "acme"); err != nil {
		t.Fatalf("export failed: %v\nstderr: %s", err, h.stderr.String())
	}
	if h.hits != 0 {
		t.Fatalf("the server was hit %d times -- the cache should have answered instead", h.hits)
	}

	out := h.stdout.String()
	if strings.Contains(out, `"fields": null`) || strings.Contains(out, `"fields":null`) {
		t.Errorf("an empty field map serialised as null, not {}:\n%s", out)
	}
	if !strings.Contains(out, `"fields": {}`) {
		t.Errorf("expected an empty fields object in the written fragment:\n%s", out)
	}
}

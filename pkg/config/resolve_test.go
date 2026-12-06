package config

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// twoOrgs declares two organisations, each with its own Jira, and a project
// under each. Two Jiras coexisting is the thing schema 1 could not express at
// all, so it is the fixture nearly every case here needs.
const twoOrgs = `{
  "schema": 2, "name": "test",
  "sources": {
    "a-jira": { "kind": "jira", "host": "jira.a.invalid", "credentialKey": "a-jira-pat" },
    "a-code": { "kind": "bitbucket", "host": "bb.a.invalid", "credentialKey": "a-bb-pat" },
    "b-jira": { "kind": "jira", "host": "jira.b.invalid", "credentialKey": "b-jira-pat" }
  },
  "organisations": {
    "alpha": { "roles": { "issues": "a-jira", "code": "a-code" }, "defaults": {} },
    "beta":  { "roles": { "issues": "b-jira" }, "defaults": {} }
  },
  "projects": {
    "apple":  { "organisation": "alpha", "roots": ["ROOT/apple"] },
    "banana": { "organisation": "beta",  "roots": ["ROOT/banana"] }
  }
}`

func catalogFrom(t *testing.T, docs ...string) *Catalog {
	t.Helper()
	var parsed []*Document
	for i, raw := range docs {
		d, err := parseDocument([]byte(raw), "test-doc-"+string(rune('a'+i)))
		if err != nil {
			t.Fatalf("fixture %d: %v", i, err)
		}
		parsed = append(parsed, d)
	}
	return BuildCatalog(parsed)
}

// rootedCatalog rewrites the ROOT placeholder to a real temp directory, so
// the roots-match rule can be exercised against a real path.
func rootedCatalog(t *testing.T, base string) *Catalog {
	t.Helper()
	return catalogFrom(t, strings.ReplaceAll(twoOrgs, "ROOT", base))
}

// Each of the six rules fires on its own. Anything less and a rule could be
// dead code that the precedence test below still appears to exercise.
func TestEachResolutionRuleFires(t *testing.T) {
	base := t.TempDir()
	for _, tc := range []struct {
		name       string
		in         ResolveInput
		wantProj   string
		wantOrg    string
		wantReason string
	}{
		{"1 --for", ResolveInput{For: "apple", SkipMarker: true}, "apple", "alpha", "--for flag"},
		{"2 ANTLER_PROJECT", ResolveInput{EnvProject: "banana", SkipMarker: true}, "banana", "beta", "ANTLER_PROJECT"},
		{"4 roots match", ResolveInput{Cwd: filepath.Join(base, "apple", "src"), SkipMarker: true}, "apple", "alpha", "roots match"},
		{"5 config default", ResolveInput{DefaultProj: "banana", SkipMarker: true}, "banana", "beta", "config default"},
		// Rule 6 selects an ORGANISATION, so no project comes with it. It is
		// what makes shipping more than one organisation possible: rule 7
		// stops firing the moment a second exists, and without this every
		// command outside a declared root refused as ambiguous.
		{"6 config default organisation", ResolveInput{DefaultOrg: "beta", SkipMarker: true}, "", "beta", "config default organisation"},
		// And the order between them: a project is more specific than an
		// organisation, so a defaultProject wins even when both are set.
		{"5 beats 6", ResolveInput{DefaultProj: "apple", DefaultOrg: "beta", SkipMarker: true}, "apple", "alpha", "config default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.MkdirAll(filepath.Join(base, "apple", "src"), 0o755); err != nil {
				t.Fatal(err)
			}
			r, err := rootedCatalog(t, base).Resolve(tc.in)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if r.Project != tc.wantProj || r.Org != tc.wantOrg || r.Reason != tc.wantReason {
				t.Errorf("got project=%q org=%q reason=%q, want %q/%q/%q",
					r.Project, r.Org, r.Reason, tc.wantProj, tc.wantOrg, tc.wantReason)
			}
		})
	}
}

// Rule 3, separately: it needs a marker on disk rather than a field.
func TestRule3MarkerFires(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "apple", "nested", "deep")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(base, "apple", MarkerName), `{"project":"banana"}`)

	r, err := rootedCatalog(t, base).Resolve(ResolveInput{Cwd: dir, HomeDirectory: base})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	// banana, not apple: the marker beats the roots match it sits inside,
	// which is the whole point of a per-clone override.
	if r.Project != "banana" {
		t.Errorf("marker did not win: got %q, want banana", r.Project)
	}
	if !strings.HasPrefix(r.Reason, MarkerName+" at ") {
		t.Errorf("reason %q does not name the marker", r.Reason)
	}
}

// Rule 6: one organisation, no projects, nothing selected. This is the case
// that keeps a single-organisation install working with no configuration at
// all, so it is the one whose regression would be reported as "the tool
// stopped working" rather than as a resolution bug.
func TestRule7SoleOrganisation(t *testing.T) {
	c := catalogFrom(t, `{
      "schema": 2, "name": "solo",
      "sources": { "j": { "kind": "jira", "host": "jira.solo.invalid", "credentialKey": "k" } },
      "organisations": { "solo": { "roles": { "issues": "j" }, "defaults": {} } }
    }`)
	r, err := c.Resolve(ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if r.Org != "solo" || r.Project != "" || r.Reason != "sole organisation" {
		t.Errorf("got org=%q project=%q reason=%q", r.Org, r.Project, r.Reason)
	}
}

// One organisation that DOES declare a project, resolved from outside that
// project's roots. This is the shipped profile's exact shape, and the rule as
// designed ("one organisation and no projects") refused it -- so every command
// run outside the clone stopped working. A project narrows settings; it does
// not supply identity, and it must not create ambiguity where there is only
// one organisation to talk to.
func TestSoleOrganisationWinsEvenWithProjects(t *testing.T) {
	c := catalogFrom(t, `{
      "schema": 2, "name": "solo",
      "sources": { "j": { "kind": "jira", "host": "jira.solo.invalid", "credentialKey": "k" } },
      "organisations": { "solo": { "roles": { "issues": "j" }, "defaults": {} } },
      "projects": { "thing": { "organisation": "solo", "roots": ["/nowhere/thing"] } }
    }`)
	r, err := c.Resolve(ResolveInput{Cwd: t.TempDir(), SkipMarker: true})
	if err != nil {
		t.Fatalf("a one-organisation profile with a project refused to resolve: %v", err)
	}
	if r.Org != "solo" || r.Reason != "sole organisation" {
		t.Errorf("got org=%q reason=%q", r.Org, r.Reason)
	}
}

// Every rule loses to the one above it. Written as a descending ladder: each
// case supplies every input from its rule downwards, so the winner is only
// ever the highest one present.
func TestEachRuleLosesToTheOneAboveIt(t *testing.T) {
	base := t.TempDir()
	if err := os.MkdirAll(filepath.Join(base, "apple"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(base, "apple", MarkerName), `{"project":"banana"}`)

	full := ResolveInput{
		For:           "apple",
		EnvProject:    "banana",
		Cwd:           filepath.Join(base, "apple"),
		DefaultProj:   "banana",
		HomeDirectory: base,
	}
	for _, tc := range []struct {
		name       string
		strip      func(*ResolveInput)
		wantReason string
	}{
		{"all present -> --for wins", func(*ResolveInput) {}, "--for flag"},
		{"no --for -> ANTLER_PROJECT", func(i *ResolveInput) { i.For = "" }, "ANTLER_PROJECT"},
		{"no env -> marker", func(i *ResolveInput) { i.For, i.EnvProject = "", "" }, MarkerName + " at "},
		{"no marker -> roots", func(i *ResolveInput) {
			i.For, i.EnvProject = "", ""
			i.SkipMarker = true
		}, "roots match"},
		{"no roots -> config default", func(i *ResolveInput) {
			i.For, i.EnvProject, i.Cwd = "", "", ""
			i.SkipMarker = true
		}, "config default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := full
			tc.strip(&in)
			r, err := rootedCatalog(t, base).Resolve(in)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if !strings.HasPrefix(r.Reason, tc.wantReason) {
				t.Errorf("got reason %q, want it to start with %q", r.Reason, tc.wantReason)
			}
		})
	}
}

// Two Jiras coexisting, and selection switching BOTH host and credential key.
// Switching only the host would authenticate against the wrong deployment
// with the right-looking token, which is the failure this model exists to
// make impossible.
func TestSelectionSwitchesHostAndCredential(t *testing.T) {
	c := rootedCatalog(t, t.TempDir())
	apple, err := c.Resolve(ResolveInput{For: "apple", SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	banana, err := c.Resolve(ResolveInput{For: "banana", SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	a, _ := apple.Source(RoleIssues)
	b, _ := banana.Source(RoleIssues)
	if a.Host == b.Host {
		t.Errorf("both projects resolved to host %q", a.Host)
	}
	if a.CredentialKey == b.CredentialKey {
		t.Errorf("both projects resolved to credential %q", a.CredentialKey)
	}
	if a.Host != "jira.a.invalid" || a.CredentialKey != "a-jira-pat" {
		t.Errorf("apple resolved to %q/%q", a.Host, a.CredentialKey)
	}
	if b.Host != "jira.b.invalid" || b.CredentialKey != "b-jira-pat" {
		t.Errorf("banana resolved to %q/%q", b.Host, b.CredentialKey)
	}
}

// Ambiguity must fail and list the candidates. Picking one would mean writing
// to some company's Jira because it sorted first.
func TestAmbiguityRefusesToGuess(t *testing.T) {
	_, err := rootedCatalog(t, t.TempDir()).Resolve(ResolveInput{SkipMarker: true})
	if err == nil {
		t.Fatal("two organisations and no selection resolved anyway")
	}
	for _, want := range []string{"apple", "banana", "alpha", "beta", "--for"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q:\n%s", want, err)
		}
	}
}

// A name that is both a project and an organisation is refused rather than
// decided by precedence.
func TestNameThatIsBothIsRefused(t *testing.T) {
	c := catalogFrom(t, `{
      "schema": 2, "name": "amb",
      "sources": { "j": { "kind": "jira", "host": "h.invalid", "credentialKey": "k" } },
      "organisations": { "dup": { "roles": { "issues": "j" }, "defaults": {} } },
      "projects": { "dup": { "organisation": "dup" } }
    }`)
	if _, err := c.Resolve(ResolveInput{For: "dup", SkipMarker: true}); err == nil {
		t.Fatal("an ambiguous name resolved anyway")
	}
	r, err := c.Resolve(ResolveInput{For: "org:dup", SkipMarker: true})
	if err != nil {
		t.Fatalf("qualifier rejected: %v", err)
	}
	if r.Org != "dup" || r.Project != "" {
		t.Errorf("org:dup gave project=%q org=%q", r.Project, r.Org)
	}
}

// Later wins on a clash, and the clash is reported rather than swallowed.
func TestUnionLaterWinsAndReportsTheClash(t *testing.T) {
	first := `{"schema":2,"name":"one",
      "sources":{"j":{"kind":"jira","host":"first.invalid","credentialKey":"k1"}},
      "organisations":{"o":{"roles":{"issues":"j"},"defaults":{}}}}`
	second := `{"schema":2,"name":"two",
      "sources":{"j":{"kind":"jira","host":"second.invalid","credentialKey":"k2"}}}`
	c := catalogFrom(t, first, second)
	if got := c.Sources["j"].Host; got != "second.invalid" {
		t.Errorf("later document did not win: host is %q", got)
	}
	if len(c.Clashes) != 1 || !strings.Contains(c.Clashes[0], `source "j"`) {
		t.Errorf("clash not reported: %v", c.Clashes)
	}
	r, err := c.Resolve(ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Warnings) == 0 {
		t.Error("the clash did not reach the resolution's warnings")
	}
}

// A role naming a source nobody declares is a warning, not a failure: one
// broken role must not stop the other two working.
func TestDanglingRoleWarnsAndKeepsTheRest(t *testing.T) {
	c := catalogFrom(t, `{
      "schema": 2, "name": "d",
      "sources": { "j": { "kind": "jira", "host": "h.invalid", "credentialKey": "k" } },
      "organisations": { "o": { "roles": { "issues": "j", "wiki": "gone" }, "defaults": {} } }
    }`)
	r, err := c.Resolve(ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatalf("a dangling role was fatal: %v", err)
	}
	if _, ok := r.Source(RoleIssues); !ok {
		t.Error("the working role was dropped too")
	}
	if _, ok := r.Source(RoleWiki); ok {
		t.Error("the dangling role resolved to something")
	}
	if len(r.Warnings) == 0 || !strings.Contains(strings.Join(r.Warnings, "\n"), "gone") {
		t.Errorf("no warning named the missing source: %v", r.Warnings)
	}
}

// Nearest marker wins, so a nested clone describes itself.
func TestMarkerWalkUpTakesTheNearest(t *testing.T) {
	base := t.TempDir()
	outer := filepath.Join(base, "outer")
	inner := filepath.Join(outer, "inner")
	if err := os.MkdirAll(inner, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(outer, MarkerName), `{"project":"apple"}`)
	writeFile(t, filepath.Join(inner, MarkerName), `{"project":"banana"}`)

	m, err := FindMarker(inner)
	if err != nil {
		t.Fatal(err)
	}
	if m == nil || m.Project != "banana" {
		t.Fatalf("nearest marker not taken: %+v", m)
	}
	m, err = FindMarker(outer)
	if err != nil {
		t.Fatal(err)
	}
	if m == nil || m.Project != "apple" {
		t.Fatalf("outer marker not found: %+v", m)
	}
}

// The tracked check sits behind an injected predicate, so this needs no git
// binary and no repository.
func TestTrackedMarkerWarns(t *testing.T) {
	m := &Marker{Path: "/x/.antler.json", Project: "apple"}
	if w := MarkerWarnings(m, func(string) bool { return false }, TraceNone); len(w) != 0 {
		t.Errorf("untracked marker warned: %v", w)
	}
	w := MarkerWarnings(m, func(string) bool { return true }, TraceNone)
	if len(w) != 1 || !strings.Contains(w[0], "tracked by git") {
		t.Errorf("tracked marker did not warn: %v", w)
	}
}

// WriteMarker excludes via the git exclude file for this working tree and
// never .gitignore -- the latter is a tracked file, so writing to it would
// commit the toolchain's name to a shared server, which is the exact thing
// being avoided.
func TestWriteMarkerExcludesLocallyNotViaGitignore(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	gitInit(t, dir)
	path, excluded, err := WriteMarker(dir, "apple", false)
	if err != nil {
		t.Fatal(err)
	}
	if !excluded {
		t.Fatal("WriteMarker reported no exclusion inside a real git working tree")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("marker not written: %v", err)
	}
	excl, err := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if err != nil {
		t.Fatalf("exclude not written: %v", err)
	}
	if !strings.Contains(string(excl), MarkerName) {
		t.Errorf("exclude does not list the marker: %q", excl)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); err == nil {
		t.Error(".gitignore was created; it is tracked and must never carry this")
	}
	// Writing twice must not append the line twice.
	if _, _, err := WriteMarker(dir, "apple", true); err != nil {
		t.Fatal(err)
	}
	again, _ := os.ReadFile(filepath.Join(dir, ".git", "info", "exclude"))
	if strings.Count(string(again), MarkerName) != 1 {
		t.Errorf("exclude gained a duplicate line: %q", again)
	}
	// And it refuses to clobber without --force.
	if _, _, err := WriteMarker(dir, "banana", false); err == nil {
		t.Error("an existing marker was replaced without force")
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestApplyAccountEmailsFillsFromUserConfigSourcesSection pins where the
// Cloud email comes from: sources.<name>.accountEmail in the effective view,
// keyed by the resolved source's own name. A role whose source has no entry
// there is untouched, which is deliberate -- an empty AccountEmail is not an
// error at resolution time, only at the point a Cloud client is built.
func TestApplyAccountEmailsFillsFromUserConfigSourcesSection(t *testing.T) {
	eff := newEffective()
	eff.set("sources", json.RawMessage(`{"a-jira": {"accountEmail": "someone@example.invalid"}}`))

	res := &Resolution{Roles: map[Role]Source{
		RoleIssues: {Name: "a-jira", Kind: "jira-cloud"},
		RoleCode:   {Name: "a-code", Kind: "bitbucket"},
	}}
	res.applyAccountEmails(eff)

	if got := res.Roles[RoleIssues].AccountEmail; got != "someone@example.invalid" {
		t.Fatalf("issues AccountEmail = %q, want someone@example.invalid", got)
	}
	if got := res.Roles[RoleCode].AccountEmail; got != "" {
		t.Fatalf("a source with no entry must keep an empty AccountEmail, got %q", got)
	}
}

// TestTargetsOfCarriesEveryFieldASourceHas is the check Source.Target()
// exists for. targetsOf is the call site that was still hand-rolling the
// literal, and it had already dropped the field Target() was added to stop
// anyone dropping: a Target with no AccountEmail sends Basic auth with an
// empty username, which comes back as a 401 and reads as a bad token rather
// than as a missing email.
//
// The one field targetsOf legitimately overrides is Name: whoami's rows are
// named for a source's KIND, and that column is compared byte for byte.
func TestTargetsOfCarriesEveryFieldASourceHas(t *testing.T) {
	res := &Resolution{Roles: map[Role]Source{
		RoleIssues: {
			Name:          "a-jira",
			Kind:          "jira-cloud",
			Host:          "jira.example.invalid",
			CredentialKey: "a-key",
			AccountEmail:  "someone@example.invalid",
		},
	}}
	tgs := targetsOf(res)
	if len(tgs) != 1 {
		t.Fatalf("got %d targets, want 1", len(tgs))
	}
	want := Target{
		Name:          "jira-cloud", // the KIND, deliberately, not "a-jira"
		Host:          "jira.example.invalid",
		CredentialKey: "a-key",
		Kind:          "jira-cloud",
		AccountEmail:  "someone@example.invalid",
	}
	if tgs[0] != want {
		t.Fatalf("target = %+v, want %+v", tgs[0], want)
	}
}

// TestApplyAccountEmailsIsNilSafe matches Resolution.Source's own rail: a
// failed resolution carries a nil *Resolution, and every method on it must
// answer "nothing to do" rather than panic in the situation the tool exists
// to help with.
func TestApplyAccountEmailsIsNilSafe(t *testing.T) {
	var res *Resolution
	res.applyAccountEmails(newEffective())
}

// A linked worktree outside its main clone sees neither the clone's marker
// (untracked, so never checked out) nor its root (the clone's path), and fell
// through to the user's default -- another organisation, said nowhere
// (#243). The main checkout is asked only once both have missed there.
func TestALinkedWorktreeResolvesThroughItsMainCheckout(t *testing.T) {
	base := t.TempDir()
	main := filepath.Join(base, "apple")        // under apple's root
	elsewhere := filepath.Join(base, "harness") // under no root
	linked := filepath.Join(elsewhere, "wt", "src")
	plain := filepath.Join(base, "plain")
	for _, d := range []string{main, linked, plain} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mainOf := func(dir string) string {
		if strings.HasPrefix(dir, elsewhere) {
			return main
		}
		return ""
	}
	resolve := func(t *testing.T, cwd string) *Resolution {
		t.Helper()
		r, err := rootedCatalog(t, base).Resolve(ResolveInput{
			Cwd: cwd, DefaultOrg: "beta", MainCheckout: mainOf, HomeDirectory: base,
		})
		if err != nil {
			t.Fatalf("resolve: %v", err)
		}
		return r
	}
	const via = " (main checkout of this worktree)"

	t.Run("the main checkout's root", func(t *testing.T) {
		r := resolve(t, linked)
		if r.Project != "apple" || r.Reason != "roots match"+via {
			t.Errorf("got %q (%s), want apple (roots match%s)", r.Project, r.Reason, via)
		}
	})
	t.Run("the main checkout's marker", func(t *testing.T) {
		writeFile(t, filepath.Join(main, MarkerName), `{"project":"banana"}`)
		defer os.Remove(filepath.Join(main, MarkerName))
		r := resolve(t, linked)
		if r.Project != "banana" || !strings.HasSuffix(r.Reason, via) || !strings.HasPrefix(r.Reason, MarkerName+" at ") {
			t.Errorf("got %q (%s), want banana through the main checkout's marker", r.Project, r.Reason)
		}
	})
	t.Run("the worktree's own marker still wins", func(t *testing.T) {
		writeFile(t, filepath.Join(main, MarkerName), `{"project":"banana"}`)
		defer os.Remove(filepath.Join(main, MarkerName))
		own := filepath.Join(elsewhere, "wt", MarkerName)
		writeFile(t, own, `{"project":"apple"}`)
		defer os.Remove(own)
		r := resolve(t, linked)
		if r.Project != "apple" || strings.HasSuffix(r.Reason, via) {
			t.Errorf("got %q (%s), want apple from the worktree's own marker", r.Project, r.Reason)
		}
	})
	t.Run("not a worktree falls through as before", func(t *testing.T) {
		r := resolve(t, plain)
		if r.Project != "" || r.Org != "beta" || r.Reason != "config default organisation" {
			t.Errorf("got %q/%q (%s), want the default organisation", r.Project, r.Org, r.Reason)
		}
	})
}

// The lookup itself, against a real worktree: the main checkout from inside a
// linked one, and nothing from the main checkout or outside a repository.
func TestGitMainCheckoutFindsTheCloneALinkedWorktreeBelongsTo(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	// git answers with the resolved path, and a macOS temp dir is a symlink.
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main, linked := filepath.Join(base, "main"), filepath.Join(base, "elsewhere", "linked")
	if err := os.MkdirAll(main, 0o755); err != nil {
		t.Fatal(err)
	}
	gitInit(t, main)
	cmd := exec.Command("git", "worktree", "add", "-q", linked, "-b", "x")
	cmd.Dir = main
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git worktree add: %v\n%s", err, out)
	}
	if err := os.MkdirAll(filepath.Join(linked, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ dir, want string }{
		{linked, main},
		{filepath.Join(linked, "sub"), main},
		{main, ""},
		{base, ""},
	} {
		if got := GitMainCheckout(tc.dir); got != tc.want {
			t.Errorf("GitMainCheckout(%s) = %q, want %q", tc.dir, got, tc.want)
		}
	}
}

// git answers a main checkout with symlinks resolved, and a root is written
// however its author reached the directory. A root under a symlink has to
// match the resolved path too, or a worktree of that clone falls back to the
// default organisation exactly as before #243.
func TestARootUnderASymlinkMatchesItsResolvedPath(t *testing.T) {
	real := t.TempDir()
	if err := os.MkdirAll(filepath.Join(real, "apple", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(real, "apple", "src"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := rootedCatalog(t, link).Resolve(ResolveInput{Cwd: resolved, SkipMarker: true, DefaultOrg: "beta"})
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}
	if r.Project != "apple" || r.Reason != "roots match" {
		t.Errorf("got %q (%s), want apple by roots match", r.Project, r.Reason)
	}
}

// Every rule names itself on the Resolution, and only the ones that read the
// person's own placement of a directory -- a marker, a repository file, roots
// -- call it placed. A caller deciding whether to show anything in a
// directory reads Placed, so a rule drifting out of that set (or --for
// joining it) would turn a UI on in directories nobody configured.
func TestResolveNamesTheRuleThatFired(t *testing.T) {
	base := t.TempDir()
	main := mkdir(t, base, "apple")                       // under apple's root
	elsewhere := mkdir(t, base, "harness")                // under no root
	linked := mkdir(t, elsewhere, "wt", "src")            // a linked worktree of main
	markerClone := mkdir(t, base, "pinned")               // under no root, holds a marker
	linkedPinned := mkdir(t, base, "other-harness", "wt") // a linked worktree of markerClone
	plain := mkdir(t, base, "plain")
	repoClone := t.TempDir()
	putRepoProject(t, repoClone, repoProjectBody("x", "house", ""))
	writeFile(t, filepath.Join(markerClone, MarkerName), `{"project":"banana"}`)
	mainOf := func(dir string) string {
		if strings.HasPrefix(dir, elsewhere) {
			return main
		}
		if strings.HasPrefix(dir, linkedPinned) {
			return markerClone
		}
		return ""
	}
	solo := catalogFrom(t, `{
      "schema": 2, "name": "solo",
      "sources": { "j": { "kind": "jira", "host": "jira.solo.invalid", "credentialKey": "k" } },
      "organisations": { "solo": { "roles": { "issues": "j" }, "defaults": {} } }
    }`)

	for _, tc := range []struct {
		name   string
		cat    *Catalog
		in     ResolveInput
		want   Rule
		placed bool
	}{
		{"for", rootedCatalog(t, base), ResolveInput{For: "apple", SkipMarker: true}, RuleFor, false},
		{"env", rootedCatalog(t, base), ResolveInput{EnvProject: "banana", SkipMarker: true}, RuleEnv, false},
		{"marker", rootedCatalog(t, base), ResolveInput{Cwd: markerClone, HomeDirectory: base}, RuleMarker, true},
		{"marker through the main checkout", rootedCatalog(t, base), ResolveInput{Cwd: linkedPinned, MainCheckout: mainOf, HomeDirectory: base}, RuleMarker, true},
		{"repository file", repoCatalog(t), repoIn(repoClone), RuleRepoFile, true},
		{"roots", rootedCatalog(t, base), ResolveInput{Cwd: filepath.Join(main, "src"), SkipMarker: true}, RuleRoots, true},
		{"roots through the main checkout", rootedCatalog(t, base), ResolveInput{Cwd: linked, MainCheckout: mainOf, SkipMarker: true, HomeDirectory: base}, RuleRoots, true},
		{"default project", rootedCatalog(t, base), ResolveInput{Cwd: plain, DefaultProj: "banana", SkipMarker: true}, RuleDefaultProject, false},
		{"default organisation", rootedCatalog(t, base), ResolveInput{Cwd: plain, DefaultOrg: "beta", SkipMarker: true}, RuleDefaultOrg, false},
		{"sole organisation", solo, ResolveInput{SkipMarker: true}, RuleSoleOrg, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.MkdirAll(filepath.Join(main, "src"), 0o755); err != nil {
				t.Fatal(err)
			}
			r, err := tc.cat.Resolve(tc.in)
			if err != nil {
				t.Fatalf("resolve: %v", err)
			}
			if r.Rule != tc.want || r.Rule.Placed() != tc.placed {
				t.Errorf("rule = %q placed = %v, want %q placed = %v (reason %q)", r.Rule, r.Rule.Placed(), tc.want, tc.placed, r.Reason)
			}
		})
	}
}

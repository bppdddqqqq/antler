package config

import (
	"bytes"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// suffixTermsFor derives the host terms one source contributes.
//
// The domain suffix only earns a term while it still contains a dot -- a
// personal profile's host is github.com, whose suffix is "com", and deriving a
// term from that would fire on most of the tree. A declared SharedDomain is
// skipped for the same reason one step further in: it is shared
// infrastructure, so it names nobody.
func suffixTermsFor(src Source) map[string]bool {
	terms := map[string]bool{}
	if src.Public {
		// Public is legal only for a host that IS its registrable domain
		// (gitlab.com), or one whose organisation-bearing label is carved off
		// into SharedDomain. A host with an unshared, organisation-bearing
		// label marked public anyway -- code.acme-corp.example -- still names
		// somebody, so the host term is kept; only the suffix, which is what
		// Public was trying to exempt, is dropped.
		if strings.Count(src.Host, ".") <= 1 || src.SharedDomain != "" {
			return terms
		}
		terms[src.Host] = true
		return terms
	}
	terms[src.Host] = true
	i := strings.Index(src.Host, ".")
	if i < 0 {
		return terms
	}
	suffix := src.Host[i+1:]
	if !strings.Contains(suffix, ".") || suffix == src.SharedDomain {
		return terms
	}
	terms[suffix] = true
	return terms
}

// termsOfProfile derives the forbidden terms one confidential profile
// contributes: profileTerms without the names, which a private tree carries in
// its marketplace on purpose (see profileTerms).
//
// Extracted from confidentialTerms (which was itself extracted from
// TestNoCompanySpecificValueInGoSource) so #93's per-profile assertion --
// every confidential profile contributes at least one term -- has something
// to call.
func termsOfProfile(t *testing.T, d *Document) []term {
	t.Helper()
	terms, err := profileTerms(d, profileLabel("profile", d), false)
	if err != nil {
		t.Fatal(err)
	}
	return terms
}

// confidentialTerms derives the forbidden terms from every confidential
// profile the binary ships.
//
// #93: the old floor was `confidential < 2`, which meant deleting an
// organisation's profile -- the documented way to remove it -- broke this
// test the moment only one was left. What that floor was actually reaching
// for, a profile silently contributing nothing, is termsOfProfile's own
// per-profile assertion now; this just requires at least one profile to have
// something to look for at all.
func confidentialTerms(t *testing.T) []term {
	t.Helper()
	docs := shippedProfiles(t)
	var terms []term
	confidential := 0
	for _, d := range docs {
		if !d.Confidential {
			continue
		}
		confidential++
		terms = append(terms, termsOfProfile(t, d)...)
	}
	if confidential < 1 {
		t.Fatalf("no confidential profile contributed terms; %v holds none, "+
			"and the scanner has nothing to look for", shippedProfileDirs())
	}
	terms = distinctTerms(terms)
	if len(terms) < 6 {
		t.Fatalf("only derived %d terms to look for", len(terms))
	}
	return terms
}

// plantedTerm is a value a test plants, matched as an identifier.
func plantedTerm(v string) term {
	return term{value: v, from: "planted", kind: "term", n: 1, re: boundedTerm(v, false)}
}

// The generalisation boundary: no company-specific value lives in Go source.
// Hostnames, project keys, repo names, field names and the product description
// are all profile data, so a second organisation supplies a profile and nothing
// else. This walks the tree rather than trusting review.
func TestNoCompanySpecificValueInGoSource(t *testing.T) {
	// Derived from EVERY confidential profile the binary ships, so the check
	// cannot go stale when a profile changes -- and cannot pass by forgetting
	// to list something.
	//
	// Every, not just the first: the moment the repo shipped a second organisation,
	// deriving from one of them would have left the other's hosts, credential
	// keys and repositories free to appear in Go source uncaught. Document's
	// own Confidential flag has promised exactly this in its doc comment since
	// it was added; this is that promise being kept.
	terms := confidentialTerms(t)

	hits, err := scanTreeFor(filepath.Join("..", ".."), terms)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) > 0 {
		t.Fatalf("company-specific values outside the owned folder (each hit names the term's "+
			"profile and number, never the term):\n  %s", strings.Join(hits, "\n  "))
	}
}

// Skill files allowed to name the organisation: the organisation tier.
//
// Everything outside it is the tool tier or the process tier, and both promise
// to name none. CLAUDE.md says of skills/antler/ that it "names no organisation --
// that is checkable with a grep and worth checking", and of the process skills
// that a host or a branch prefix appearing in one "is the signal it is reaching
// for the wrong tier". Neither promise was checked by anything, and the tool
// tier had already broken it: skills/antler/SKILL.md handed out a shipped
// organisation's Keychain service name in its re-add-your-token snippet.
//
// Deny by default, the same polarity as dev/mkfixture.py: a skill added
// tomorrow is checked tomorrow.
//
// AGENTS.md is scanned as the tool tier it mirrors. It was exempt while its
// examples were one organisation's own -- its second paragraph said so -- and
// D4 of the skills-tiering design keeps it one file for the counting rail's
// sake, so it could not be split into tiers instead. Its examples are
// placeholders now, which makes it what skills/antler/ is: a file that promises
// to name no organisation, and one more place that promise is checked.
//
// The organisation tier is a PLACE: plugins/org-<organisation>/skills/. It was a
// seven-entry list of directory names under skills/, pinned by count, because
// qa-testng-conventions is named for a repository and no organisation-prefix rule would
// have caught it. Moving the tier into its own plugin (#167) makes the place the
// rule: a skill is organisation-tier because of where it lives, and the list is
// gone rather than kept in step with the tree.
//
// Everything else under skills/ is still the tool or process tier, and a
// plugin's MANIFEST under plugins/ is the tool tier too -- a marketplace listing
// is read before anything is installed.
func organisationSkill(rel string) bool {
	parts := strings.Split(rel, "/")
	return len(parts) >= 4 && parts[0] == "plugins" &&
		strings.HasPrefix(parts[1], "org-") && parts[2] == "skills"
}

// Fixtures the scanner deliberately does not read, each with the reason and
// with what would end the exemption. Asserted at an exact length by
// TestTheExemptionListIsExactlyWhatWasDecided, so a new one cannot be added
// without that test failing and someone writing down why.
//
// A directory earns a place here only when its company values are DERIVED --
// the output of a shipped profile -- never when someone typed one in.
//
// There was a second entry, the fixtures root itself: the Python TUI's
// --fixtures corpus, recorded traffic whose ticket keys were one
// organisation's. It had no Go consumer and could not be regenerated, so it
// was deleted rather than neutralised, and the two root files that are read
// (pr_diff.json, replay-keys.json) carry no company value -- so the root is
// scanned like everything else now.
var exemptFixtures = []struct {
	path      string // relative to the repo root, slash-separated; a path.Match pattern
	recursive bool
	why       string
}{
	{"tests/fixtures/org-*", true,
		"The owned unit of a shipped organisation: goldens that ARE that " +
			"organisation's output, one folder per organisation, named " +
			"org-<organisation> like its plugin. Deleting its profile and " +
			"this folder together removes the organisation from the repo, " +
			"and both are overlay paths (dev/path-classes.txt), so the " +
			"public tree has neither. TestEveryOwnedFixtureFolderBelongsToAShippedOrganisation " +
			"stops a folder being named org-anything to switch the check off."},
}

// exemptFixture reports whether a repo-relative fixture path is on the list
// above. An entry is a path.Match pattern, matched against as many leading
// segments of the path as it has.
func exemptFixture(rel string) bool {
	segments := strings.Split(rel, "/")
	for _, e := range exemptFixtures {
		n := strings.Count(e.path, "/") + 1
		if e.recursive {
			if len(segments) >= n {
				if ok, _ := path.Match(e.path, strings.Join(segments[:n], "/")); ok {
					return true
				}
			}
			continue
		}
		if ok, _ := path.Match(e.path, path.Dir(rel)); ok {
			return true
		}
	}
	return false
}

// scanTreeFor walks a tree for any of the given terms: every .go file, every
// .txt and .json fixture under tests/fixtures that is not exempt, every file
// under skills/, every file under plugins/ outside the organisation tier, every plugin
// manifest under .claude-plugin/, every example under examples/, and AGENTS.md.
//
// The fixtures were the other half of the boundary. A golden is Go source's
// expectation written down somewhere the compiler cannot see, so a profile
// value in one is the same defect as a profile value in a constant --
// the group-help golden said so about itself, in its own comment, and handed
// the problem here.
//
// Extracted so it can be pointed at a planted tree and shown to bite. A
// passing enforcement test is worth nothing until you have seen it fail.
//
// A term is matched by boundedTerm's rule, and a hit names where the term came
// from, never the term (term.where).
func scanTreeFor(root string, terms []term) ([]string, error) {
	var hits []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			switch info.Name() {
			case "profiles":
				// examples/profiles is the one that names nobody, and is
				// held to it; see scannable.
				if rel, err := filepath.Rel(root, path); err == nil && filepath.ToSlash(rel) == "examples/profiles" {
					return nil
				}
				return filepath.SkipDir
			case ".git", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !scannable(root, path) {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		lower := bytes.ToLower(body)
		for _, tm := range terms {
			if tm.in(body, lower) {
				hits = append(hits, path+": "+tm.where())
			}
		}
		return nil
	})
	return hits, err
}

// scannable decides whether one file is read for terms.
//
// Test files are walked too. Exempting them was the other half of the
// credentialKey hole, and the larger half: adding the term alone changed
// nothing, because all five credential-key uses were in _test.go files.
// Dropping the skip found seven hits across six files, four of which were
// project keys and a field name that had nothing to do with credentials. A
// test file is Go source; if a company value cannot live in one, the check has
// to be able to see it. The same argument is what brings the fixtures in.
func scannable(root, file string) bool {
	if strings.HasSuffix(file, ".go") {
		return true
	}
	if !strings.HasSuffix(file, ".txt") && !strings.HasSuffix(file, ".json") &&
		!strings.HasSuffix(file, ".md") {
		return false
	}
	rel, err := filepath.Rel(root, file)
	if err != nil {
		return false
	}
	rel = filepath.ToSlash(rel)
	// The plugin manifests are the first thing a teammate's harness reads,
	// before a single file is installed, and a marketplace is how someone who
	// is not in this organisation gets the toolchain at all. So they are the
	// tool tier by definition: no organisation-tier allowance here.
	if strings.HasPrefix(rel, ".claude-plugin/") {
		return true
	}
	// The harness-neutral mirror of the tool tier; see organisationSkill.
	if rel == "AGENTS.md" {
		return true
	}
	if strings.HasPrefix(rel, "skills/") {
		return !organisationSkill(rel)
	}
	if strings.HasPrefix(rel, "plugins/") {
		return !organisationSkill(rel)
	}
	// The example profiles a stranger imports and edits: placeholders and
	// public services only, so the first file anyone outside an organisation
	// copies cannot carry that organisation's host, key or repository.
	if strings.HasPrefix(rel, "examples/") {
		return true
	}
	if !strings.HasPrefix(rel, "tests/fixtures/") {
		return false
	}
	return !exemptFixture(rel)
}

// The exemption list is the one place a company value can still hide, so its
// length is pinned. Growing it is allowed -- some of these will outlive
// the Python implementation -- but only by editing this number, which is where someone has to
// justify the entry.
func TestTheExemptionListIsExactlyWhatWasDecided(t *testing.T) {
	if len(exemptFixtures) != 1 {
		t.Fatalf("the exemption list is %d entries, not the 1 that was decided", len(exemptFixtures))
	}
	for _, e := range exemptFixtures {
		if e.why == "" {
			t.Errorf("%s is exempt with no reason recorded", e.path)
		}
	}
}

// The owned fixture folders are a place too, and the same argument holds:
// every tests/fixtures/org-<organisation> must name an organisation a shipped
// profile declares, or a folder named org-anything would exempt whatever is
// put in it.
func TestEveryOwnedFixtureFolderBelongsToAShippedOrganisation(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join("..", "..", "tests", "fixtures", "org-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(dirs) == 0 {
		t.Skip("no tests/fixtures/org-<organisation>/ in this tree: nothing is exempt")
	}
	docs := shippedProfiles(t)
	orgs := map[string]bool{}
	for _, d := range docs {
		for name := range d.Organisations {
			orgs[name] = true
		}
	}
	for _, dir := range dirs {
		org := strings.TrimPrefix(filepath.Base(dir), "org-")
		if !orgs[org] {
			t.Errorf("%s is not org-<organisation> for a shipped organisation", filepath.ToSlash(dir))
		}
	}
}

// A place is only a rule if nothing can be put there casually. So every
// directory under plugins/ must be org-<organisation> for an organisation a
// SHIPPED profile declares, and must carry skills: a plugins/org-anything added
// to exempt a file would otherwise switch the check off with no edit to this
// test at all.
func TestEveryOrganisationPluginBelongsToAShippedOrganisation(t *testing.T) {
	docs := shippedProfiles(t)
	orgs := map[string]bool{}
	for _, d := range docs {
		for name := range d.Organisations {
			orgs[name] = true
		}
	}
	dirs, err := os.ReadDir(filepath.Join("..", "..", "plugins"))
	if err != nil {
		t.Fatalf("plugins/ is missing: %v", err)
	}
	if len(dirs) == 0 {
		t.Fatal("plugins/ is empty; the organisation tier has nowhere to live")
	}
	for _, d := range dirs {
		name := d.Name()
		org, ok := strings.CutPrefix(name, "org-")
		if !d.IsDir() || !ok || !orgs[org] {
			t.Errorf("plugins/%s is not org-<organisation> for a shipped organisation (%v)", name, orgs)
			continue
		}
		skills, err := os.ReadDir(filepath.Join("..", "..", "plugins", name, "skills"))
		if err != nil || len(skills) == 0 {
			t.Errorf("plugins/%s carries no skills: %v", name, err)
		}
	}
}

// The scanner is shown to bite, by planting each kind of company value in a
// throwaway tree rather than trusting that the real one comes back clean.
//
// The credential-key case is the one that matters: it was uncaught for the
// whole life of the boundary test, and adding it to the derived terms alone
// still caught nothing, because the walk skipped the very files it lived in.
//
// The values are synthetic, in the shapes a profile carries, so the test runs
// in a tree that ships no profile -- the public one -- rather than skipping
// there: it is the scanner that is under test, not a profile.
func TestTheBoundaryScannerActuallyBites(t *testing.T) {
	const (
		host       = "jira.acme-corp.example"
		credential = "acme-jira-pat"
		field      = "Acme Release Train"
	)
	for _, tc := range []struct {
		name, term, file string
		want             int
	}{
		{"credential key in a test file", credential, "leak_test.go", 1},
		{"credential key in production source", credential, "leak.go", 1},
		{"hostname in production source", host, "host.go", 1},
		// pkg/ is the public API, and the one tree that leaves this repository
		// for an app's: a value there travels furthest of all (#260's D11).
		{"hostname in pkg source", host, "pkg/x/x.go", 1},
		// The fixtures half. A widened scanner that never bites on the new
		// file types would pass every one of the cases above and enforce
		// nothing at all where the values actually were.
		{"field name in a golden", field, "tests/fixtures/log/one.txt", 1},
		{"hostname in a fixture config", host, "tests/fixtures/config/c.json", 1},
		// And the exemptions, which are only worth writing down if they are
		// the reason a planted value is NOT reported.
		{"the owned folder is exempt", host, "tests/fixtures/org-acme/whoami-roles.txt", 0},
		{"a folder not named org- is no owned folder", host, "tests/fixtures/acme/whoami-roles.txt", 1},
		// tests/fixtures/help was exempt here until the two values in it that
		// no config could reach -- the product description and the
		// always-shown field label -- stopped being unreachable: the corpus is
		// captured from the binary under tests/fixtures/profiles/example.json
		// now, so both are the fixture's own. A planted value in one is
		// reported, which is the whole point of having dropped the exemption.
		{"the regenerated help corpus is no longer exempt", field, "tests/fixtures/help/issue.txt", 1},
		{"a .json fixture below the root is scanned too", field, "tests/fixtures/tui/wrap-cases.json", 1},
		// The root lost its exemption with the corpus that needed it.
		{"the fixtures root itself is scanned", field, "tests/fixtures/pr_diff.json", 1},
		{"a new subdirectory is scanned", host, "tests/fixtures/new/x.txt", 1},
		// The skills half. This is where the live defect was -- a credential
		// key in the tool tier -- so a planted one has to be reported in each
		// tier that promises to carry none.
		{"credential key in the tool tier", credential, "skills/antler/SKILL.md", 1},
		{"hostname in a process skill", host, "skills/reviewing-a-pull-request/SKILL.md", 1},
		{"a reference file counts too", host, "skills/antler/references/hosts.md", 1},
		// The organisation tier moved into its own plugin (#167). skills/ is
		// the tool and process tiers now, whatever a directory there is named.
		{"an org-named skill under skills/ is not exempt", host, "skills/org-acme/SKILL.md", 1},
		{"the organisation tier is allowed to name it", host, "plugins/org-acme/skills/org-acme/SKILL.md", 0},
		{"a reference file in the tier is exempt too", host, "plugins/org-acme/skills/acme-notes/references/x.md", 0},
		{"an organisation plugin's manifest is scanned", host, "plugins/org-acme/.claude-plugin/plugin.json", 1},
		{"a plugin that is not an organisation's gets no allowance", host, "plugins/other/skills/x/SKILL.md", 1},
		// The plugin manifests. These travel further than anything else here:
		// a marketplace is how someone outside this organisation gets the
		// toolchain, and its harness reads the description before anything
		// else is installed. There is deliberately no organisation-tier
		// allowance for them, and none should be added.
		{"hostname in the plugin manifest", host, ".claude-plugin/plugin.json", 1},
		{"credential key in the marketplace manifest", credential, ".claude-plugin/marketplace.json", 1},
		// AGENTS.md mirrors the tool tier and is held to its promise.
		{"the agent-facing mirror is scanned", credential, "AGENTS.md", 1},
		// The example profiles are what a stranger copies first, so an
		// organisation's value in one travels as far as a marketplace's.
		// They sit in a directory named profiles, which the walk otherwise
		// skips as the shipped organisations' own.
		{"an example profile is scanned", host, "examples/profiles/x.json", 1},
		{"a credential key in an example profile", credential, "examples/profiles/x.json", 1},
		{"another profiles directory is still skipped", host, "profiles/x.json", 0},
		// Only skills/, tests/fixtures/, examples/ and AGENTS.md gained .md and friends.
		// Prose elsewhere describes a repo that ships an organisation's
		// profile, which README.md and CLAUDE.md both do on purpose.
		{"documentation is not scanned", host, "docs/antler.md", 0},
		{"the repo's own README is not scanned", host, "README.md", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, filepath.FromSlash(tc.file))
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			body := "package x\n\nconst leaked = \"" + tc.term + "\"\n"
			if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			hits, err := scanTreeFor(dir, []term{plantedTerm(tc.term)})
			if err != nil {
				t.Fatal(err)
			}
			if len(hits) != tc.want {
				t.Fatalf("planted %q in %s and the scanner found %d hits, want %d: %v",
					tc.term, tc.file, len(hits), tc.want, hits)
			}
		})
	}
}

// TestASharedDomainYieldsNoSuffixTerm is the direct test of the derivation:
// TestTheBoundaryScannerActuallyBites' table plants terms rather than
// deriving them, so it cannot exercise suffixTermsFor on its own.
func TestASharedDomainYieldsNoSuffixTerm(t *testing.T) {
	src := Source{
		Name: "s", Kind: "jira-cloud",
		Host: "acme.atlassian.net", CredentialKey: "k",
		SharedDomain: "atlassian.net",
	}
	terms := suffixTermsFor(src)
	if terms["atlassian.net"] {
		t.Fatal("derived the shared domain as a forbidden term; it appears in " +
			"ordinary comments and would get the whole check switched off")
	}
	if !terms["acme.atlassian.net"] {
		t.Fatal("stopped deriving the site itself, which DOES name the organisation")
	}
}

// A confidential profile has to actually carry the values the scanner derives
// its terms from, or TestNoCompanySpecificValueInGoSource passes because there
// is nothing to find: a description and at least one source its default
// organisation reaches.
func TestEveryConfidentialProfileCarriesItsCompanySpecifics(t *testing.T) {
	for _, d := range shippedProfiles(t) {
		if !d.Confidential {
			continue
		}
		c := builtin()
		if err := applyDocument(c, d); err != nil {
			t.Fatal(err)
		}
		if c.Description == "" {
			t.Errorf("profile %s supplies no description", d.Name)
		}
		if len(c.Targets) == 0 {
			t.Errorf("profile %s's default organisation reaches no source", d.Name)
		}
	}
}

// TestVersionIsExcludedFromTermDerivation pins that a source's product release
// is NOT a confidential term.
//
// A version is a number an operator reads off a server -- 11.2.1, 10.4 -- and
// it names no organisation. Deriving one as a forbidden term would make the
// scanner fire on go.mod, on every changelog, and on this file, which is how a
// boundary test gets switched off.
//
// The assertion is shape-based on purpose. Naming a specific string would pass
// the day somebody derives a DIFFERENT version field, which is the failure
// mode this whole phase adds a version field to invite.
func TestVersionIsExcludedFromTermDerivation(t *testing.T) {
	bare := regexp.MustCompile(`^\d+(\.\d+)+$`)
	for _, tm := range confidentialTerms(t) {
		if bare.MatchString(tm.value) {
			t.Errorf("%s is a bare version number; it names no organisation and would fire on go.mod", tm.where())
		}
	}
}

// TestAPinnedProfileStillYieldsItsOtherTerms is the other half: excluding the
// version must not become excluding the source. A profile that pins a version
// still has a host, a credential key and repositories that name the
// organisation, and all of them must stay caught.
func TestAPinnedProfileStillYieldsItsOtherTerms(t *testing.T) {
	src := Source{
		Kind: "jira", Host: "jira.acme.invalid", CredentialKey: "acme-jira-pat",
		Contract: "jira-dc-11", Version: "11.2.1",
	}
	terms := suffixTermsFor(src)
	if len(terms) == 0 {
		t.Fatal("a private host yielded no suffix terms at all")
	}
	for term := range terms {
		if term == "11.2.1" || term == "jira-dc-11" {
			t.Errorf("term %q was derived from the version axis; neither names an organisation", term)
		}
	}
	if !terms["jira.acme.invalid"] {
		t.Error("the host must still be derived; excluding the version must not exclude the source")
	}
}

// TestTheOrganisationsOwnSubdomainStaysForbidden is the other half of
// SharedDomain, and the half that is easy to lose.
//
// Declaring `sharedDomain: "atlassian.net"` stops the scanner deriving that
// suffix, which would otherwise fire on every ordinary comment about Atlassian
// Cloud. The tempting alternative is `public: true`, and it is wrong: public
// says the WHOLE host names nobody, which is true of gitlab.com and false of
// <org>.atlassian.net -- the subdomain names the organisation.
//
// So this pins both directions at once. Get it wrong and either the check
// fires on everything, or it stops seeing an organisation's own host.
func TestTheOrganisationsOwnSubdomainStaysForbidden(t *testing.T) {
	src := Source{
		Kind: "jira", Host: "acme.atlassian.net", CredentialKey: "acme-token",
		SharedDomain: "atlassian.net",
	}
	terms := suffixTermsFor(src)
	if terms["atlassian.net"] {
		t.Error("the shared suffix was derived; it would fire on every comment about Cloud")
	}
	if !terms["acme.atlassian.net"] {
		t.Error("the organisation's own host is no longer a forbidden term, which is the check switched off")
	}
}

// TestNoShippedCloudSourceIsMarkedPublic closes the gap the test above leaves.
//
// That one proves the MECHANISM distinguishes a shared suffix from an
// organisation's own subdomain. It says nothing about which of the two a
// shipped profile actually used -- and swapping `sharedDomain` for `public` on
// a Cloud source passes every other test in this file while silently switching
// the check off for that organisation's host.
//
// It was tried, to be sure: replacing sharedDomain with public on both
// shipped Cloud sources left the whole config suite green.
//
// The rule is a property of the host, not of a list: a multi-tenant host whose
// SUBDOMAIN names the tenant is never public, whatever else is true of it.
func TestNoShippedCloudSourceIsMarkedPublic(t *testing.T) {
	docs := shippedProfiles(t)
	checked := 0
	for _, d := range docs {
		for name, src := range d.Sources {
			host := strings.ToLower(src.Host)
			// A host whose own subdomain identifies the tenant. Atlassian
			// Cloud is the case that exists; the shape is what matters.
			if !strings.HasSuffix(host, ".atlassian.net") {
				continue
			}
			checked++
			if src.Public {
				t.Errorf("profile %s source %q is at %s and marked public, which stops the scanner "+
					"deriving the organisation's own host as a forbidden term. It wants sharedDomain "+
					"instead: the suffix is shared, the subdomain is not", d.Name, name, src.Host)
			}
			if src.SharedDomain == "" {
				t.Errorf("profile %s source %q is at %s and declares no sharedDomain, so the scanner "+
					"derives %q and fires on every ordinary comment about Cloud",
					d.Name, name, src.Host, "atlassian.net")
			}
		}
	}
	if checked == 0 {
		t.Skip("no shipped profile declares an Atlassian Cloud source; nothing to check")
	}
}

// Public is legal only for a host that names nobody: one whose whole host IS
// its registrable domain (gitlab.com, api.github.com's parent). A host with an
// organisation-bearing label -- code.acme-corp.example -- marked public would
// drop both the host and its suffix from the forbidden set, which is a harder
// switch-off than SharedDomain and was guarded for Cloud alone.
func TestAConfidentialHostWithAnOrganisationLabelMayNotBePublic(t *testing.T) {
	docs := shippedProfiles(t)
	for _, d := range docs {
		if !d.Confidential {
			continue
		}
		for name, src := range d.Sources {
			if !src.Public {
				continue
			}
			if labels := strings.Count(src.Host, "."); labels > 1 && src.SharedDomain == "" {
				t.Errorf("profile %s source %q is at %s and marked public, but that host has a "+
					"subdomain that names somebody; use sharedDomain for the shared part instead",
					d.Name, name, src.Host)
			}
		}
	}
}

// The scanner must bite on a public-marked private host, not merely on the
// profile as shipped. Plant one and require the derivation to keep the host.
func TestMarkingAPrivateHostPublicDoesNotSilenceItsTerms(t *testing.T) {
	src := Source{Host: "code.acme-corp.example", Public: true}
	terms := suffixTermsFor(src)
	if !terms["code.acme-corp.example"] {
		t.Fatal("a public flag on a host with an organisation label dropped the host term")
	}
}

// #93: deleting an organisation's profile is the documented way to remove it,
// and the check that protects that story must not fail the moment one is left.
// What the old `< 2` was reaching for -- a profile silently contributing
// nothing -- is asserted per profile instead.
func TestEveryConfidentialProfileContributesAtLeastOneTerm(t *testing.T) {
	docs := shippedProfiles(t)
	confidential := 0
	for _, d := range docs {
		if !d.Confidential {
			continue
		}
		confidential++
		if n := len(termsOfProfile(t, d)); n == 0 {
			t.Errorf("profile %s contributed no terms; the scanner would not notice its values in Go source", d.Name)
		}
	}
	if confidential < 1 {
		t.Fatal("no confidential profile is shipped; the scanner has nothing to look for")
	}
}

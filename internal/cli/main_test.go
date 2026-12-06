package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// The test binary must not read the developer's own configuration.
//
// This is not tidiness. config.Discover always loads UserProfileDir(), which is
// $XDG_CONFIG_HOME/antler/profiles (else ~/.config/antler/profiles), and there is no
// flag or variable that suppresses it -- $ANTLER_PROFILE_PATH only ADDS
// directories. So every test that pins config, context, whoami, a group help or
// an export golden was really pinning "the shipped profile, plus whatever
// profiles this machine happens to have".
//
// That went unnoticed while exactly one profile existed anywhere. Installing a
// second one -- which is the whole point of the plugin system, and what issue
// #32 asks for -- broke SEVEN tests in this package at once, none of which
// mentions a profile: two organisations make resolution ambiguous, so every
// golden captured under "sole organisation" drifts. The failure names a golden
// and says nothing about the file in the home directory that caused it.
//
// Pointing $XDG_CONFIG_HOME at an empty directory for the whole package fixes
// it in one place rather than in each test, and it fixes the tests that do not
// exist yet too. A test that wants a user config still sets $ANTLER_CONFIG, which
// is read separately and overrides; a test that wants extra profiles still sets
// $ANTLER_PROFILE_PATH.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "antler-test-config")
	if err != nil {
		panic(err)
	}
	os.Setenv("XDG_CONFIG_HOME", dir)
	// Install the suite's own profiles into that empty home, the way
	// install.sh does with `antler profile import` (#258). They are the
	// neutral fixtures under tests/fixtures/profiles/suite/, never the
	// checkout's profiles/: the suite has to pass in a tree with no
	// organisation in it (dev/check-public-tree.sh), so what it runs as by
	// default cannot be one. The user profile directory is read FIRST, so a
	// test that adds a fixture profile with $ANTLER_PROFILE_PATH still sees
	// these beside it. A test that pins the shipped profile's own output calls
	// withShippedProfiles instead.
	testMainProfileDir = filepath.Join(dir, "antler", "profiles")
	if err := installSuiteProfiles(testMainProfileDir); err != nil {
		panic(err)
	}
	// Belt and braces: a stale value from the developer's shell would
	// otherwise add profile directories this package's goldens know nothing
	// about, the same way the home directory did.
	os.Setenv("ANTLER_PROFILE_PATH", "")
	// And name the organisation the package's tests run as.
	//
	// The suite installs more than one, so "whichever organisation there is"
	// stopped being a question resolution can answer: every test that reaches
	// a source -- a config merge, a whoami, a --json model -- would otherwise
	// refuse as ambiguous, for a reason that has nothing to do with what it
	// was testing.
	//
	// A test whose subject IS resolution clears this itself, and says so. That
	// is the one thing this must not hide, so it is set here rather than
	// inside a helper several tests share without seeing.
	os.Setenv("ANTLER_PROJECT", "house")
	// And keep the state directory out of the developer's home: `context
	// --init` records the clone it pins there, and a test that pins one would
	// otherwise add a temporary directory to this machine's real registry.
	// A test that reads or writes state still names its own file.
	os.Setenv("ANTLER_STATE", filepath.Join(dir, "state", "seen.json"))
	// And the configuration an unbound credential is judged by (#289): the
	// account's real home, which the environment cannot move -- so nothing
	// above can move it either, and a test must never read the developer's.
	// An empty home vouches for nothing; a test that needs it to vouch puts
	// its own profiles under one.
	config.SetTrustedHomeForTest(filepath.Join(dir, "trusted-home"))
	code := m.Run()
	os.RemoveAll(filepath.Clean(dir))
	os.Exit(code)
}

// testMainProfileDir is the user profile directory TestMain installed the
// suite's profiles into, which withShippedProfiles swaps for this test.
var testMainProfileDir string

// suiteProfileDir is tests/fixtures/profiles/suite: what TestMain installs.
func suiteProfileDir() string {
	return filepath.Join(checkoutRoot, "tests", "fixtures", "profiles", "suite")
}

// checkoutRoot is this checkout's top, made absolute when the package is
// initialised -- before TestMain or any test can t.Chdir. Resolved later, a
// relative "../.." follows the test's working directory instead:
// TestContextGoldens moves away from any marker first, so its cases for the
// shipped organisation looked for profiles/ in a temporary directory and
// skipped as if the tree held no organisation.
var checkoutRoot = func() string {
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		panic(err)
	}
	return dir
}()

// shippedProfileDir is the checkout's profiles/ directory, which holds the
// organisations this repository ships. Only withShippedProfiles and the
// tests that pin those organisations' own output read it; a public tree has
// no file in it.
func shippedProfileDir() string {
	return filepath.Join(checkoutRoot, "profiles")
}

// installSuiteProfiles copies the suite's profiles into dest, the way
// TestMain installs them into its home.
func installSuiteProfiles(dest string) error {
	return copyProfiles(suiteProfileDir(), dest)
}

// ownedOrganisation is one shipped organisation whose own output this
// checkout holds as goldens: tests/fixtures/org-<name>/.
type ownedOrganisation struct {
	name string // the organisation, as the folder after "org-" names it
	dir  string // the folder, absolute
}

// ownedOrganisations is every tests/fixtures/org-<name>/ folder, in name
// order. Each is an overlay path (dev/path-classes.txt), like profiles/: the
// goldens in it ARE that organisation's output -- `antler context` resolving
// it, `antler config`'s effective view, `antler whoami`'s rows -- so they go
// with its profile. The tests that grade them find the organisation here, by
// the folder's name, rather than spelling it: a test file is public, and a
// public file names no organisation. A tree without such a folder -- the
// public one -- skips them, saying where it looked.
func ownedOrganisations(t *testing.T) []ownedOrganisation {
	t.Helper()
	out := ownedOrganisationsOrNone(t)
	if len(out) == 0 {
		t.Skipf("no %s in this tree: an organisation's own goldens go with its profile",
			filepath.Join(checkoutRoot, "tests", "fixtures", "org-<organisation>"))
	}
	return out
}

// ownedOrganisationsOrNone is ownedOrganisations for a test that has other
// cases to run when there is none.
func ownedOrganisationsOrNone(t *testing.T) []ownedOrganisation {
	t.Helper()
	root := filepath.Join(checkoutRoot, "tests", "fixtures")
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var out []ownedOrganisation
	for _, e := range entries {
		if name, ok := strings.CutPrefix(e.Name(), "org-"); ok && e.IsDir() && name != "" {
			out = append(out, ownedOrganisation{name: name, dir: filepath.Join(root, e.Name())})
		}
	}
	return out
}

// withShippedProfiles swaps the TestMain home's profiles for the checkout's
// profiles/*.json for this test, restoring them in t.Cleanup, and sets
// ANTLER_PROJECT to org unless it is "". It skips the test when profiles/
// holds none: the goldens that need them are those organisations' own output
// and go with them, so a public tree has neither. Safe because no test in
// internal/cli is parallel.
func withShippedProfiles(t *testing.T, org string) {
	t.Helper()
	if found, _ := filepath.Glob(filepath.Join(shippedProfileDir(), "*.json")); len(found) == 0 {
		t.Skipf("no profile in %s; the goldens of the organisations it would hold go with them", shippedProfileDir())
	}
	home := testMainProfileDir
	if err := replaceProfiles(home, shippedProfileDir()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := replaceProfiles(home, suiteProfileDir()); err != nil {
			t.Errorf("restoring the suite profiles in %s: %v", home, err)
		}
	})
	if org != "" {
		t.Setenv("ANTLER_PROJECT", org)
	}
}

// replaceProfiles empties dest of *.json and copies src's into it.
func replaceProfiles(dest, src string) error {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() && filepath.Ext(e.Name()) == ".json" {
			if err := os.Remove(filepath.Join(dest, e.Name())); err != nil {
				return err
			}
		}
	}
	return copyProfiles(src, dest)
}

// copyProfiles copies every *.json directly under src into dest.
func copyProfiles(src, dest string) error {
	if err := os.MkdirAll(dest, 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(src, e.Name()))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dest, e.Name()), raw, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// The isolation above is invisible: delete TestMain and every test still
// passes on a machine with no extra profiles, then fails on one that has some.
// This makes its absence a failure here instead, where the message says what
// is wrong.
func TestTheTestBinaryCannotSeeTheDevelopersProfiles(t *testing.T) {
	dir := config.UserProfileDir()
	if dir == "" {
		t.Fatal("no user profile directory at all; config.Discover would skip it silently")
	}
	home, err := os.UserHomeDir()
	if err == nil && strings.HasPrefix(dir, filepath.Join(home, ".config")) {
		t.Fatalf("the test binary is reading %s -- a profile installed there changes goldens "+
			"in tests that never mention one. See TestMain.", dir)
	}
	// It holds exactly the suite's profiles, which TestMain installed --
	// anything else in it is something the goldens would pin by accident.
	want, _ := os.ReadDir(suiteProfileDir())
	got, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("TestMain installed no profiles into %s: %v", dir, err)
	}
	if len(got) != len(want) {
		t.Errorf("%s holds %d entries, want the suite's %d profiles", dir, len(got), len(want))
	}
}

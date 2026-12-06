package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `antler config`'s output is a contract, and the sources/organisations/projects
// migration is the thing most likely to break it silently.
//
// The profile's `config` block is what fills the effective view, so moving that
// block under an organisation's `defaults` -- which is what schema 2 does --
// reroutes every value in this output through new code. A reordered key or a
// dropped section would still be valid JSON and would still look plausible.
//
// These goldens were captured from the schema-1 tree at 8c69696, BEFORE the
// migration, precisely so they can fail. A golden captured afterwards would
// only pin whatever the migration happened to produce.
//
// Two fixtures, because they exercise different halves:
//
//   - profile-only: no user file at all, so the output is the profile's own
//     block and nothing else.
//   - user-merge: a user file that overrides some keys and omits others. This
//     pins the per-key merge AND the key ordering.
//
// The ordering claim here used to be the opposite, and wrong: it said `notif`
// sorts EARLIER in the merged view because the user file mentions it, and
// called that "the part a re-implementation is most likely to lose". The golden
// agreed with it, because the golden was captured from the Go tree rather than
// from the Python implementation. Python's load_config does `cfg = dict(BUILTIN)` and then
// `cfg.setdefault(section, {}).update(values)`, and a dict update keeps a
// key where it already sat -- so `notif` stays in the BUILT-IN's position, and
// only a section the built-in never declared is appended at the end. A golden
// captured from the implementation it is meant to grade can only ever agree
// with it; this one then carried a comment explaining why the divergence was
// correct. Both are fixed, and `config user-file` in dev/parity-cases.json now
// grades this against Python where it cannot drift again.
func TestConfigOutputSurvivesTheProfileMigration(t *testing.T) {
	for _, o := range ownedOrganisations(t) {
		for _, tc := range []struct {
			name   string
			input  string // fixture holding the user config, "" for none
			golden string
		}{
			{"profile-only", "", "config-profile-only"},
			{"user-merge", "user-merge-input.json", "config-user-merge"},
		} {
			t.Run(o.name+"/"+tc.name, func(t *testing.T) {
				configOutputCase(t, o, tc.input, tc.golden)
			})
		}
	}
}

// configOutputCase is one of TestConfigOutputSurvivesTheProfileMigration's
// cases, against the goldens in o's owned folder.
func configOutputCase(t *testing.T, o ownedOrganisation, input, golden string) {
	t.Helper()
	// The goldens are a shipped organisation's own effective view, so this
	// runs against the shipped profiles and goes with them. The repo ships
	// more than one organisation, so "whichever one there is" is no longer a
	// question with an answer; this test is about the config merge, not about
	// resolution, so withShippedProfiles names the organisation through
	// ANTLER_PROJECT rather than a config key, and the "no user file at all"
	// case stays exactly that.
	withShippedProfiles(t, o.name)
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	if input != "" {
		raw, err := os.ReadFile(filepath.Join(o.dir, "config", input))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("ANTLER_CONFIG", cfgPath)

	for _, form := range []struct {
		args []string
		ext  string
	}{
		{[]string{"config"}, ".txt"},
		{[]string{"config", "--json"}, ".json"},
	} {
		var out, errOut bytes.Buffer
		Execute(form.args, &out, &errOut)
		// The golden cannot hold a temp path, so the one line that carries it
		// is normalised the same way the capture was.
		got := strings.ReplaceAll(out.String()+errOut.String(), cfgPath, "<CONFIG>")

		path := filepath.Join(o.dir, "config", golden+form.ext)
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if got != string(want) {
			t.Errorf("`antler %s` drifted from %s\n--- want ---\n%s\n--- got ---\n%s",
				strings.Join(form.args, " "), path, want, got)
		}
	}
}

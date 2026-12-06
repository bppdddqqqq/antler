package config

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/bppdddqqqq/antler/internal/envvar"
)

// shippedProfileDirs is where the boundary scanner and the profile tests read
// organisation profiles from, now that none is embedded (#258): the
// checkout's own profiles/ directory, else every directory on
// $ANTLER_BOUNDARY_PROFILES. Neither is the answer after the split, in an
// Antler tree that ships no profile and a CI that supplies terms another way.
func shippedProfileDirs() []string {
	if dir, err := filepath.Abs(filepath.Join("..", "..", "profiles")); err == nil {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return []string{dir}
		}
	}
	var dirs []string
	for _, d := range filepath.SplitList(envvar.Get("BOUNDARY_PROFILES")) {
		if d != "" {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// shippedProfiles reads them, and SKIPS the calling test when there are none,
// saying where it looked -- the way the people-roster check does. A test that
// derives its terms from profiles has nothing to check without one, and
// failing instead would make a profile-less tree unbuildable.
func shippedProfiles(t *testing.T) []*Document {
	t.Helper()
	dirs := shippedProfileDirs()
	if len(dirs) == 0 {
		t.Skip("no profiles/ in this checkout and no $ANTLER_BOUNDARY_PROFILES: nothing to derive terms from")
	}
	search := make([]searchDir, 0, len(dirs))
	for _, d := range dirs {
		search = append(search, searchDir{Path: d})
	}
	found, err := discoverFrom(search, "")
	if err != nil {
		t.Fatal(err)
	}
	docs := found.Docs
	if len(docs) == 0 {
		t.Skipf("no profile in %v: nothing to derive terms from", dirs)
	}
	return docs
}

// shippedProfile is one of them by name.
func shippedProfile(t *testing.T, name string) *Document {
	t.Helper()
	for _, d := range shippedProfiles(t) {
		if d.Name == name {
			return d
		}
	}
	t.Skipf("no %q profile in %v", name, shippedProfileDirs())
	return nil
}

// applyDocument fills in what c does not state from d's default
// organisation: the targets, the description, the always-shown fields and the
// organisation's defaults, under whatever c already says. It is the schema-1
// reader ApplyProfile was, kept for the boundary scanner -- which derives its
// terms from exactly this view of a profile -- and fed a document instead of
// reading an embedded one by name.
func applyDocument(c *Config, d *Document) error {
	org, err := d.defaultOrganisation()
	if err != nil {
		return err
	}
	if len(c.Targets) == 0 {
		c.Targets = d.targetsFor(org)
	}
	c.Description = d.Description
	c.AlwaysShowFields = org.AlwaysShowFields
	if len(org.Defaults) > 0 {
		order, sections, err := decodeOrderedObject(org.Defaults)
		if err != nil {
			return fmt.Errorf("parsing profile %q: %w", d.Name, err)
		}
		for _, k := range order {
			c.Eff.mergeUnder(k, sections[k])
		}
	}
	if c.Bitbucket.Project == "" {
		c.Bitbucket.Project = c.Eff.String("bitbucket", "project")
	}
	if len(c.Bitbucket.Repos) == 0 {
		c.Bitbucket.Repos = c.Eff.Strings("bitbucket", "repos")
	}
	return nil
}

// TestEveryShippedProfileLoadsAsThreeZeroWithoutWarnings is phase 1's exit:
// a shipped profile is spelled strictly, so a typo in one is refused.
func TestEveryShippedProfileLoadsAsThreeZeroWithoutWarnings(t *testing.T) {
	for _, d := range shippedProfiles(t) {
		// 3.6 only where a profile uses the ci role; the rest stay at 3.0 so
		// an older antler keeps reading them without a warning.
		if (d.Schema != SchemaVersion{3, 0} && d.Schema != SchemaVersion{3, 6}) || d.Legacy {
			t.Errorf("%s: schema %v legacy=%v, want \"3.0\" or \"3.6\"", d.Origin, d.Schema, d.Legacy)
		}
		if len(d.Warnings) != 0 {
			t.Errorf("%s warns: %q", d.Origin, d.Warnings)
		}
	}
}

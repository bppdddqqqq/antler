package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// Final review, finding 13: the messages that send a person to their central
// project directory name the one antler reads, which $XDG_CONFIG_HOME moves.
func TestTheProjectDirectoryMessagesNameTheDirectoryAntlerReads(t *testing.T) {
	xdg := filepath.Join(t.TempDir(), "cfg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	t.Setenv("ANTLER_PROFILE_PATH", "")
	dir := filepath.Join(xdg, "antler", "projects")

	clone := t.TempDir()
	putRepoProject(t, clone, repoProjectBody("x", "client", ""))
	_, err := repoCatalog(t).Resolve(repoIn(clone))
	if err == nil || !strings.HasSuffix(err.Error(), "keep the project's config central: projects/x.json in a pack, or "+filepath.Join(dir, "x.json")) {
		t.Fatalf("trace refusal: %v", err)
	}

	putFile(t, filepath.Join(UserProfileDir(), "p.json"), projectsProfile(`,
  "projects": {"zeta": {"organisation": "example"}}`))
	c := assembleHere(t, ResolveInput{For: "zeta"})
	if len(c.Catalog.Deprecations) != 1 || !strings.HasSuffix(c.Catalog.Deprecations[0], "-- in a pack, or "+dir+string(filepath.Separator)) {
		t.Fatalf("deprecations = %q", c.Catalog.Deprecations)
	}
}

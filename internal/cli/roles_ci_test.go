package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// ciEnv resolves a profile written here, so the fixture names stay placeholders
// and no profile directory the other suites scan grows a Jenkins source.
func ciEnv(t *testing.T, ciSource string) *Env {
	t.Helper()
	dir := t.TempDir()
	profile := `{
  "schema": "3.6",
  "name": "ci-example",
  "sources": {
    "example-jenkins": {"kind": "jenkins", "host": "ci.example.test", "credentialKey": "example-ci", "contract": "jenkins-2"},
    "example-bitbucket": {"kind": "bitbucket", "host": "git.example.test", "credentialKey": "example-git"}
  },
  "organisations": {"example": {"roles": {"ci": "` + ciSource + `"}}},
  "projects": {"proj-one": {"organisation": "example"}}
}`
	if err := os.WriteFile(filepath.Join(dir, "ci-example.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", dir)
	t.Setenv("ANTLER_PROJECT", "proj-one")
	c, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.Resolution == nil {
		t.Fatalf("the fixture organisation did not resolve: %v", c.ResolutionErr)
	}
	return &Env{Opts: &Options{}, Store: secret.Fake{"example-ci": "tok", "example-git": "tok"}, Cfg: c}
}

func TestCIRoleOpensTheJenkinsAdapter(t *testing.T) {
	env := ciEnv(t, "example-jenkins")
	got, src, err := env.ciFor(config.RoleCI)
	if err != nil || got == nil {
		t.Fatalf("ciFor = %v, %v", got, err)
	}
	if src.Name != "example-jenkins" {
		t.Errorf("source = %q", src.Name)
	}
}

// The join is asked of the ci adapter itself: the Jenkins one has it, built
// from no credential at all, and a source without it is refused by name.
func TestTheCIJoinIsTheAdaptersAndReadsNoCredential(t *testing.T) {
	env := ciEnv(t, "example-jenkins")
	env.Store = secret.Fake{} // no credential: the join must not need one
	join, err := env.ciJoin()
	if err != nil || join == nil {
		t.Fatalf("ciJoin = %v, %v", join, err)
	}
	if _, err := join.Join("repo-one"); !errors.Is(err, ci.ErrNotJoined) {
		t.Errorf("a profile with no jenkins.repos joins repo-one: %v", err)
	}
	if _, _, err := env.ciRepoBuilds(); err == nil {
		t.Error("ciRepoBuilds opened a client with no credential")
	}

	refusal := noRepoBuildsErr(config.Source{Name: "example-ci", Kind: "other"}, pkgclient.Contract{ID: "other-1"})
	if !errors.Is(refusal, errNoRepoBuilds) {
		t.Errorf("the refusal does not answer errNoRepoBuilds: %v", refusal)
	}
	for _, want := range []string{`"example-ci"`, `"other"`, `"other-1"`, "cannot look up the builds of a repository"} {
		if !strings.Contains(refusal.Error(), want) {
			t.Errorf("refusal %q does not name %q", refusal, want)
		}
	}
}

func TestACIRoleOnAKindWithNoCIAdapterRefusesByName(t *testing.T) {
	env := ciEnv(t, "example-bitbucket")
	got, _, err := env.ciFor(config.RoleCI)
	if err == nil || got != nil {
		t.Fatalf("ciFor = %v, %v; want a refusal", got, err)
	}
	for _, want := range []string{"example-bitbucket", "bitbucket-dc-10", "ci role"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q does not name %q", err, want)
		}
	}
}

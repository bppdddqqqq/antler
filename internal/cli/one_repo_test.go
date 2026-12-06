package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/pflag"

	"github.com/bppdddqqqq/antler/pkg/config"
)

func TestRepoFromOriginMatchesTheConfiguredRepo(t *testing.T) {
	for _, tc := range []struct {
		origin string
		repos  []string
		want   string
	}{
		{"ssh://git@code.example:7999/proj/web.git", []string{"api", "web"}, "web"},
		{"https://code.example/scm/proj/Web.git", []string{"api", "web"}, "web"},
		{"git@github.com:acme/widgets.git", []string{"acme/gadgets", "acme/widgets"}, "acme/widgets"},
		{"https://gitlab.example/group/sub/widgets", []string{"group/sub/widgets", "widgets"}, "group/sub/widgets"},
		// a boundary, not a substring: "web" is not "myweb"
		{"git@code.example:proj/myweb.git", []string{"api", "web"}, ""},
		{"", []string{"api", "web"}, ""},
		{"git@github.com:other/thing.git", []string{"acme/widgets"}, ""},
	} {
		if got := repoFromOrigin(tc.origin, tc.repos); got != tc.want {
			t.Errorf("repoFromOrigin(%q, %v) = %q, want %q", tc.origin, tc.repos, got, tc.want)
		}
	}
}

func oneRepoEnv(t *testing.T, origin string, repos ...string) (*Env, *bytes.Buffer) {
	t.Helper()
	var stderr bytes.Buffer
	cfg := &config.Config{Resolution: &config.Resolution{
		Org: "test-org",
		Roles: map[config.Role]config.Source{
			config.RoleCode: {Name: "test-code", Kind: "bitbucket", Host: "code.example", CredentialKey: "svc"},
		},
	}}
	cfg.Eff = effWithRepos(t, "bitbucket", repos)
	return &Env{
		Opts: &Options{}, Stdout: &bytes.Buffer{}, Stderr: &stderr, Cfg: cfg,
		checkoutOrigin: func() string { return origin },
	}, &stderr
}

func repoFlags(t *testing.T, args ...string) flagLookup {
	t.Helper()
	fs := pflag.NewFlagSet("t", pflag.ContinueOnError)
	fs.StringArray("repo", nil, "")
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	return flagLookup{fs: fs}
}

// #202: from the second repo's checkout, `pr 133` read the first repo's
// PR 133 and answered without an error.
func TestOneRepoCommandsActOnTheCheckoutTheyRunIn(t *testing.T) {
	env, stderr := oneRepoEnv(t, "ssh://git@code.example:7999/proj/web.git", "api", "web")
	got, err := env.bbOneRepo(repoFlags(t))
	if err != nil || got != "web" {
		t.Fatalf("bbOneRepo = %q, %v; want web", got, err)
	}
	if !strings.Contains(stderr.String(), "repo: web (this checkout's origin") {
		t.Fatalf("the pick was not said:\n%q", stderr.String())
	}
}

func TestOneRepoCommandsKeepTheirFallbackAndTheFlag(t *testing.T) {
	t.Run("the first repo's checkout says nothing", func(t *testing.T) {
		env, stderr := oneRepoEnv(t, "git@code.example:proj/api.git", "api", "web")
		if got, _ := env.bbOneRepo(repoFlags(t)); got != "api" || stderr.Len() != 0 {
			t.Fatalf("got %q, stderr %q", got, stderr)
		}
	})
	t.Run("no match keeps the first", func(t *testing.T) {
		env, stderr := oneRepoEnv(t, "git@elsewhere:x/y.git", "api", "web")
		if got, _ := env.bbOneRepo(repoFlags(t)); got != "api" || stderr.Len() != 0 {
			t.Fatalf("got %q, stderr %q", got, stderr)
		}
	})
	t.Run("--repo wins over the checkout", func(t *testing.T) {
		env, _ := oneRepoEnv(t, "git@code.example:proj/web.git", "api", "web")
		if got, _ := env.bbOneRepo(repoFlags(t, "--repo", "api")); got != "api" {
			t.Fatalf("got %q", got)
		}
	})
}

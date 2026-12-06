package cli

import (
	"net/http"
	"path/filepath"
	"slices"
	"testing"
)

// Ruling 5: a watched <path>/<id> names one key whatever the number of bound
// organisations -- route's claim and notifRef read the path the same way.
// And review focus 2: a single slug still joins the configured project.
func TestAWatchedRepoPathMintsOneKeyWhateverTheOrganisationCount(t *testing.T) {
	for _, tc := range []struct{ name, doc string }{
		{"one organisation", `{"schema":"3.3","name":"solo","organisations":{"primary":"inhouse"},` +
			`"settings":{"gitlab":{"repos":["inhouse/app"]}}}`},
		{"two organisations", `{"schema":"3.3","name":"pair","organisations":{"primary":"inhouse","also":["public"]},` +
			`"settings":{"gitlab":{"repos":["inhouse/app"]},"github":{"repos":["public/antler"]}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Chdir(cliProjectClone(t, tc.doc))
			if _, stderr, code := runAntler(t, "log", "watch", "inhouse/app/7"); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			assertWatched(t, "inhouse-gitlab:inhouse/app!7")
		})
	}
	t.Run("a Bitbucket slug", func(t *testing.T) {
		t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
		if _, stderr, code := runAntler(t, "log", "watch", "house-app/9"); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr)
		}
		assertWatched(t, "house-bitbucket:HSE/house-app#9")
	})
}

// Ruling 6: show's help names <repo>/<pr-id>, and it reads one -- the pull
// request, from the host the route chose -- printing what `antler pr <id>
// --repo <repo>` prints.
func TestShowReadsARepoSlashPRID(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	routes := map[string]http.HandlerFunc{
		"gitlab.inhouse.example GET /api/v4/projects/inhouse/app/merge_requests/7": func(w http.ResponseWriter, _ *http.Request) {
			w.Write([]byte(`{"iid":7,"title":"Seven","state":"opened","source_branch":"feature","target_branch":"main",` +
				`"author":{"username":"a.developer","name":"A Developer"},"web_url":"https://example.invalid/7"}`))
		},
	}
	env, srv, out := multiorgEnvWith(t, "", routes)
	if err := runOn(env, showRegistration(env.Cfg), "show", "inhouse/app/7"); err != nil {
		t.Fatalf("show inhouse/app/7: %v\n%s", err, out)
	}
	if want := []string{"GET /api/v4/projects/inhouse/app/merge_requests/7"}; !slices.Equal(srv.paths, want) ||
		!slices.Equal(srv.hosts, []string{"gitlab.inhouse.example"}) {
		t.Fatalf("requests %v to %v, want %v on the primary's host", srv.paths, srv.hosts, want)
	}
	penv, _, direct := multiorgEnvWith(t, "", routes)
	if err := runOn(penv, prRegistration(), "pr", "7", "--repo", "inhouse/app"); err != nil {
		t.Fatalf("pr 7 --repo inhouse/app: %v\n%s", err, direct)
	}
	if direct.Len() == 0 || out.String() != direct.String() {
		t.Fatalf("show printed something else\n--- antler pr ---\n%s\n--- antler show ---\n%s", direct, out)
	}
}

// One organisation: show <repo>/<pr-id> prints what `antler pr <id> --repo
// <repo>` prints, byte for byte, for a bare slug and for a whole path.
func TestShowARepoSlashPRIDWithOneOrganisationIsThePRCommand(t *testing.T) {
	direct, dcode := showRun(t, "pr932", "pr", "932", "--repo", "repo-one")
	if dcode != 0 || direct == "" {
		t.Fatalf("the fixture served nothing (exit %d): %s", dcode, direct)
	}
	for _, typed := range []string{"repo-one/932", "OTHER/repo-one/932"} {
		viaShow, code := showRun(t, "pr932", "show", typed)
		if code != 0 || viaShow != direct {
			t.Errorf("show %s: exit %d\n--- antler pr ---\n%s\n--- antler show ---\n%s", typed, code, direct, viaShow)
		}
	}
}

// A <path>/<id> only a non-primary organisation's code host claims is
// refused, as any bare key there is: a bare form reaches the primary or
// nobody, so the person is asked for the ref and nothing is read.
func TestShowARepoSlashPRIDOfANonPrimaryOrganisationIsRefused(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	env, srv, out := multiorgEnvWith(t, "", nil)
	err := runOn(env, showRegistration(env.Cfg), "show", "public/antler/7")
	const want = `"public/antler/7" is not a pull request the primary organisation inhouse's code host claims, ` +
		"and a bare key never reaches another organisation; name it:\n" +
		"  public-github:public/antler#7 (organisation public)\n" +
		"  or narrow the run with --for <organisation>"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v\nwant %s", err, want)
	}
	if len(srv.paths) != 0 || out.Len() != 0 {
		t.Fatalf("a refusal read or printed something: %v\n%s", srv.paths, out)
	}
}

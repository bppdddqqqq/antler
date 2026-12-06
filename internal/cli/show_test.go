package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

// showEnv points a run at the recorded corpus under a fixture profile, the
// same way the log goldens do.
func showRun(t *testing.T, replay string, argv ...string) (string, int) {
	t.Helper()
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "log"))
	t.Setenv("ANTLER_PROJECT", "log-example")
	t.Setenv("ANTLER_HTTP_REPLAY", filepath.Join("..", "..", "tests", "fixtures", "replay", replay))
	var out, errOut bytes.Buffer
	code := Execute(argv, &out, &errOut)
	return out.String() + errOut.String(), code
}

// show adds no rendering: it dispatches on the ref and calls the same run
// function the named command uses. Asserted by running both and comparing
// bytes, because "it reuses the renderer" is exactly the kind of claim that
// stays true right up until somebody adds a header.
func TestShowPrintsWhatTheNamedCommandPrints(t *testing.T) {
	direct, dcode := showRun(t, "pr932", "pr", "932", "--repo", "repo-one")
	viaShow, scode := showRun(t, "pr932", "show", "example-code:OTHER/repo-one#932")
	if dcode != 0 || scode != 0 {
		t.Fatalf("exit codes %d and %d\n%s\n%s", dcode, scode, direct, viaShow)
	}
	if direct == "" {
		t.Fatal("the fixture served nothing; a comparison of two empty strings proves nothing")
	}
	if direct != viaShow {
		t.Errorf("show printed something else\n--- antler pr ---\n%s\n--- antler show ---\n%s", direct, viaShow)
	}
}

// And --json goes through the same path, so show cannot have grown a shape of
// its own.
func TestShowJSONIsTheNamedCommandsJSON(t *testing.T) {
	direct, code := showRun(t, "pr932", "pr", "932", "--repo", "repo-one", "--json")
	viaShow, _ := showRun(t, "pr932", "show", "example-code:OTHER/repo-one#932", "--json")
	if code != 0 || direct == "" {
		t.Fatalf("the fixture served nothing (exit %d): %s", code, direct)
	}
	if direct != viaShow {
		t.Errorf("show --json differs\n--- issue ---\n%s\n--- show ---\n%s", direct, viaShow)
	}
}

// A bare ticket key works, for the same reason `log watch` accepts one:
// refusing it would make the new verb harder to use than the commands it
// stands in front of.
// A bare ticket key reaches the issues role, for the same reason `log watch`
// accepts one: refusing it would make the new verb harder to use than the
// commands it stands in front of. Compared against `antler issue` directly, so
// this asserts the DISPATCH rather than the fetch -- both reach the same
// missing recording, and identical failure is identical path.
func TestShowAcceptsABareTicketKey(t *testing.T) {
	direct, dcode := showRun(t, "issue", "issue", "PROJ-100")
	bare, bcode := showRun(t, "issue", "show", "PROJ-100")
	if direct != bare || dcode != bcode {
		t.Errorf("a bare key took a different path\n--- antler issue (%d) ---\n%s\n--- antler show (%d) ---\n%s",
			dcode, direct, bcode, bare)
	}
	if !strings.Contains(bare, "issue/PROJ-100") {
		t.Errorf("the bare key did not reach an issue read at all:\n%s", bare)
	}
}

// Something that is neither a ref nor a bare form is refused by name rather
// than reaching a command with nonsense.
func TestShowRefusesWhatItCannotRead(t *testing.T) {
	out, code := showRun(t, "issue", "show", "not a ref")
	if code == 0 {
		t.Fatalf("exit 0 on %q:\n%s", "not a ref", out)
	}
	if !strings.Contains(out, "cannot read") {
		t.Errorf("the refusal does not say what it could not read:\n%s", out)
	}
}

// Review Focus 2: a ref naming a source outside the bound set is refused by
// name, never read from the acting source -- which is what show used to do
// with r.ID whatever r.Source said.
func TestARefNamingAnUnboundSourceIsRefusedNotReadFromTheActingSource(t *testing.T) {
	noCredentialRead(t)
	// The suite's default organisation, house: this used to read house's tracker.
	_, stderr, code := runAntler(t, "show", "public-github:#42")
	if code != 1 || !strings.Contains(stderr, `source "public-github" fills no issues role for organisation "house"`) {
		t.Fatalf("code %d stderr:\n%s", code, stderr)
	}
	_, stderr, code = runAntler(t, "show", "public-github:public/antler#7")
	if code != 1 || !strings.Contains(stderr, `source "public-github" fills no code role for organisation "house"`) {
		t.Fatalf("code %d stderr:\n%s", code, stderr)
	}
}

// show runs on the Env route chose, so a ref to another bound organisation's
// source is read there; a bare ticket key two trackers could hold is refused.
func TestShowRoutesARefToTheOrganisationWhoseSourceItNames(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	spec := showRegistration(e.Cfg).spec
	got, args, err := e.route(spec, flagLookup{}, []string{"public-github:public/antler#7"})
	if err != nil || got.Cfg.Resolution.Org != "public" || args[0] != "public-github:public/antler#7" {
		t.Fatalf("got %v %v %v", got, args, err)
	}
	got, _, err = e.route(spec, flagLookup{}, []string{"inhouse-gitlab:#3"})
	if err != nil || got != e {
		t.Fatalf("got %v %v", got != e, err)
	}
}

// show reads its bare forms through the same candidates every key command
// does, so a bare key two servers could hold is refused there too.
func TestShowRefusesABareKeyTwoServersCouldHold(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliMainlineClone(t))
	for typed, want := range map[string][]string{
		"other/repo#42": {"inhouse-gitlab:other/repo#42", "public-github:other/repo#42", "trackers"},
		"other/repo/7":  {"inhouse-gitlab:other/repo!7", "public-github:other/repo#7", "code hosts"},
	} {
		_, stderr, code := runAntler(t, "show", typed)
		if code != 1 {
			t.Fatalf("%s: exit %d: %s", typed, code, stderr)
		}
		for _, w := range want {
			if !strings.Contains(stderr, w) {
				t.Fatalf("%s: want %q in:\n%s", typed, w, stderr)
			}
		}
	}
	// One only the primary lists stays with the primary.
	e := envHere(t)
	if got, _, err := e.route(showRegistration(e.Cfg).spec, flagLookup{}, []string{"inhouse/app#42"}); err != nil || got != e {
		t.Fatalf("got %v %v", got != e, err)
	}
}

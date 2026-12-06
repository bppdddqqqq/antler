package cli

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Every flag that takes a key is declared, so the ref grammar and the
// ambiguity step reach it as they reach a positional (follow-up 2).
func TestEveryFlagTakingAKeyDeclaresItsRole(t *testing.T) {
	want := map[string][]string{
		"issue create": {"parent", "related-to"},
		"issue link":   {"remove"},
		"tui":          {"issue", "pr"},
	}
	for _, r := range registry(config.Builtin()) {
		name := strings.TrimSpace(r.group + " " + r.spec.Name)
		flags, ok := want[name]
		if !ok {
			continue
		}
		delete(want, name)
		for _, f := range flags {
			declared := slices.ContainsFunc(r.spec.Keys, func(k KeyArg) bool {
				return k.Flag == f && k.Role != "" && k.Index == -1
			})
			if !declared {
				t.Errorf("%s: --%s takes a key but Spec.Keys does not declare it", name, f)
			}
		}
	}
	if len(want) != 0 {
		t.Fatalf("no registration named %v", want)
	}
}

// A ref naming the acting organisation's source is put back as the local key
// the adapter takes, a bare key is left exactly as typed, and a repeatable
// flag is rewritten value by value.
func TestAFlagKeyNamingTheActingSourceBecomesItsLocalKey(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	e := envHere(t)
	spec := issueCreateRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("parent", "inhouse-gitlab:inhouse/app#3")
	_ = fs.fs.Set("related-to", "inhouse-gitlab:inhouse/app#4")
	_ = fs.fs.Set("related-to", "inhouse/app#5")
	got, _, err := e.route(spec, fs, nil)
	if err != nil || got != e {
		t.Fatalf("route moved or refused: %v %v", got != e, err)
	}
	if p := fs.String("parent"); p != "inhouse/app#3" {
		t.Errorf("--parent = %q, want inhouse/app#3", p)
	}
	if r := fs.Strings("related-to"); !slices.Equal(r, []string{"inhouse/app#4", "inhouse/app#5"}) {
		t.Errorf("--related-to = %q", r)
	}
}

func TestAFlagKeyOfAnotherOrganisationIsRefusedNamingFor(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	e := envHere(t)
	spec := issueCreateRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("parent", "public-github:#42")
	_, _, err := e.route(spec, fs, nil)
	const want = "--parent public-github:#42 is organisation public's, and this command acts on organisation inhouse; " +
		"a key given in a flag never moves the command -- run it with --for public"
	if err == nil || err.Error() != want {
		t.Fatalf("got %v\nwant %s", err, want)
	}
}

// A bare flag key two trackers could both hold takes the ambiguity step.
func TestABareFlagKeyBothTrackersClaimIsRefusedAsAmbiguous(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	e := envHere(t)
	spec := issueCreateRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("parent", "#42")
	_, _, err := e.route(spec, fs, nil)
	var amb *ambiguousKeyError
	if !errors.As(err, &amb) {
		t.Fatalf("got %v, want the ambiguity refusal", err)
	}
}

// issue link --remove: a ref on the organisation a positional ref moved the
// command to is its local key; a ref of another organisation, or a bare key
// there, is refused.
func TestIssueLinkRemoveRoutesWithItsPositional(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	e := envHere(t)
	spec := issueLinkRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("remove", "public-github:#2")
	got, args, err := e.route(spec, fs, []string{"public-github:#1"})
	if err != nil || got.Cfg.Resolution.Org != "public" || args[0] != "#1" || fs.String("remove") != "#2" {
		t.Fatalf("got org %v args %v remove %q err %v", got, args, fs.String("remove"), err)
	}
	fs2 := showFlags(spec)
	_ = fs2.fs.Set("remove", "inhouse-gitlab:inhouse/app#2")
	if _, _, err := e.route(spec, fs2, []string{"public-github:#1"}); err == nil ||
		err.Error() != "--remove inhouse-gitlab:inhouse/app#2 is organisation inhouse's, and this command acts on organisation public; "+
			"a key given in a flag never moves the command -- run it with --for inhouse" {
		t.Fatalf("got %v", err)
	}
	fs3 := showFlags(spec)
	_ = fs3.fs.Set("remove", "2")
	if _, _, err := e.route(spec, fs3, []string{"public-github:#1"}); err == nil ||
		err.Error() != "--remove 2 is a bare key, and this command acts on organisation public, which a bare key never reaches; "+
			"write it as a <source>:<key> ref naming public's source" {
		t.Fatalf("got %v", err)
	}
}

// antler tui --issue/--pr: a ref on the acting organisation opens its local
// key (the pull request's path set as --repo); another organisation's is
// refused naming --for rather than opened by the acting one.
func TestTUIStartKeysAreRouted(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	e := envHere(t)
	spec := tuiRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("pr", "inhouse-gitlab:inhouse/app!7")
	if _, _, err := e.route(spec, fs, nil); err != nil || fs.String("pr") != "7" || fs.String("repo") != "inhouse/app" {
		t.Fatalf("pr %q repo %q err %v", fs.String("pr"), fs.String("repo"), err)
	}
	fs2 := showFlags(spec)
	_ = fs2.fs.Set("issue", "public-github:#42")
	if _, _, err := e.route(spec, fs2, nil); err == nil ||
		err.Error() != "--issue public-github:#42 is organisation public's, and this command acts on organisation inhouse; "+
			"a key given in a flag never moves the command -- run it with --for public" {
		t.Fatalf("got %v", err)
	}
}

// A --pr ref of another organisation is refused for being another
// organisation's, before its path is compared with --repo: "--repo and the
// ref disagree" would send the person to fix a flag that is not the problem.
func TestATUIPullRequestOfAnotherOrganisationNamesForBeforeTheRepo(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	e := envHere(t)
	spec := tuiRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("repo", "inhouse/app")
	_ = fs.fs.Set("pr", "public-github:public/antler#7")
	const want = "--pr public-github:public/antler#7 is organisation public's, and this command acts on organisation inhouse; " +
		"a key given in a flag never moves the command -- run it with --for public"
	if _, _, err := e.route(spec, fs, nil); err == nil || err.Error() != want {
		t.Fatalf("got %v\nwant %s", err, want)
	}
	if r := fs.String("repo"); r != "inhouse/app" {
		t.Errorf("--repo = %q after the refusal, want it left as given", r)
	}
}

// One organisation: a ref naming its own source becomes the key, and a bare
// key is untouched, byte for byte.
func TestAFlagKeyWithOneOrganisationKeepsTodaysBareKey(t *testing.T) {
	e := envHere(t)
	spec := issueCreateRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("parent", "HOUSE-1")
	if got, _, err := e.route(spec, fs, nil); err != nil || got != e || fs.String("parent") != "HOUSE-1" {
		t.Fatalf("got %v %q %v", got != e, fs.String("parent"), err)
	}
	fs2 := showFlags(spec)
	_ = fs2.fs.Set("parent", "house-jira:abc-1")
	if _, _, err := e.route(spec, fs2, nil); err != nil || fs2.String("parent") != "abc-1" {
		t.Fatalf("got %q %v", fs2.String("parent"), err)
	}
}

// Review focus 1: the agent path. A key of another organisation in any of the
// five flags is refused, under --yes where the command takes it, before any
// credential is read or request built.
func TestAFlagKeyOfAnotherOrganisationIsRefusedBeforeAnyCredentialIsRead(t *testing.T) {
	for _, tc := range []struct {
		argv      []string
		flag, org string
	}{
		{[]string{"issue", "create", "-s", "x", "--parent", "public-github:#42", "--yes"}, "--parent public-github:#42", "public"},
		{[]string{"issue", "create", "-s", "x", "--related-to", "public-github:#42", "--yes"}, "--related-to public-github:#42", "public"},
		{[]string{"issue", "link", "public-github:#1", "--remove", "inhouse-gitlab:inhouse/app#2", "--yes"},
			"--remove inhouse-gitlab:inhouse/app#2", "inhouse"},
		{[]string{"tui", "--issue", "public-github:#42"}, "--issue public-github:#42", "public"},
		{[]string{"tui", "--pr", "public-github:public/antler#7"}, "--pr public-github:public/antler#7", "public"},
	} {
		t.Run(strings.Join(tc.argv, " "), func(t *testing.T) {
			noCredentialRead(t)
			t.Chdir(cliOneRepoMainline(t))
			_, stderr, code := runAntler(t, tc.argv...)
			if code != 1 || !strings.Contains(stderr, tc.flag+" is organisation "+tc.org+"'s") ||
				!strings.Contains(stderr, "run it with --for "+tc.org) {
				t.Fatalf("exit %d:\n%s", code, stderr)
			}
		})
	}
}

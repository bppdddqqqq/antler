package cli

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// failingStore fails the test the moment anything reads a credential: a
// refusal is decided from the key's shape and configuration, and one that
// cost a credential read would also cost a request (ruling 8).
type failingStore struct{ t *testing.T }

func (f failingStore) Get(service string) (transport.Credential, error) {
	f.t.Helper()
	f.t.Fatalf("a refusal read a credential (%s)", service)
	return transport.Credential{}, errors.New("unreachable")
}
func (f failingStore) Put(string, transport.Credential) error { return errors.New("read only") }
func (f failingStore) Delete(string) error                    { return errors.New("read only") }
func (f failingStore) List() ([]string, error)                { return nil, nil }

func noCredentialRead(t *testing.T) {
	t.Helper()
	prev := openStore
	openStore = func() secret.Store { return failingStore{t} }
	t.Cleanup(func() { openStore = prev })
}

// envHere is the configuration the tool would assemble standing in the
// working directory, on an Env that prints nowhere.
func envHere(t *testing.T) *Env {
	t.Helper()
	c, err := config.Assemble(config.ResolveInput{})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResolutionErr != nil {
		t.Fatalf("resolution: %v", c.ResolutionErr)
	}
	return &Env{Cfg: c, Opts: &Options{MaxChars: 6000}, Stdout: io.Discard, Stderr: io.Discard}
}

// trackerProfile is a Jira organisation whose project is TRK, so its tracker
// claims TRK-<n> and nothing else -- the primary of a project whose also
// organisation, public, claims every #<n>.
const trackerProfile = `{"schema":"3.3","name":"tracker",` +
	`"sources":{"tracker-jira":{"kind":"jira","host":"jira.tracker.example","credentialKey":"tracker-jira-pat"}},` +
	`"organisations":{"tracker":{"roles":{"issues":"tracker-jira"},"trace":"tracked","defaults":{"jira":{"project":"TRK"}}}}}`

func cliTrackerClone(t *testing.T) string {
	t.Helper()
	return cliProjectClone(t, `{"schema":"3.3","name":"tracked","organisations":{"primary":"tracker","also":["public"]}}`, trackerProfile)
}

func TestABareKeyBothTrackersClaimIsRefusedNamingBothRefs(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliMainlineClone(t))
	_, stderr, code := runAntler(t, "issue", "42")
	if code != 1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, want := range []string{
		`"42" could be an issue on more than one of this project's trackers; name one:`,
		"inhouse-gitlab:inhouse/app#42", "(organisation inhouse, primary)",
		"public-github:public/site#42", "(organisation public)",
		"or narrow the run with --for <organisation>",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("want %q in:\n%s", want, stderr)
		}
	}
}

// A write is the case the refusal exists for: a bare key the primary does not
// claim must never reach the organisation that does (spec D3, "the rest are
// read-only unless named").
func TestABareKeyOnlyANonPrimaryTrackerClaimsIsRefusedNamingItsRef(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliTrackerClone(t))
	_, stderr, code := runAntler(t, "issue", "comment", "#42", "--message", "hello", "--yes")
	if code != 1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	for _, want := range []string{
		`"#42" is not an issue the primary organisation tracker's tracker claims, and a bare key never reaches another organisation; name it:`,
		"public-github:#42", "(organisation public)",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("want %q in:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "primary)") {
		t.Fatalf("the primary was listed as a candidate:\n%s", stderr)
	}
}

func TestABareKeyOnlyThePrimaryClaimsStaysWithThePrimary(t *testing.T) {
	t.Chdir(cliTrackerClone(t))
	e := envHere(t)
	for _, key := range []string{"TRK-7", "trk-7", "ABC-1"} { // claimed by the primary; claimed by nobody
		got, args, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{key})
		if err != nil || got != e || args[0] != key {
			t.Fatalf("%s: got org %v args %v err %v", key, got != e, args, err)
		}
	}
}

func TestTwoOrganisationsSharingOneSourceAreOneCandidate(t *testing.T) {
	// project binds inhouse and sharer, whose issues role is inhouse-gitlab too
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"shared","organisations":{"primary":"inhouse","also":["sharer"]}}`))
	cands, err := envHere(t).candidates(config.RoleIssues, "42", flagLookup{}, nil)
	if err != nil || len(cands) != 1 || cands[0].Org != "inhouse" || !cands[0].Primary || cands[0].Refs[0] != "inhouse-gitlab:#42" {
		t.Fatalf("got %+v, %v", cands, err)
	}
}

// A path the key names picks the one tracker that lists it, so a GitLab key
// copied out of the primary's own repository is not refused as ambiguous.
func TestAKeyNamingARepositoryOneTrackerListsGoesToThatTracker(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	cands, err := e.candidates(config.RoleIssues, "inhouse/app#42", flagLookup{}, nil)
	if err != nil || len(cands) != 1 || cands[0].Org != "inhouse" {
		t.Fatalf("got %+v, %v", cands, err)
	}
	got, args, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{"inhouse/app#42"})
	if err != nil || got != e || args[0] != "inhouse/app#42" {
		t.Fatalf("got %v %v %v", got != e, args, err)
	}
	// Named by nobody's repos, it is claimed by both and refused.
	if _, _, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{"other/repo#42"}); err == nil {
		t.Fatal("a path neither tracker lists routed without asking")
	}
}

func TestASingleOrganisationKeepsTodaysPathAndMessages(t *testing.T) {
	// The suite's default organisation: no claim check, Env unchanged.
	e := envHere(t)
	got, args, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{"NOT-A-KEY-$"})
	if err != nil || got != e || args[0] != "NOT-A-KEY-$" {
		t.Fatalf("route touched a single-organisation run: %v %v %v", got == e, args, err)
	}
}

func TestARefRoutesToTheOrganisationWhoseSourceItNames(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	got, args, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{"public-github:#42"})
	if err != nil || got.Cfg.Resolution.Org != "public" || args[0] != "#42" {
		t.Fatalf("got org %q args %v err %v", got.Cfg.Resolution.Org, args, err)
	}
	if e.Cfg.Resolution.Org != "inhouse" {
		t.Fatal("routing changed the Env it was asked on")
	}
	// A GitLab issue ref parses as a change request; the issues role takes
	// the key back whole.
	got, args, err = e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{"inhouse-gitlab:inhouse/app#42"})
	if err != nil || got != e || args[0] != "inhouse/app#42" {
		t.Fatalf("got %v args %v err %v", got != e, args, err)
	}
}

// A ref naming a source no bound organisation uses for the role is refused
// by name, never read from the acting source -- with one organisation too.
func TestARefNamingASourceNoBoundOrganisationUsesIsRefused(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	_, _, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{"other-jira:ABC-1"})
	if err == nil || err.Error() != `source "other-jira" fills no issues role for project "mainline"; a ref names a source of inhouse, public` {
		t.Fatalf("got %v", err)
	}
}

// Every setup before Phase 5 has one organisation, and a ref there used to be
// handed to the acting tracker whatever source it named.
func TestARefNamingAnotherSourceIsRefusedWithOneOrganisationToo(t *testing.T) {
	noCredentialRead(t)
	_, stderr, code := runAntler(t, "issue", "other-jira:ABC-1")
	if code != 1 || !strings.Contains(stderr, `source "other-jira" fills no issues role for organisation "house"; a ref names a source of house`) {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	// Its own source's ref is the key, on the Env it was asked on.
	e := envHere(t)
	got, args, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{"house-jira:abc-1"})
	if err != nil || got != e || args[0] != "abc-1" {
		t.Fatalf("got %v %v %v", got != e, args, err)
	}
}

func TestANarrowedRunRoutesABareKeyWithoutAsking(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"number":42,"title":"t","state":"open","html_url":"https://example.invalid/42"}`))
	}))
	t.Cleanup(srv.Close)
	c, err := config.Assemble(config.ResolveInput{For: "public"})
	if err != nil || c.ResolutionErr != nil || !c.Resolution.Narrowed {
		t.Fatalf("narrowing: %v %v", err, c.ResolutionErr)
	}
	s, _ := c.Resolution.Source(config.RoleIssues)
	s.Host = strings.TrimPrefix(srv.URL, "http://")
	c.Resolution.Roles[config.RoleIssues] = s
	var stdout, stderr bytes.Buffer
	env := &Env{Cfg: c, Opts: &Options{MaxChars: 6000, JSON: true}, Stdout: &stdout, Stderr: &stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{s.CredentialKey: "NOTAREALTOKEN"},
		aimClientAtTest: func(cl *transport.Client) { cl.SetSchemeForTest("http", srv.Client()) }}
	reg := issueRegistration(c)
	root := &cobra.Command{Use: "antler", SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(reg.build(env, reg.spec))
	root.SetArgs([]string{"issue", "42"})
	root.SetOut(&stdout)
	root.SetErr(&stderr)
	err = root.Execute()
	var amb *ambiguousKeyError
	if errors.As(err, &amb) || (err != nil && strings.Contains(err.Error(), "could be an issue on more than one")) {
		t.Fatalf("a narrowed run refused: %v", err)
	}
}

// Every positional named like a key must be declared, so a new command
// taking one cannot skip the ambiguity step (ruling 6).
func TestEveryCommandTakingAKeyDeclaresItsRole(t *testing.T) {
	keyish := map[string]bool{"key": true, "OTHER-KEY": true, "id": true, "ref": true}
	checked := 0
	for _, r := range registry(config.Builtin()) {
		// A configuration key names a setting, not an entity on a server.
		if r.group == "config" {
			continue
		}
		for i, a := range r.spec.Args {
			if !keyish[a.Name] && !keyish[a.Metavar] {
				continue
			}
			checked++
			if _, ok := r.spec.keyArg(i); !ok {
				t.Errorf("%s %s: positional %q is a key but Spec.Keys does not declare its role", r.group, r.spec.Name, a.Name)
			}
		}
	}
	// The issues group's 15, the code role's 18, the wiki's 3, show and the
	// four log verbs: a floor, so the walk cannot pass by looking at nothing.
	if checked < 41 {
		t.Fatalf("checked %d key positionals; ruling 6 names at least 41", checked)
	}
}

// housePlusProfile is a Jira organisation named house, tracked so a
// repository file may bind it, whose tracker claims HOUSE-<n> and nothing
// else -- so "#42" is only a GitHub or GitLab tracker's.
const housePlusProfile = `{"schema":"3.3","name":"house",` +
	`"sources":{"house-jira":{"kind":"jira","host":"jira.house.example","credentialKey":"house-jira-pat"}},` +
	`"organisations":{"house":{"roles":{"issues":"house-jira"},"trace":"tracked","defaults":{"jira":{"project":"HOUSE"}}}}}`

// Review Focus 1: a bare key only a non-primary tracker claims, on a write,
// is refused naming its ref -- never a comment on that tracker.
func TestABareKeyOnlyAnotherOrganisationClaimsIsRefusedNotRouted(t *testing.T) {
	// primary: a Jira-kind organisation; also: public (GitHub). "#42" is only GitHub's.
	noCredentialRead(t)
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"jiraplus","organisations":{"primary":"house","also":["public"]}}`, housePlusProfile))
	_, stderr, code := runAntler(t, "issue", "comment", "#42", "--message", "x", "--yes")
	if code != 1 || !strings.Contains(stderr, `"#42" is not an issue the primary organisation house's tracker claims, and a bare key never reaches another organisation; name it:`) ||
		!strings.Contains(stderr, "public-github:#42") {
		t.Fatalf("code %d stderr:\n%s", code, stderr)
	}
}

// Review Focus 3: the same refusal when the binding came from a cloned
// .antler/project.json (both organisations tracked, so the file is adopted).
func TestARepositoryFileAlsoOrganisationTakesNoBareKeyWrite(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliRepoFileClone(t, `{"schema":"3.3","name":"jiraplus","organisations":{"primary":"house","also":["public"]}}`, housePlusProfile))
	if out := mustRun(t, "context"); !strings.Contains(out, "project.json") {
		t.Fatalf("the repository file is not in play, so this tests nothing:\n%s", out)
	}
	if b := envHere(t).Cfg.Resolution.Bound; !slices.Equal(b, []string{"house", "public"}) {
		t.Fatalf("the repository file bound %v, so this tests nothing", b)
	}
	_, stderr, code := runAntler(t, "issue", "comment", "#42", "--message", "x", "--yes")
	if code != 1 || !strings.Contains(stderr, "a bare key never reaches another organisation") {
		t.Fatalf("code %d stderr:\n%s", code, stderr)
	}
}

func TestAPRIdBothCodeHostsClaimIsRefusedPerRepo(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliMainlineClone(t))
	_, stderr, code := runAntler(t, "pr", "approve", "7", "--yes")
	if code != 1 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	// One line per repository each code host lists: a number alone does not
	// say in which.
	for _, want := range []string{
		`"7" could be a pull request on more than one of this project's code hosts; name one:`,
		"inhouse-gitlab:inhouse/app!7", "inhouse-gitlab:inhouse/lib!7",
		"public-github:public/antler#7", "public-github:public/site#7",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("want %q in:\n%s", want, stderr)
		}
	}
}

func TestARepoOnlyAnotherCodeHostListsIsStillRefusedForABareId(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	spec := prRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("repo", "public/antler")
	got, _, err := e.route(spec, fs, []string{"7"})
	// public/antler is listed only by public, but a bare id never reaches a
	// non-primary organisation: refused, naming the one ref.
	if err == nil || !strings.Contains(err.Error(), "public-github:public/antler#7") || got != nil {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "inhouse-gitlab") {
		t.Fatalf("the code host that does not list the repo was named:\n%v", err)
	}
	// The primary's own repository is the primary's, without asking.
	fs = showFlags(spec)
	_ = fs.fs.Set("repo", "inhouse/lib")
	if got, args, err := e.route(spec, fs, []string{"7"}); err != nil || got != e || args[0] != "7" {
		t.Fatalf("the primary's repo: %v %v %v", got != e, args, err)
	}
}

func TestAPRRefSetsTheRepoAndRefusesADisagreeingOne(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	spec := prRegistration().spec
	fs := showFlags(spec)
	got, args, err := e.route(spec, fs, []string{"public-github:public/antler#7"})
	if err != nil || got.Cfg.Resolution.Org != "public" || args[0] != "7" || fs.Strings("repo")[0] != "public/antler" {
		t.Fatalf("got %v %v %v", got, args, err)
	}
	fs2 := showFlags(spec)
	_ = fs2.fs.Set("repo", "public/site")
	if _, _, err := e.route(spec, fs2, []string{"public-github:public/antler#7"}); err == nil ||
		!strings.Contains(err.Error(), "--repo public/site and the ref's public/antler disagree") {
		t.Fatalf("got %v", err)
	}
	// The same repository passed twice is one, not a disagreement.
	fs3 := showFlags(spec)
	_ = fs3.fs.Set("repo", "public/antler")
	if got, _, err := e.route(spec, fs3, []string{"public-github:public/antler#7"}); err != nil ||
		got.Cfg.Resolution.Org != "public" || len(fs3.Strings("repo")) != 1 {
		t.Fatalf("got %v %v", fs3.Strings("repo"), err)
	}
	// A GitLab merge request's own sigil.
	fs4 := showFlags(spec)
	if got, args, err := e.route(spec, fs4, []string{"inhouse-gitlab:inhouse/app!7"}); err != nil ||
		got != e || args[0] != "7" || fs4.Strings("repo")[0] != "inhouse/app" {
		t.Fatalf("got %v %v %v", got != e, args, err)
	}
}

// A ref naming another kind of entity is not a key of this role: an issue
// ref handed to pr approve would otherwise approve pull request 42.
func TestARefNamingAnotherKindIsRefusedByName(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	spec := prRegistration().spec
	_, _, err := e.route(spec, showFlags(spec), []string{"public-github:#42"})
	if err == nil || err.Error() != `"public-github:#42" names an issue, and this command takes a pull request (a <source>:<repo>#<id> ref)` {
		t.Fatalf("got %v", err)
	}
	_, _, err = e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{"inhouse-gitlab:inhouse/app!7"})
	if err == nil || !strings.Contains(err.Error(), "names a merge request, and this command takes an issue") {
		t.Fatalf("got %v", err)
	}
}

// (m1) Past the colon the person wrote a ref; one the grammar refuses is
// refused by name, never handed to the primary as a bare key -- with several
// organisations and with one.
func TestARefTheGrammarRefusesIsRefusedNotHandedToThePrimary(t *testing.T) {
	probes := []string{"public-github:#42abc", "public-github:!42", "public-github:#42:x", "public-github:#", "public-github:"}
	check := func(t *testing.T, e *Env) {
		t.Helper()
		for _, typed := range probes {
			got, _, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{typed})
			if err == nil || got != nil || !strings.Contains(err.Error(), typed) {
				t.Errorf("%q: got %v, %v", typed, got != nil, err)
			}
			var amb *ambiguousKeyError
			if errors.As(err, &amb) {
				t.Errorf("%q was read as a bare key: %v", typed, err)
			}
		}
	}
	t.Run("several", func(t *testing.T) {
		t.Chdir(cliMainlineClone(t))
		check(t, envHere(t))
	})
	t.Run("one", func(t *testing.T) { check(t, envHere(t)) })
}

// sharedSourceProfile is two organisations on one Jira and one Bitbucket,
// each with its own project: j3p's is ABC, j3's is XYZ.
const sharedSourceProfile = `{"schema":"3.3","name":"j3",` +
	`"sources":{"j3-jira":{"kind":"jira","host":"jira.j3.example","credentialKey":"j3-jira-pat"},` +
	`"j3-bb":{"kind":"bitbucket","host":"bitbucket.j3.example","credentialKey":"j3-bb-pat"}},` +
	`"organisations":{` +
	`"j3p":{"roles":{"issues":"j3-jira","code":"j3-bb"},"trace":"tracked","defaults":{"jira":{"project":"ABC"},"bitbucket":{"project":"ABC","repos":["one"]}}},` +
	`"j3":{"roles":{"issues":"j3-jira","code":"j3-bb"},"trace":"tracked","defaults":{"jira":{"project":"XYZ"},"bitbucket":{"project":"XYZ","repos":["two"]}}}}}`

// (m2) A key on the primary's own server is the primary's, even when only
// another bound organisation's settings name its project: one server cannot
// be ambiguous with itself, and nothing is refused that the primary reads.
func TestTwoOrganisationsOnOneSourceNeverRefuseAKeyAsAmbiguousWithItself(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"j3proj","organisations":{"primary":"j3p","also":["j3"]}}`, sharedSourceProfile))
	e := envHere(t)
	for _, key := range []string{"XYZ-1", "ABC-1"} {
		got, args, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{key})
		if err != nil || got != e || args[0] != key {
			t.Fatalf("%s: got %v %v %v", key, got != e, args, err)
		}
	}
	// A pull request id in the primary's own repository is the primary's.
	spec := prRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("repo", "one")
	if got, _, err := e.route(spec, fs, []string{"7"}); err != nil || got != e {
		t.Fatalf("pr --repo one: got %v %v", got != e, err)
	}
	// But a bare slug only j3 lists is j3's repository, in j3's project: the
	// primary would read it as ABC/two, another repository's pull request 7.
	// Refused, naming the full ref, as a bare key reaching another
	// organisation always is -- and a write that names it goes there.
	fs = showFlags(spec)
	_ = fs.fs.Set("repo", "two")
	got, _, err := e.route(spec, fs, []string{"7"})
	if err == nil || got != nil || !strings.Contains(err.Error(), "j3-bb:XYZ/two#7") || strings.Contains(err.Error(), "ABC/two") {
		t.Fatalf("pr --repo two: got %v", err)
	}
	// The same through log watch's <repo>/<id>.
	if _, err := e.routeEach(flagLookup{}, "two/7", false, false); err == nil || !strings.Contains(err.Error(), "j3-bb:XYZ/two#7") {
		t.Fatalf("log watch two/7: got %v", err)
	}
}

// Only the primary's source is owned whatever claims there. Two non-primary
// organisations sharing a source are still one candidate -- under the one
// that claims the key, not merely the first that fills the role -- so a key
// only another organisation's server holds is refused, never handed to the
// primary's server.
func TestTwoNonPrimaryOrganisationsOnOneSourceAreOneCandidateUnderTheClaimant(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"three","organisations":{"primary":"house","also":["j3p","j3"]}}`,
		housePlusProfile, sharedSourceProfile))
	e := envHere(t)
	cands, err := e.candidates(config.RoleIssues, "XYZ-1", flagLookup{}, nil)
	if err != nil || len(cands) != 1 || cands[0].Org != "j3" || cands[0].Refs[0] != "j3-jira:XYZ-1" {
		t.Fatalf("got %+v, %v", cands, err)
	}
	if got, _, err := e.route(issueRegistration(e.Cfg).spec, flagLookup{}, []string{"XYZ-1"}); err == nil || got != nil ||
		!strings.Contains(err.Error(), "a bare key never reaches another organisation") {
		t.Fatalf("got %v", err)
	}
}

// A bare pull request id with one organisation is today's path, byte for
// byte, and a ref naming its own source sets the repository.
func TestAPRIdWithOneOrganisationIsUntouched(t *testing.T) {
	e := envHere(t)
	spec := prRegistration().spec
	fs := showFlags(spec)
	got, args, err := e.route(spec, fs, []string{"7"})
	if err != nil || got != e || args[0] != "7" || len(fs.Strings("repo")) != 0 {
		t.Fatalf("got %v %v %v %v", got != e, args, err, fs.Strings("repo"))
	}
	got, args, err = e.route(spec, fs, []string{"house-bitbucket:HSE/house-app#7"})
	if err != nil || got != e || args[0] != "7" || fs.Strings("repo")[0] != "HSE/house-app" {
		t.Fatalf("got %v %v %v %v", got != e, args, err, fs.Strings("repo"))
	}
	if _, _, err := e.route(spec, showFlags(spec), []string{"public-github:public/antler#7"}); err == nil ||
		!strings.Contains(err.Error(), `source "public-github" fills no code role for organisation "house"`) {
		t.Fatalf("got %v", err)
	}
}

// wikiProfile is a Confluence organisation, wa, and a GitLab wiki one, wg,
// whose wiki is the project g/handbook.
const wikiProfile = `{"schema":"3.3","name":"wikis",` +
	`"sources":{"wa-wiki":{"kind":"confluence","host":"wiki.wa.example","credentialKey":"wa-wiki-pat"},` +
	`"wg-gitlab":{"kind":"gitlab","host":"gitlab.wg.example","credentialKey":"wg-gitlab-pat"}},` +
	`"organisations":{` +
	`"wa":{"roles":{"wiki":"wa-wiki"},"trace":"tracked","defaults":{"confluence":{"space":"DOCS"}}},` +
	`"wg":{"roles":{"wiki":"wg-gitlab"},"trace":"tracked","defaults":{"gitlab":{"repos":["g/handbook"]}}}}}`

func TestAPageRoutesByWhatEachWikiClaims(t *testing.T) {
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"docs","organisations":{"primary":"wa","also":["wg"]}}`, wikiProfile))
	e := envHere(t)
	spec := pageRegistration().spec
	route := func(space, typed string) (*Env, []string, error) {
		fs := showFlags(spec)
		if space != "" {
			_ = fs.fs.Set("space", space)
		}
		return e.route(spec, fs, []string{typed})
	}
	// A number is a Confluence page id; GitLab claims nothing without a space.
	if got, _, err := route("", "123"); err != nil || got != e {
		t.Fatalf("123: %v %v", got != e, err)
	}
	// A slug in a project only the GitLab wiki lists is its, and refused.
	for _, typed := range []string{"home", "123"} {
		_, _, err := route("g/handbook", typed)
		if err == nil || !strings.Contains(err.Error(), "wg-gitlab:g/handbook/"+typed) || strings.Contains(err.Error(), "wa-wiki") {
			t.Fatalf("%s: got %v", typed, err)
		}
	}
	// A ref reaches it, and sets --space.
	fs := showFlags(spec)
	got, args, err := e.route(spec, fs, []string{"wg-gitlab:g/handbook/home"})
	if err != nil || got.Cfg.Resolution.Org != "wg" || args[0] != "home" || fs.String("space") != "g/handbook" {
		t.Fatalf("got %v %v %v", got, args, err)
	}
}

// assertWatched fails unless the state file's watch list holds want.
func assertWatched(t *testing.T, want string) {
	t.Helper()
	if w := state.Load(state.Path(), io.Discard).Watch(); !slices.Contains(w, want) {
		t.Fatalf("watching %v, want %q among them", w, want)
	}
}

func TestWatchingABareKeyStoresTheRefOfTheSourceThatClaimsIt(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	// "#42" is claimed by both: refused, as any key command is.
	if _, stderr, code := runAntler(t, "log", "watch", "#42"); code != 1 || !strings.Contains(stderr, "public-github:public/antler#42") {
		t.Fatalf("code %d %s", code, stderr)
	}
	// A ref is stored as typed.
	if _, _, code := runAntler(t, "log", "watch", "public-github:#42"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	assertWatched(t, "public-github:#42")
	// A bare key only the primary claims is stored as the primary's ref.
	if _, stderr, code := runAntler(t, "log", "watch", "inhouse/app#9"); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	assertWatched(t, "inhouse-gitlab:inhouse/app#9")
	// And a ref naming a source nobody binds is refused, not stored.
	if _, stderr, code := runAntler(t, "log", "watch", "other-jira:ABC-1"); code != 1 ||
		!strings.Contains(stderr, `source "other-jira" fills no issues role for project "mainline"`) {
		t.Fatalf("code %d %s", code, stderr)
	}
}

// A remove verb forgets a ref whose source is no longer bound: removing local
// state reaches no server, and refusing would leave the watch stuck in the
// file. Adding one is still refused.
func TestUnwatchAndUnpingForgetARefWhoseSourceIsNotBound(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	const gone = "gone-jira:ABC-1"
	st := state.Load(state.Path(), io.Discard)
	st.SetWatch([]string{gone, "public-github:#42"})
	st.SetPing(gone, 1)
	st.Save(state.Path(), io.Discard)

	if _, stderr, code := runAntler(t, "log", "watch", gone); code != 1 ||
		!strings.Contains(stderr, `source "gone-jira" fills no issues role for project "mainline"`) {
		t.Fatalf("watch: code %d %s", code, stderr)
	}
	if _, stderr, code := runAntler(t, "log", "ping", gone); code != 1 || !strings.Contains(stderr, `source "gone-jira"`) {
		t.Fatalf("ping: code %d %s", code, stderr)
	}
	if _, stderr, code := runAntler(t, "log", "unwatch", gone); code != 0 {
		t.Fatalf("unwatch: code %d %s", code, stderr)
	}
	if _, stderr, code := runAntler(t, "log", "unping", gone); code != 0 {
		t.Fatalf("unping: code %d %s", code, stderr)
	}
	after := state.Load(state.Path(), io.Discard)
	if w := after.Watch(); !slices.Equal(w, []string{"public-github:#42"}) {
		t.Fatalf("watching %v after unwatch", w)
	}
	if _, ok := after.Ping()[gone]; ok {
		t.Fatalf("still chased after unping: %v", after.Ping())
	}
	// A malformed ref is still refused by name in the remove direction.
	if _, stderr, code := runAntler(t, "log", "unwatch", "gone-jira:#42abc"); code != 1 || !strings.Contains(stderr, "gone-jira:#42abc") {
		t.Fatalf("unwatch malformed: code %d %s", code, stderr)
	}
}

// With no --repo, the checkout's origin places a bare pull-request id the
// way --repo would (final review I3), as it already does with one
// organisation (#202). In the primary's own clone `pr 5` and `pr approve 5`
// stay with the primary; in a clone only another organisation lists, the
// id is refused naming that organisation's ref, since a bare id never
// reaches it; with no origin the refusal lists every repository, as before.
func TestTheCheckoutsOriginPlacesABarePullRequestId(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	for _, reg := range []registration{prRegistration(), prReviewRegistration("approve", "approve a pull request")} {
		spec := reg.spec
		e.checkoutOrigin = func() string { return "git@gitlab.inhouse.example:inhouse/app.git" }
		got, args, err := e.route(spec, showFlags(spec), []string{"5"})
		if err != nil || got != e || args[0] != "5" {
			t.Fatalf("%s in the primary's clone: %v", spec.Name, err)
		}

		e.checkoutOrigin = func() string { return "https://github.public.example/public/site.git" }
		_, _, err = e.route(spec, showFlags(spec), []string{"5"})
		var amb *ambiguousKeyError
		if !errors.As(err, &amb) || !amb.onlyOthers || !strings.Contains(err.Error(), "public-github:public/site#5") ||
			strings.Contains(err.Error(), "inhouse-gitlab") || strings.Contains(err.Error(), "public/antler") {
			t.Fatalf("%s in public's clone: %v", spec.Name, err)
		}

		e.checkoutOrigin = func() string { return "" }
		_, _, err = e.route(spec, showFlags(spec), []string{"5"})
		if !errors.As(err, &amb) || amb.onlyOthers || !strings.Contains(err.Error(), "inhouse-gitlab:inhouse/lib!5") ||
			!strings.Contains(err.Error(), "public-github:public/site#5") {
			t.Fatalf("%s with no origin: %v", spec.Name, err)
		}
	}
}

// brokenProfile declares an organisation whose lineage does not resolve: it
// extends one nobody declares.
const brokenProfile = `{"schema":"3.3","name":"broken",` +
	`"sources":{"broken-jira":{"kind":"jira","host":"jira.broken.example","credentialKey":"broken-jira-pat"}},` +
	`"organisations":{"broken":{"extends":"nobody","roles":{"issues":"broken-jira"},"trace":"tracked"}}}`

func cliBrokenAlsoClone(t *testing.T) string {
	t.Helper()
	return cliProjectClone(t, `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public","broken"]},`+
		`"settings":{"gitlab":{"repos":["inhouse/app"]},"github":{"repos":["public/antler"]}}}`, brokenProfile)
}

// A ref naming the source of an organisation the project declares but does
// not read is refused with THAT organisation's reason (final review M2), as
// --for and --all-orgs refuse it -- not as a source of "inhouse, public",
// which reads as a typo.
func TestARefNamingADeclaredButUnresolvableOrganisationsSourceSaysWhy(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliBrokenAlsoClone(t))
	_, stderr, code := runAntler(t, "issue", "broken-jira:ABC-1")
	want := `source "broken-jira" is organisation "broken"'s, which this project binds but does not read: ` +
		`organisation "broken" does not resolve`
	if code != 1 || !strings.Contains(stderr, want) || strings.Contains(stderr, "a ref names a source of") {
		t.Fatalf("code %d\n%s", code, stderr)
	}
	// A source nobody declares still gets the general refusal.
	_, stderr, _ = runAntler(t, "issue", "gone-jira:ABC-1")
	if !strings.Contains(stderr, `source "gone-jira" fills no issues role for project "mainline"`) {
		t.Fatalf("%s", stderr)
	}
}

// And under --all-orgs, the same organisation is its own failed block with
// its lineage's reason (queue G: unboundBlockErr for a broken lineage, not
// only for one that is not installed).
func TestAnAlsoOrganisationWithABrokenLineageIsItsOwnFailedBlock(t *testing.T) {
	h := twoHostHarness(t)
	t.Chdir(cliBrokenAlsoClone(t))
	out, stderr, code := h.run("issues", "--all-orgs")
	if code != 1 || !strings.Contains(out, "── broken ──") ||
		!strings.Contains(stderr, `antler: broken: this project binds it, but it is not read: organisation "broken" does not resolve`) {
		t.Fatalf("code %d\n%s\n%s", code, out, stderr)
	}
	if h.requestsTo("jira.broken.example") != 0 {
		t.Fatalf("the broken organisation's tracker was asked: %v", h.paths)
	}
}

// A GitLab wiki slug may hold a colon, and before refs it was read as one.
// For the wiki role alone, a colon the grammar refuses, or one naming no
// source in the catalog, is still a slug (final review M3), so a single
// organisation's `page Release:notes` reaches its wiki unchanged. A page ref
// naming a real source is still a ref, and an issue key never takes a colon.
func TestAWikiSlugWithAColonIsStillASlug(t *testing.T) {
	e := envHere(t) // house, one organisation
	if len(e.Cfg.Resolution.Bound) != 1 {
		t.Fatalf("want one organisation, got %v", e.Cfg.Resolution.Bound)
	}
	spec := pageRegistration().spec
	for _, slug := range []string{"Release:notes", "nosuchsource:Some/1", "Release:notes#x"} {
		got, args, err := e.route(spec, showFlags(spec), []string{slug})
		if err != nil || got != e || args[0] != slug {
			t.Fatalf("%q: %v %v", slug, args, err)
		}
	}
	// The issues role keeps the strict reading.
	ispec := issueRegistration(e.Cfg).spec
	if _, _, err := e.route(ispec, showFlags(ispec), []string{"Release:notes"}); err == nil {
		t.Fatal("an issue key with a colon prefix was taken as bare")
	}
}

// A refusal promises its candidates are runnable (queue B): every ref it
// prints, passed back, routes -- to the organisation the refusal named --
// rather than being refused in turn as naming no repository. With one
// repository a tracker's `#42` already places it, so the short form stays.
func TestEveryCandidateARefusalPrintsRoutesWhenPassedBack(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliMainlineClone(t))
	e := envHere(t)
	spec := issueRegistration(e.Cfg).spec
	_, _, err := e.route(spec, showFlags(spec), []string{"#42"})
	var amb *ambiguousKeyError
	if !errors.As(err, &amb) {
		t.Fatalf("want a refusal, got %v", err)
	}
	n := 0
	for _, c := range amb.cands {
		if len(c.Refs) != 2 {
			t.Fatalf("%s: refs %v, want one per configured repository", c.Org, c.Refs)
		}
		for _, r := range c.Refs {
			n++
			got, args, err := e.route(spec, showFlags(spec), []string{r})
			if err != nil || got.Cfg.Resolution.Org != c.Org || !strings.HasSuffix(args[0], "#42") || !strings.Contains(args[0], "/") {
				t.Fatalf("%s did not route back to %s: %v %v", r, c.Org, args, err)
			}
		}
	}
	if n != 4 {
		t.Fatalf("checked %d refs", n)
	}
}

func TestATrackerWithOneRepositoryKeepsTheShortCandidate(t *testing.T) {
	noCredentialRead(t)
	t.Chdir(cliOneRepoMainline(t))
	e := envHere(t)
	spec := issueRegistration(e.Cfg).spec
	_, _, err := e.route(spec, showFlags(spec), []string{"#42"})
	var amb *ambiguousKeyError
	if !errors.As(err, &amb) || !strings.Contains(err.Error(), "public-github:#42 ") || strings.Contains(err.Error(), "public/antler#42") {
		t.Fatalf("one repository each: %v", err)
	}
}

// When the primary and another organisation on its own code host both list
// a slug, the primary keeps it (queue G; Task 4's ruling): the slug is in
// the primary's own project, and primary first is the phase's rule.
func TestASlugThePrimaryAndAnotherOrganisationBothListStaysWithThePrimary(t *testing.T) {
	const both = `{"schema":"3.3","name":"j4",` +
		`"sources":{"j4-bb":{"kind":"bitbucket","host":"bitbucket.j4.example","credentialKey":"j4-bb-pat"}},` +
		`"organisations":{` +
		`"j4p":{"roles":{"code":"j4-bb"},"trace":"tracked","defaults":{"bitbucket":{"project":"ABC","repos":["both"]}}},` +
		`"j4":{"roles":{"code":"j4-bb"},"trace":"tracked","defaults":{"bitbucket":{"project":"XYZ","repos":["both","two"]}}}}}`
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"j4proj","organisations":{"primary":"j4p","also":["j4"]}}`, both))
	e := envHere(t)
	spec := prRegistration().spec
	fs := showFlags(spec)
	_ = fs.fs.Set("repo", "both")
	if got, args, err := e.route(spec, fs, []string{"7"}); err != nil || got != e || args[0] != "7" {
		t.Fatalf("pr --repo both: %v %v", args, err)
	}
}

// Two wikis both claiming a page id are refused naming "wikis", not
// "trackers" (queue G).
func TestAPageIdTwoWikisClaimIsRefusedNamingWikis(t *testing.T) {
	const two = `{"schema":"3.3","name":"twowikis",` +
		`"sources":{"w1-wiki":{"kind":"confluence","host":"wiki.w1.example","credentialKey":"w1-wiki-pat"},` +
		`"w2-wiki":{"kind":"confluence","host":"wiki.w2.example","credentialKey":"w2-wiki-pat"}},` +
		`"organisations":{` +
		`"w1":{"roles":{"wiki":"w1-wiki"},"trace":"tracked","defaults":{"confluence":{"space":"ONE"}}},` +
		`"w2":{"roles":{"wiki":"w2-wiki"},"trace":"tracked","defaults":{"confluence":{"space":"TWO"}}}}}`
	noCredentialRead(t)
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"docs2","organisations":{"primary":"w1","also":["w2"]}}`, two))
	_, stderr, code := runAntler(t, "page", "123")
	if code != 1 || !strings.Contains(stderr, `"123" could be a page on more than one of this project's wikis; name one:`) ||
		!strings.Contains(stderr, "w1-wiki:ONE/123") || !strings.Contains(stderr, "w2-wiki:TWO/123") {
		t.Fatalf("code %d\n%s", code, stderr)
	}
}

// status labels a watched GitLab issue as an issue when it is another bound
// organisation's (final review M7): narrowed to public (GitHub), the
// primary inhouse's GitLab issue used to print as "PR #5".
func TestStatusLabelsAnotherOrganisationsGitLabIssueAsAnIssue(t *testing.T) {
	t.Chdir(cliOneRepoMainline(t))
	env, _, _ := multiorgEnv(t, "public")
	if got := env.watchedLabel("inhouse-gitlab:inhouse/app#5"); got != "inhouse/app#5" {
		t.Fatalf("got %q", got)
	}
	if got := env.watchedLabel("public-github:public/antler#5"); got != "PR #5 · public/antler" {
		t.Fatalf("the acting GitHub's pull request: %q", got)
	}
}

// With one organisation whose tracker is GitHub and whose code host is
// another source, a watched <path>#<n> on the tracker is an issue and is
// labelled as one (re-review N2, a deliberate change recorded in the
// CHANGELOG): it used to print "PR #5 · o/r".
func TestStatusLabelsAHashKeyedTrackersIssueAsAnIssueWithOneOrganisation(t *testing.T) {
	const solo = `{"schema":"3.3","name":"solo",` +
		`"sources":{"solo-gh":{"kind":"github","host":"api.github.solo.example","credentialKey":"solo-gh-pat"},` +
		`"solo-bb":{"kind":"bitbucket","host":"bitbucket.solo.example","credentialKey":"solo-bb-pat"}},` +
		`"organisations":{"solo":{"roles":{"issues":"solo-gh","code":"solo-bb"},"trace":"tracked"}}}`
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"soloproj","organisations":{"primary":"solo"}}`, solo))
	e := envHere(t)
	if got := e.watchedLabel("solo-gh:o/r#5"); got != "o/r#5" {
		t.Fatalf("got %q", got)
	}
	if got := e.watchedLabel("solo-bb:P/r#5"); got != "PR #5 · P/r" {
		t.Fatalf("the code host's pull request: %q", got)
	}
}

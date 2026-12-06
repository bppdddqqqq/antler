package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// mainlineSettings is the mainline project's settings: one section for the
// primary's kind (gitlab) and one for the also organisation's (github).
const mainlineSettings = `{"gitlab":{"repos":["inhouse/app","inhouse/lib"]},"github":{"repos":["public/antler","public/site"]}}`

// multiorgEnv is a home of its own holding the multiorg fixture profiles and
// the suite's house profile, an absent user config, and nothing selected.
// Resolution is the subject of every test using it, so $ANTLER_PROJECT is
// cleared here; a test that sets it does so afterwards. Calling it twice in
// one test sets the home up once.
func multiorgEnv(t *testing.T) {
	t.Helper()
	if os.Getenv("ANTLER_TEST_MULTIORG_HOME") != "" {
		return
	}
	home := t.TempDir()
	t.Setenv("ANTLER_TEST_MULTIORG_HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	fixtures := filepath.Join("..", "..", "tests", "fixtures", "profiles")
	paths, err := filepath.Glob(filepath.Join(fixtures, "multiorg", "*.json"))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no multiorg fixtures: %v", err)
	}
	paths = append(paths, filepath.Join(fixtures, "suite", "house.json"))
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		putFile(t, filepath.Join(UserProfileDir(), filepath.Base(p)), string(raw))
	}
}

// mainlineClone writes the central project config mainline -- primary
// inhouse, also public -- rooted at a fresh directory, and returns that root.
func mainlineClone(t *testing.T) string {
	t.Helper()
	multiorgEnv(t)
	root := t.TempDir()
	putFile(t, filepath.Join(UserProjectDir(), "mainline.json"),
		`{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public"]},"roots":["`+root+`"],"settings":`+mainlineSettings+`}`)
	return root
}

// assembleIn is Assemble standing in dir with --for set to forName.
func assembleIn(t *testing.T, dir, forName string) *Config {
	t.Helper()
	multiorgEnv(t)
	c, err := Assemble(ResolveInput{For: forName, Cwd: dir, SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResolutionErr != nil {
		t.Fatalf("resolution: %v", c.ResolutionErr)
	}
	return c
}

// resolveIn is assembleIn's resolution.
func resolveIn(t *testing.T, dir, forName string) *Resolution {
	t.Helper()
	return assembleIn(t, dir, forName).Resolution
}

func TestABoundResolutionNamesItsPrimaryAndItsSet(t *testing.T) {
	r := resolveIn(t, mainlineClone(t), "") // cwd under mainline's roots; ANTLER_PROJECT cleared
	if r.Project != "mainline" || r.Org != "inhouse" || r.Primary != "inhouse" || r.Narrowed {
		t.Fatalf("got project=%q org=%q primary=%q narrowed=%v", r.Project, r.Org, r.Primary, r.Narrowed)
	}
	if !reflect.DeepEqual(r.Bound, []string{"inhouse", "public"}) {
		t.Fatalf("Bound = %v", r.Bound)
	}
}

func TestForNamingABoundOrganisationNarrowsWithinTheProject(t *testing.T) {
	r := resolveIn(t, mainlineClone(t), "public")
	if r.Project != "mainline" || r.Org != "public" || r.Primary != "inhouse" || !r.Narrowed {
		t.Fatalf("got project=%q org=%q primary=%q narrowed=%v", r.Project, r.Org, r.Primary, r.Narrowed)
	}
	if !strings.HasPrefix(r.Reason, `--for flag, within project "mainline" (roots match`) {
		t.Fatalf("reason %q", r.Reason)
	}
	if s, _ := r.Source(RoleIssues); s.Name != "public-github" {
		t.Fatalf("the narrowed issues role is %q", s.Name)
	}
}

// A narrowing is a --for run, whatever placed the project it narrows: the
// rule says so, so `context --json` never reports it as placed (its contract,
// and what the write queue reads to decide whether antler belongs here).
func TestANarrowingReportsTheForRuleNotThePlacementItNarrows(t *testing.T) {
	r := resolveIn(t, mainlineClone(t), "public")
	if !r.Narrowed || r.Rule != RuleFor || r.Rule.Placed() {
		t.Fatalf("narrowed=%v rule=%q placed=%v", r.Narrowed, r.Rule, r.Rule.Placed())
	}
}

// --for naming the primary narrows too: the run was asked to act as one
// bound organisation, whichever it is.
func TestForNamingThePrimaryIsANarrowingToo(t *testing.T) {
	r := resolveIn(t, mainlineClone(t), "inhouse")
	if r.Project != "mainline" || r.Org != "inhouse" || !r.Narrowed {
		t.Fatalf("got %+v", r)
	}
}

// org: is the organisation spelled unambiguously, and narrows the same way;
// a project selection never narrows.
func TestForOrgQualifiedNarrowsAndForAProjectDoesNot(t *testing.T) {
	root := mainlineClone(t)
	if r := resolveIn(t, root, "org:public"); r.Project != "mainline" || r.Org != "public" || !r.Narrowed {
		t.Fatalf("org:public: %+v", r)
	}
	if r := resolveIn(t, root, "mainline"); r.Project != "mainline" || r.Org != "inhouse" || r.Narrowed {
		t.Fatalf("mainline: %+v", r)
	}
}

func TestForNamingAnUnboundOrganisationLeavesTheProjectAsToday(t *testing.T) {
	r := resolveIn(t, mainlineClone(t), "house")
	if r.Project != "" || r.Org != "house" || r.Narrowed || !reflect.DeepEqual(r.Bound, []string{"house"}) {
		t.Fatalf("got %+v", r)
	}
}

func TestAnEnvProjectNamingABoundOrganisationDoesNotNarrow(t *testing.T) {
	root := mainlineClone(t)
	t.Setenv("ANTLER_PROJECT", "public") // the subject is resolution
	r := resolveIn(t, root, "")
	if r.Project != "" || r.Org != "public" || r.Narrowed {
		t.Fatalf("$ANTLER_PROJECT must keep its meaning: %+v", r)
	}
}

func TestProjectSettingsFollowTheKindTheyName(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "") // mainline settings: see mainlineSettings
	pub, err := c.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	if got := pub.Eff.Strings("github", "repos"); !reflect.DeepEqual(got, []string{"public/antler", "public/site"}) {
		t.Fatalf("github settings did not reach the also organisation: %v", got)
	}
	// A kind the primary uses stays the primary's.
	if got := pub.Eff.Strings("gitlab", "repos"); leaksAny(got, "inhouse/app", "inhouse/lib") {
		t.Fatalf("the primary's gitlab section reached another organisation: %v", got)
	}
	if got := c.Eff.Strings("gitlab", "repos"); !reflect.DeepEqual(got, []string{"inhouse/app", "inhouse/lib"}) {
		t.Fatalf("the primary lost its own: %v", got)
	}
	if pub.Resolution.Org != "public" || pub.Resolution.Narrowed || c.Resolution.Org != "inhouse" {
		t.Fatalf("ForBound changed who acts: %+v / %+v", pub.Resolution, c.Resolution)
	}
	if same, err := c.ForBound("inhouse"); err != nil || same != c {
		t.Fatalf("ForBound of the acting organisation is the configuration itself: %v", err)
	}
}

// Under a --for narrowing the same rule applies: the narrowed configuration
// is the also organisation's view, built by the same layering.
func TestANarrowedRunReadsTheKindRulesView(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "public")
	if got := c.Eff.Strings("github", "repos"); !reflect.DeepEqual(got, []string{"public/antler", "public/site"}) {
		t.Fatalf("github: %v", got)
	}
	if got := c.Eff.Strings("gitlab", "repos"); leaksAny(got, "inhouse/app", "inhouse/lib") {
		t.Fatalf("the primary's gitlab section reached a narrowed run: %v", got)
	}
	back, err := c.ForBound("inhouse")
	if err != nil {
		t.Fatal(err)
	}
	if got := back.Eff.Strings("gitlab", "repos"); !reflect.DeepEqual(got, []string{"inhouse/app", "inhouse/lib"}) {
		t.Fatalf("the primary built from a narrowed run lost its own: %v", got)
	}
	if !back.Resolution.Narrowed {
		t.Fatal("routing to another bound organisation is not a narrowing, and must not clear one either")
	}
}

func TestForBoundRefusesAnOrganisationTheProjectDoesNotBind(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "")
	if _, err := c.ForBound("house"); err == nil || !strings.Contains(err.Error(), `organisation "house" is not bound to project "mainline" (it binds inhouse, public)`) {
		t.Fatalf("got %v", err)
	}
}

func TestPrimarySourceIsThePrimarysEvenWhenNarrowed(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "public")
	if s, _ := c.PrimarySource(RoleIssues); s.Name != "inhouse-gitlab" {
		t.Fatalf("PrimarySource = %q", s.Name)
	}
}

func TestASingleOrganisationResolutionIsUnchanged(t *testing.T) {
	r := resolveIn(t, t.TempDir(), "house")
	if r.Primary != "house" || !reflect.DeepEqual(r.Bound, []string{"house"}) || r.Narrowed {
		t.Fatalf("got %+v", r)
	}
}

// An also organisation that does not resolve is a clash (Task 1) and absent
// from Bound, so nothing can be narrowed or routed to it; --for naming it
// is refused by Resolvable's own reason.
func TestAnUnresolvableAlsoIsNotBoundAndCannotBeNarrowedTo(t *testing.T) {
	multiorgEnv(t)
	root := t.TempDir()
	putFile(t, filepath.Join(UserProjectDir(), "mainline.json"),
		`{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public","ghost"]},"roots":["`+root+`"]}`)
	r := resolveIn(t, root, "")
	if !reflect.DeepEqual(r.Bound, []string{"inhouse", "public"}) {
		t.Fatalf("Bound = %v", r.Bound)
	}
	c, err := Assemble(ResolveInput{For: "ghost", Cwd: root, SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResolutionErr == nil || c.Resolution != nil {
		t.Fatalf("--for an undeclared organisation resolved: %+v", c.Resolution)
	}
}

// A bound organisation whose chain is broken stays out of Bound, and --for
// naming it is refused with the chain's own reason rather than narrowing.
func TestABrokenAlsoOrganisationCannotBeNarrowedTo(t *testing.T) {
	multiorgEnv(t)
	putFile(t, filepath.Join(UserProfileDir(), "broken.json"),
		`{"schema":"3.3","name":"broken","organisations":{"broken":{"extends":"nowhere","trace":"tracked"}}}`)
	root := t.TempDir()
	putFile(t, filepath.Join(UserProjectDir(), "mainline.json"),
		`{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public","broken"]},"roots":["`+root+`"]}`)
	if r := resolveIn(t, root, ""); !reflect.DeepEqual(r.Bound, []string{"inhouse", "public"}) {
		t.Fatalf("Bound = %v", r.Bound)
	}
	c, err := Assemble(ResolveInput{For: "broken", Cwd: root, SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.ResolutionErr == nil || c.Resolution != nil {
		t.Fatalf("--for a broken organisation resolved: %+v", c.Resolution)
	}
}

// A project binding one organisation is every setup before schema 3.3, and
// --for its organisation leaves it exactly as it always has -- even on a
// machine where another project binds several.
func TestForInAProjectBindingOneOrganisationStillLeavesIt(t *testing.T) {
	mainlineClone(t)
	solo := t.TempDir()
	putFile(t, filepath.Join(UserProjectDir(), "solo.json"),
		`{"schema":"3.3","name":"solo","organisations":{"primary":"house"},"roots":["`+solo+`"],"settings":{"jira":{"project":"SOLO"}}}`)
	c := assembleIn(t, solo, "house")
	r := c.Resolution
	if r.Project != "" || r.Org != "house" || r.Narrowed || r.Reason != "--for flag" {
		t.Fatalf("got %+v", r)
	}
	if got := c.Eff.String("jira", "project"); got != "HOUSE" {
		t.Fatalf("the project's settings reached a run that left it: %q", got)
	}
}

// A linked worktree outside mainline's roots is still mainline's clone
// through its main checkout, and --for narrows there too.
func TestForNarrowsInAWorktreeOfABoundProject(t *testing.T) {
	root := mainlineClone(t)
	wt := t.TempDir()
	c, err := Assemble(ResolveInput{For: "public", Cwd: wt, SkipMarker: true,
		MainCheckout: func(dir string) string {
			if dir == wt {
				return root
			}
			return ""
		}})
	if err != nil || c.ResolutionErr != nil {
		t.Fatalf("%v / %v", err, c.ResolutionErr)
	}
	r := c.Resolution
	if r.Project != "mainline" || r.Org != "public" || !r.Narrowed ||
		r.Reason != `--for flag, within project "mainline" (roots match (main checkout of this worktree))` {
		t.Fatalf("got %+v", r)
	}
}

// ForBound rebuilds roles for another organisation, and those roles carry no
// account email until the person's own sources block is applied to them
// again -- or a routed Cloud read would go out with none.
func TestForBoundReappliesTheAccountEmailOfTheBoundOrganisationsSource(t *testing.T) {
	root := mainlineClone(t)
	cfg := filepath.Join(t.TempDir(), "config.json")
	putFile(t, cfg, `{"sources":{"public-github":{"accountEmail":"me@public.example"}}}`)
	t.Setenv("ANTLER_CONFIG", cfg)
	c := assembleIn(t, root, "")
	pub, err := c.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := pub.Resolution.Source(RoleIssues); s.Name != "public-github" || s.AccountEmail != "me@public.example" {
		t.Fatalf("the bound organisation's source lost its email: %+v", s)
	}
}

// Routing changes who acts and nothing else: the run's own reason stands,
// rather than a narrowing's that no --for asked for.
func TestForBoundKeepsTheRunsOwnReason(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "")
	pub, err := c.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	if pub.Resolution.Reason != c.Resolution.Reason || strings.Contains(pub.Resolution.Reason, "--for") {
		t.Fatalf("reason %q, the run's was %q", pub.Resolution.Reason, c.Resolution.Reason)
	}
}

func TestForBoundWithNothingResolvedAndNoErrorStillRefuses(t *testing.T) {
	if got, err := (&Config{}).ForBound("public"); err == nil || got != nil {
		t.Fatalf("got %v, %v", got, err)
	}
}

// A configuration ForBound built can itself route to another bound
// organisation: an --all-orgs block of `antler log` acts as an also
// organisation and reads a watch naming the primary's source through it.
// It used to refuse as "not assembled", because the copy dropped the
// person's own configuration every rebuild starts from.
func TestAConfigurationForBoundBuiltCanRouteAgain(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "")
	pub, err := c.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	back, err := pub.ForBound("inhouse")
	if err != nil {
		t.Fatalf("a bound organisation's configuration could not route back: %v", err)
	}
	if back.Resolution.Org != "inhouse" {
		t.Fatalf("acting: %q", back.Resolution.Org)
	}
	if got := back.Eff.Strings("gitlab", "repos"); !reflect.DeepEqual(got, []string{"inhouse/app", "inhouse/lib"}) {
		t.Fatalf("the primary rebuilt from a routed configuration lost its own: %v", got)
	}
	if got, want := back.Eff.Strings("github", "repos"), c.Eff.Strings("github", "repos"); !reflect.DeepEqual(got, want) {
		t.Fatalf("the rebuilt primary is not the primary's own view: %v, want %v", got, want)
	}
}

// leaksAny reports whether got holds any of the primary's values. A leak
// need not be the whole list: one repository merged into another
// organisation's view is the same defect, and an exact-match check would
// pass it.
func leaksAny(got []string, primary ...string) bool {
	for _, g := range got {
		for _, p := range primary {
			if g == p {
				return true
			}
		}
	}
	return false
}

// Follow-up 8: a command asking about the same bound organisation twice --
// auth's scope helpers, a ref per watched key -- gets the configuration built
// the first time, never a second build. A copy does not share it, and a
// refusal is not remembered.
func TestForBoundBuildsEachBoundOrganisationOnce(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "")
	a, err := c.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.ForBound("public")
	if err != nil || a != b {
		t.Fatalf("a second ForBound(public) built another configuration: %p %p %v", a, b, err)
	}
	if n := c.copy(); n.boundBuilt != nil {
		t.Fatal("a copy shares its original's built organisations")
	}
	if _, err := c.ForBound("ghost"); err == nil {
		t.Fatal("an organisation the project does not bind was built")
	}
	if _, ok := c.boundBuilt["ghost"]; ok {
		t.Fatal("a refusal was remembered as a build")
	}
}

// Ruling 12's memo is guarded by a package mutex, and two callers asking at
// once still get one configuration between them. Run under -race this is
// also what notices the lock gone.
func TestForBoundHandsConcurrentCallersOneBuild(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "")
	const n = 16
	got := make([]*Config, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], _ = c.ForBound("public")
		}()
	}
	wg.Wait()
	for i, g := range got {
		if g == nil || g != got[0] {
			t.Fatalf("caller %d got %p, caller 0 got %p: concurrent callers built more than once", i, g, got[0])
		}
	}
}

// A by-value copy keeps the memo's fields, so it must notice it is not what
// they were built for: it builds its own, and leaves its original's alone.
func TestAByValueCopyOfAConfigBuildsItsOwnBoundOrganisations(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "")
	a, err := c.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	v := *c
	b, err := v.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	if b == a {
		t.Fatal("a by-value copy was answered from its original's memo")
	}
	if again, _ := c.ForBound("public"); again != a || c.boundBuilt["public"] != a {
		t.Fatal("a by-value copy's build replaced its original's")
	}
}

// A Config whose Resolution was replaced asks a different question, and is
// not answered with what was built for the old one.
func TestAReplacedResolutionIsNotAnsweredFromTheMemo(t *testing.T) {
	c := assembleIn(t, mainlineClone(t), "")
	a, err := c.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	r := *c.Resolution
	c.Resolution = &r
	b, err := c.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	if b == a {
		t.Fatal("a configuration built for the old resolution answered the new one")
	}
}

// One organisation's build never answers for another's, from the run's
// Config or from a bound one routing on.
func TestForBoundKeepsEachOrganisationsBuildApart(t *testing.T) {
	multiorgEnv(t)
	root := t.TempDir()
	putFile(t, filepath.Join(UserProjectDir(), "trio.json"),
		`{"schema":"3.3","name":"trio","organisations":{"primary":"inhouse","also":["public","house"]},"roots":["`+root+`"]}`)
	c := assembleIn(t, root, "")
	built := map[string]*Config{}
	for _, org := range []string{"public", "house", "public", "house"} {
		bc, err := c.ForBound(org)
		if err != nil {
			t.Fatal(err)
		}
		if bc.Resolution.Org != org {
			t.Fatalf("ForBound(%s) acts as %s", org, bc.Resolution.Org)
		}
		if prev, ok := built[org]; ok && prev != bc {
			t.Fatalf("ForBound(%s) built twice", org)
		}
		built[org] = bc
	}
	if built["public"] == built["house"] {
		t.Fatal("two organisations share one build")
	}
	// The public build routing back: its own memo, never the run's.
	back, err := built["public"].ForBound("inhouse")
	if err != nil {
		t.Fatal(err)
	}
	if back == c || back.Resolution.Org != "inhouse" {
		t.Fatalf("routing back to inhouse from public gave %p acting as %s", back, back.Resolution.Org)
	}
	if h, _ := built["public"].ForBound("house"); h == built["house"] {
		t.Fatal("a bound configuration was answered from the run's memo")
	}
}

// Two Configs in one process -- two Envs in a test, the TUI's one per
// organisation -- each build their own.
func TestTwoConfigurationsDoNotShareBoundOrganisations(t *testing.T) {
	root := mainlineClone(t)
	c1 := assembleIn(t, root, "")
	c2 := assembleIn(t, root, "")
	a, err := c1.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	if c2.boundBuilt != nil {
		t.Fatal("one configuration's build reached another's memo")
	}
	b, err := c2.ForBound("public")
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("two configurations share one bound organisation's build")
	}
}

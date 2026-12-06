package tui

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

var (
	publicSection       = config.Section{Title: "Public PRs", Role: config.RoleCode, From: "public"}
	publicIssuesSection = config.Section{Title: "Public issues", Role: config.RoleIssues, From: "public"}
)

// twoOrgs is a dashboard whose sections read the acting organisation and
// "public", each with its own adapters and writers. Both organisations carry
// a PROJ/repo-one#823, with different titles, so a row answered by the wrong
// one shows the wrong title.
type twoOrgs struct {
	opts              Options
	rootMade, pubMade *[]*fakeWriter
	pubCode           *fakeCode
	pubIssues         *fakeIssues
	opened, copied    *[]string
}

func twoOrgOptions(t *testing.T, sections ...config.Section) twoOrgs {
	t.Helper()
	if len(sections) == 0 {
		sections = []config.Section{mineSection, publicSection}
	}
	opts := dashOptions(t, sections...)
	rootMade, pubMade := &[]*fakeWriter{}, &[]*fakeWriter{}
	writer := func(made *[]*fakeWriter) func(bool) (forge.CodeWriter, *bytes.Buffer, error) {
		return func(dryRun bool) (forge.CodeWriter, *bytes.Buffer, error) {
			var buf bytes.Buffer
			w := &fakeWriter{buf: &buf, dryRun: dryRun}
			*made = append(*made, w)
			return w, &buf, nil
		}
	}
	opened, copied := &[]string{}, &[]string{}
	opts.NewWriter = writer(rootMade)
	opts.openFn = func(u string) error { *opened = append(*opened, u); return nil }
	opts.copyFn = func(s string) (string, error) { *copied = append(*copied, s); return "pbcopy", nil }
	opts.URLForIssue = func(k string) string { return "https://root.invalid/" + k }
	repo := forge.ParseRepoRef("PROJ/repo-one")
	theirs := forge.PullRequest{ID: 823, Title: "Theirs", State: "open", URL: "https://public.invalid/823"}
	pubCode := &fakeCode{me: "pubbot", prs: []forge.PullRequest{theirs}, pr: &theirs}
	pubIssues := &fakeIssues{issues: []tracker.Issue{{Key: "#7", Summary: "Their issue", Status: "open"}}}
	opts.Orgs = map[string]Options{"public": {
		Org: "public", Code: pubCode, Issues: pubIssues, Repo: repo, Repos: []forge.RepoRef{repo},
		RepoFor:       func(string) (forge.RepoRef, error) { return repo, nil },
		SectionIssues: sectionQueryStub, NewWriter: writer(pubMade),
		URLForIssue: func(k string) string { return "https://public.invalid/" + k },
	}}
	return twoOrgs{opts: opts, rootMade: rootMade, pubMade: pubMade, pubCode: pubCode, pubIssues: pubIssues,
		opened: opened, copied: copied}
}

func mustForOrg(t *testing.T, o Options, org string) Options {
	t.Helper()
	f, ok := o.forOrg(org)
	if !ok {
		t.Fatalf("no options for %q", org)
	}
	return f
}

func TestAFromSectionReadsItsOwnOrganisation(t *testing.T) {
	tw := twoOrgOptions(t)
	s := newSession(t, tw.opts, 100, 24)
	s.press("l")
	sc := s.screen()
	if !sc.contains("Public PRs @public") || !sc.contains("Theirs") || sc.contains("Fix the thing") {
		t.Fatalf("the public tab did not show public's rows:\n%s", sc)
	}
	if tw.pubCode.calls != 1 {
		t.Fatalf("public's code host was listed %d times, want 1", tw.pubCode.calls)
	}
	s.assertFrame(t)
}

// Ruling 9, the TUI half: a write on that tab is previewed AND sent through
// public's writer, and the acting writer is never built.
func TestAWriteOnAnotherOrganisationsRowUsesThatOrganisationsWriter(t *testing.T) {
	tw := twoOrgOptions(t)
	s := newSession(t, tw.opts, 100, 24)
	// A dashboard code row binds no review key (only C), so the write is made
	// where it is anywhere else: on the pull request's own screen.
	s.press("l", "enter", "v", "y")
	if len(*tw.rootMade) != 0 {
		t.Fatalf("the acting organisation's writer was built %d times for public's row", len(*tw.rootMade))
	}
	var sent []string
	for _, w := range *tw.pubMade {
		sent = append(sent, w.sent...)
	}
	if len(*tw.pubMade) != 2 || len(sent) != 1 || sent[0] != "POST /pull-requests/823/participants" {
		t.Fatalf("public's writer was built %d times and sent %v", len(*tw.pubMade), sent)
	}
}

func TestAWriteSpecForAnOrganisationWithNoOptionsIsRefusedByName(t *testing.T) {
	tw := twoOrgOptions(t)
	m := newModel(tw.opts)
	spec := approveSpec()
	spec.Org = "ghost"
	m.beginWrite(spec)
	want := fmt.Sprintf(noOrgWrite, "ghost", "ghost")
	if m.status != want || m.modal != nil || len(*tw.rootMade) != 0 {
		t.Fatalf("status %q, modal %v, built %d", m.status, m.modal, len(*tw.rootMade))
	}
}

// Review focus 2.
func TestReadOnlyHoldsOnAnotherOrganisationsRow(t *testing.T) {
	tw := twoOrgOptions(t)
	tw.opts.ReadOnly = true
	pub := tw.opts.Orgs["public"]
	pub.ReadOnly = false // what internal/cli might build; the root's must win
	tw.opts.Orgs["public"] = pub
	s := newSession(t, tw.opts, 100, 24)
	s.press("l", "enter", "v")
	if s.m.modal != nil || len(*tw.rootMade)+len(*tw.pubMade) != 0 {
		t.Fatal("--read-only did not hold on another organisation's row")
	}
	if _, _, err := writerFor(mustForOrg(t, tw.opts, "public"), false); err == nil {
		t.Fatal("the writer itself accepted a write under --read-only")
	}
}

// Ruling 18 and review focus 8.
func TestAHandedOverCommandForAForeignRowNamesItsOrganisation(t *testing.T) {
	tw := twoOrgOptions(t)
	s := newSession(t, tw.opts, 100, 24)
	s.press("v")
	if want := fmt.Sprintf(writeHint, "antler pr approve 823 --repo PROJ/repo-one"); s.m.status != want {
		t.Fatalf("the acting row's hint moved: %q, want %q", s.m.status, want)
	}
	s.press("l", "v")
	cmd := "antler pr approve 823 --repo PROJ/repo-one --for public"
	if want := fmt.Sprintf(writeHint, cmd); s.m.status != want {
		t.Fatalf("public's row hands over %q, want %q", s.m.status, want)
	}
	s.press("y")
	if len(*tw.copied) != 1 || (*tw.copied)[0] != cmd {
		t.Fatalf("y copied %q, want %q", *tw.copied, cmd)
	}

	ro := twoOrgOptions(t)
	ro.opts.ReadOnly = true
	s2 := newSession(t, ro.opts, 100, 24)
	s2.press("l", "v")
	if want := fmt.Sprintf(readOnlyHint, cmd); s2.m.status != want {
		t.Fatalf("read-only hint %q, want %q", s2.m.status, want)
	}
}

// Final review I1: under a narrowing --for the root's rows are the narrowed
// organisation's, and a shell in the same clone acts as the primary -- so the
// command handed over for one of them names --for that organisation, in the
// write hint, in what y copies, in the read-only hint and for a Rowless key
// on the root's screen. A from tab still names its own. With nothing
// narrowed the root's commands carry none, which the test above pins.
func TestAHandedOverCommandUnderANarrowingForNamesTheNarrowedOrganisation(t *testing.T) {
	tw := twoOrgOptions(t)
	tw.opts.Narrowed = "sharer"
	s := newSession(t, tw.opts, 100, 24)
	s.press("v")
	cmd := "antler pr approve 823 --repo PROJ/repo-one --for sharer"
	if want := fmt.Sprintf(writeHint, cmd); s.m.status != want {
		t.Fatalf("the narrowed root's row hands over %q, want %q", s.m.status, want)
	}
	s.press("y")
	if len(*tw.copied) != 1 || (*tw.copied)[0] != cmd {
		t.Fatalf("y copied %q, want %q", *tw.copied, cmd)
	}
	s.press("l", "v")
	if want := fmt.Sprintf(writeHint, "antler pr approve 823 --repo PROJ/repo-one --for public"); s.m.status != want {
		t.Fatalf("public's row under a narrowed run hands over %q, want %q", s.m.status, want)
	}

	ro := twoOrgOptions(t)
	ro.opts.Narrowed = "sharer"
	ro.opts.ReadOnly = true
	s2 := newSession(t, ro.opts, 100, 24)
	s2.press("v")
	if want := fmt.Sprintf(readOnlyHint, cmd); s2.m.status != want {
		t.Fatalf("read-only hint %q, want %q", s2.m.status, want)
	}
	s2.press("I")
	if want := fmt.Sprintf(readOnlyHint, `antler issue create -s "..." --for sharer`); s2.m.status != want {
		t.Fatalf("I on the narrowed root's screen said %q, want %q", s2.m.status, want)
	}
}

func TestAFromSectionsBadgesUseItsOwnLogin(t *testing.T) {
	tw := twoOrgOptions(t)
	s := newSession(t, tw.opts, 100, 24)
	s.press("l") // public's section is fetched, and its login asked, when first shown
	if me, _ := meFromCache(s.m.cache, "public"); me != "pubbot" {
		t.Fatalf("public's login = %q, want pubbot", me)
	}
	if me, _ := meFromCache(s.m.cache, ""); me != "psample" {
		t.Fatalf("the acting login = %q, want psample", me)
	}
	if tw.pubCode.meCalls != 1 {
		t.Fatalf("public was asked who you are %d times, want once", tw.pubCode.meCalls)
	}
}

func TestOpeningAFromRowKeepsItsOrganisationAllTheWayIn(t *testing.T) {
	tw := twoOrgOptions(t)
	s := newSession(t, tw.opts, 100, 24)
	s.press("l", "enter")
	if cur := s.m.current(); cur == nil || cur.org != "public" {
		t.Fatalf("the pull request's screen is %+v, want public's", cur)
	}
	sc := s.screen()
	if !sc.contains("Theirs") || sc.contains("Fix the thing") {
		t.Fatalf("the overview is not public's:\n%s", sc)
	}
	if _, _, ok := s.m.cache.get(prKey("public", forge.ParseRepoRef("PROJ/repo-one"), "823")); !ok {
		t.Fatal("public's pull request is not cached under its own key")
	}
	if tw.pubCode.prCalls != 0 {
		t.Fatalf("the overview asked public %d times; the listing seeded it", tw.pubCode.prCalls)
	}
	// Its merge check -- the one read the pull request's own screen makes
	// (G-P4) -- is public's too, and the acting host is asked nothing.
	if tw.pubCode.mergeCalls != 1 || tw.opts.Code.(*fakeCode).mergeCalls != 0 {
		t.Fatalf("the merge check went to public %d times and to the acting host %d times",
			tw.pubCode.mergeCalls, tw.opts.Code.(*fakeCode).mergeCalls)
	}
}

func TestTheOURLOfAFromRowIsItsOrganisations(t *testing.T) {
	tw := twoOrgOptions(t, assignedSection, publicIssuesSection)
	s := newSession(t, tw.opts, 100, 24)
	s.press("l", "o")
	if len(*tw.opened) != 1 || (*tw.opened)[0] != "https://public.invalid/#7" {
		t.Fatalf("o opened %q", *tw.opened)
	}
}

// Ruling 19 (pre-flight F7): a row whose organisation has no options is
// answered for nobody, never for the root.
func TestARowWhoseOrganisationHasNoOptionsIsNotAnsweredForTheRoot(t *testing.T) {
	tw := twoOrgOptions(t, assignedSection, publicIssuesSection)
	s := newSession(t, tw.opts, 100, 24)
	s.press("l")
	delete(tw.opts.Orgs, "public") // the model's Orgs is the same map
	s.press("o")
	if len(*tw.opened) != 0 {
		t.Fatalf("o opened %q for a row nobody can answer for", *tw.opened)
	}
	if want := fmt.Sprintf(noOrgOptions, "public", "public"); s.m.status != want {
		t.Fatalf("status %q, want %q", s.m.status, want)
	}
}

// Review focus 7.
func TestATimedRefetchReloadsAFromSectionThroughItsOwnOrganisation(t *testing.T) {
	tw := twoOrgOptions(t, mineSection, publicIssuesSection)
	tw.pubIssues.err = throttle429(time.Millisecond)
	rootIssues := tw.opts.Issues.(*fakeIssues)
	rootCode := tw.opts.Code.(*fakeCode)
	heals := 0
	s, _ := refetchSession(t, tw.opts, nil)
	s.press("l", "h") // show public's section (its first 429), then back to Mine
	s.hold = func(msg tea.Msg) bool {
		switch msg.(type) {
		case refetchTickMsg:
			return true
		case throttleRetryMsg:
			heals++
			return true
		}
		return false
	}
	k := sectionKey(publicIssuesSection)
	if s.m.throttleTries[k] != 1 {
		t.Fatalf("launch left tries=%d after one 429, want 1", s.m.throttleTries[k])
	}
	rootSearches, codeLists := len(rootIssues.gotQuery), rootCode.calls
	assertTicksLeaveTheBudget(t, s, k, &heals, func() int { return len(tw.pubIssues.gotQuery) })
	if len(rootIssues.gotQuery) != rootSearches {
		t.Fatal("a tick asked the acting tracker for public's section")
	}
	if got := rootCode.calls - codeLists; got != budgetTicks {
		t.Fatalf("the acting Mine section was refetched %d times in %d ticks", got, budgetTicks)
	}
}

// Carried from Task 3: a write invalidates the cache of the organisation it
// was made on. Two organisations' PROJ/repo-one#823 are two entries, so an
// approve on public's must drop public's and leave the acting one's alone --
// dropping the acting one's would leave public's stale and refetch a list
// nothing changed.
func TestAWriteOnAnotherOrganisationsRowInvalidatesThatOrganisationsEntries(t *testing.T) {
	tw := twoOrgOptions(t)
	m := newModel(tw.opts)
	repo := forge.ParseRepoRef("PROJ/repo-one")
	for _, org := range []string{"", "public"} {
		m.cache.put(prKey(org, repo, "823"), &forge.PullRequest{ID: 823})
		m.cache.put(prsKey(org, repo, "open"), []forge.PullRequest{{ID: 823}})
	}
	spec := approveSpec()
	spec.Org = "public"
	m.invalidate(spec)
	for _, k := range []cacheKey{prKey("public", repo, "823"), prsKey("public", repo, "open")} {
		if _, _, ok := m.cache.get(k); ok {
			t.Errorf("public's %s survived a write on public's row", k.joined)
		}
	}
	for _, k := range []cacheKey{prKey("", repo, "823"), prsKey("", repo, "open")} {
		if _, _, ok := m.cache.get(k); !ok {
			t.Errorf("the acting organisation's %s was dropped by a write on public's row", k.joined)
		}
	}
}

// Carried from Task 3: `o` on a page row is that organisation's wiki URL,
// the issuePick half's sibling (TestTheOURLOfAFromRowIsItsOrganisations).
func TestTheOURLOfAFromPageRowIsItsOrganisations(t *testing.T) {
	pages := config.Section{Title: "Public pages", Role: config.RoleWiki, From: "public", Wiki: config.WikiSection{Space: "ENG"}}
	tw := twoOrgOptions(t, assignedSection, pages)
	tw.opts.URLForPage = func(space, id string) string { return "https://root.invalid/" + space + "/" + id }
	pub := tw.opts.Orgs["public"]
	pub.Wiki = &fakeWiki{pages: []wiki.Page{{ID: "42", Title: "Their page", Space: wiki.Space{Key: "ENG"}}}}
	pub.URLForPage = func(space, id string) string { return "https://public.invalid/" + space + "/" + id }
	tw.opts.Orgs["public"] = pub
	s := newSession(t, tw.opts, 100, 24)
	s.press("l", "o")
	if len(*tw.opened) != 1 || (*tw.opened)[0] != "https://public.invalid/ENG/42" {
		t.Fatalf("o opened %q", *tw.opened)
	}
}

// Ruling 19 for `f`: the picker on another organisation's issue list rolls up
// into that organisation's tracker and project, and a list whose organisation
// has no options is refused rather than picked into the acting tracker.
func TestPickingAnAssigneeOnAnotherOrganisationsListStaysThere(t *testing.T) {
	tw := twoOrgOptions(t)
	tw.opts.JiraProject = "ROOT"
	pub := tw.opts.Orgs["public"]
	pub.JiraProject = "PUB"
	tw.opts.Orgs["public"] = pub
	issues := []tracker.Issue{{Key: "#7", Assignee: &tracker.User{ID: "pubbot", DisplayName: "Pub Bot"}}}

	m := newModel(tw.opts)
	k := scopedKey("public", "probe", "issues")
	m.cache.put(k, issues)
	m.push(Screen{org: "public", Name: "issues", Key: k})
	cmd := m.pickAssignee()
	if cmd == nil {
		t.Fatalf("f did nothing on public's list: %q", m.status)
	}
	pm, ok := cmd().(pushMsg)
	if !ok || pm.screen.org != "public" {
		t.Fatalf("f pushed %+v, want public's assignees", pm.screen)
	}
	next, ok := pm.screen.onEnter(assigneePick{Login: "pubbot"})().(pushMsg)
	if !ok || next.screen.org != "public" || next.screen.scope == nil || next.screen.scope.Project != "PUB" {
		t.Fatalf("picking an assignee opened %+v, want public's PUB list", next.screen)
	}

	ghost := newModel(tw.opts)
	ghost.cache.put(k, issues)
	ghost.push(Screen{org: "ghost", Name: "issues", Key: k})
	if cmd := ghost.pickAssignee(); cmd != nil {
		t.Fatal("f answered a list whose organisation has no options")
	}
	if want := fmt.Sprintf(noOrgOptions, "ghost", "ghost"); ghost.status != want {
		t.Fatalf("status %q, want %q", ghost.status, want)
	}
}

// What a write on another organisation's row created is that organisation's,
// so the screen opened on it after the create is too.
func TestWhatACreateOnAnotherOrganisationMadeOpensAsThatOrganisations(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec writeSpec
		done writeDoneMsg
	}{
		{"pull request", writeSpec{Action: "create", Repo: forge.ParseRepoRef("PROJ/repo-one"), Org: "public"},
			writeDoneMsg{created: &forge.PullRequest{ID: 900}}},
		{"issue", writeSpec{Action: "create-issue", Org: "public"}, writeDoneMsg{createdIssue: "#8"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tw := twoOrgOptions(t)
			m := newModel(tw.opts)
			m.gen++
			m.modal = &modal{gen: m.gen, spec: tc.spec, state: modalRunning}
			tc.done.gen = m.gen
			m.updateModal(tc.done)
			if cur := m.current(); cur == nil || cur.org != "public" {
				t.Fatalf("the created %s opened as %+v, want public's", tc.name, cur)
			}
		})
	}
}

// A write that lands for an organisation the TUI holds no options for (only
// reachable by a model built by hand) closes the modal and says so, rather
// than opening what was made as the acting organisation's.
func TestAWriteLandingForAnOrganisationWithNoOptionsOpensNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		spec writeSpec
		done writeDoneMsg
	}{
		{"pull request", writeSpec{Action: "create", Repo: forge.ParseRepoRef("PROJ/repo-one"), Org: "ghost"},
			writeDoneMsg{created: &forge.PullRequest{ID: 900}}},
		{"issue", writeSpec{Action: "create-issue", Org: "ghost"}, writeDoneMsg{createdIssue: "#8"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tw := twoOrgOptions(t)
			m := newModel(tw.opts)
			before := len(m.stack)
			m.gen++
			m.modal = &modal{gen: m.gen, spec: tc.spec, state: modalRunning}
			tc.done.gen = m.gen
			m.updateModal(tc.done)
			if m.modal != nil {
				t.Fatalf("the modal is still open: %+v", m.modal)
			}
			if len(m.stack) != before {
				t.Fatalf("the created %s opened %+v", tc.name, m.current())
			}
			if want := fmt.Sprintf(noOrgWrite, "ghost", "ghost"); m.status != want {
				t.Fatalf("status %q, want %q", m.status, want)
			}
		})
	}
}

// A write that is not a create, landing for such an organisation, opens no
// screen, so it lands as any write does: the modal says it is done.
func TestANonCreateWriteLandingForAnOrganisationWithNoOptionsSaysDone(t *testing.T) {
	tw := twoOrgOptions(t)
	m := newModel(tw.opts)
	m.gen++
	m.modal = &modal{gen: m.gen, spec: writeSpec{Action: "approve", Org: "ghost"}, state: modalRunning}
	m.updateModal(writeDoneMsg{gen: m.gen})
	if m.modal == nil || m.modal.state != modalDone || m.modal.result != "approve done" {
		t.Fatalf("an approve that landed for ghost left modal %+v and status %q, want it done", m.modal, m.status)
	}
}

// The defence a board internal/cli never hands over still holds: a section
// naming an organisation with no options reads nothing through the root,
// says why on its own tab, and its rows are refused rather than answered.
func TestAFromSectionWithNoOptionsSaysSoAndReadsNothing(t *testing.T) {
	ghost := config.Section{Title: "Ghost PRs", Role: config.RoleCode, From: "ghost"}
	tw := twoOrgOptions(t, mineSection, ghost)
	rootCode := tw.opts.Code.(*fakeCode)
	s := newSession(t, tw.opts, 140, 24)
	if rootCode.calls != 1 {
		t.Fatalf("the acting code host was listed %d times, want once (for Mine only)", rootCode.calls)
	}
	s.press("l")
	sc := s.screen()
	want := fmt.Sprintf(noOrgOptions, "ghost", "ghost")
	// The tab's own error is about the SECTION, which is not a row (final
	// review M4); a write key on it is about the row it would act on.
	if !sc.contains("Ghost PRs @ghost (!)") || !sc.contains(`error: tui section "Ghost PRs" reads from organisation ghost`) {
		t.Fatalf("the ghost tab does not say why it is empty:\n%s", sc)
	}
	s.press("v")
	if s.m.status != want {
		t.Fatalf("v on the ghost tab said %q, want %q", s.m.status, want)
	}
}

// The from-tab half of the rowless ruling: I takes the SCREEN's organisation,
// so on a from:public tab it is public's create -- the read-only hint names
// --for public -- and on a tab whose organisation has no options it is
// refused by name rather than answered for the root.
func TestCreateIssueOnAFromTabIsThatTabsOrganisations(t *testing.T) {
	t.Run("read-only", func(t *testing.T) {
		tw := twoOrgOptions(t, assignedSection, publicIssuesSection)
		tw.opts.ReadOnly = true
		s := newSession(t, tw.opts, 100, 24)
		s.press("l", "I")
		if want := fmt.Sprintf(readOnlyHint, `antler issue create -s "..." --for public`); s.m.status != want {
			t.Fatalf("I on public's tab said %q, want %q", s.m.status, want)
		}
	})
	t.Run("no options for the tab", func(t *testing.T) {
		ghost := config.Section{Title: "Ghost issues", Role: config.RoleIssues, From: "ghost"}
		tw := twoOrgOptions(t, assignedSection, ghost)
		s := newSession(t, tw.opts, 100, 24)
		s.press("l", "I")
		if want := fmt.Sprintf(noOrgOptions, "ghost", "ghost"); s.m.status != want {
			t.Fatalf("I on the ghost tab said %q, want %q", s.m.status, want)
		}
		if s.m.modal != nil || len(*tw.rootMade) != 0 {
			t.Fatal("I on the ghost tab began a write")
		}
	})
}

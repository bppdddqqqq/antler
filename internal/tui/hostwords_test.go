package tui

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// G-P5: keys are adapted to the host, by what the host declares
// (forge.Capabilities, forge.Vocabulary) and never by its name.

// demoOn is demoOptions on a code host shaped by like, with a writer whose
// every build is recorded.
func demoOn(t *testing.T, like func(*fakeCode) *fakeCode) (Options, *[]*fakeWriter) {
	t.Helper()
	writer, made := writerOpts(t, nil)
	opts := demoOptions(t)
	like(opts.Code.(*fakeCode))
	opts.NewWriter = writer.NewWriter
	return opts, made
}

// A key the host cannot honour is refused the moment it is pressed, in one
// line naming the host -- not after a modal opened and a preview was asked
// for, which is where GitHub's adapter refused `u` and `W` and GitLab's `X`.
func TestAKeyTheHostCannotHonourIsRefusedBeforeAnyModal(t *testing.T) {
	for _, c := range []struct {
		name, key, host string
		like            func(*fakeCode) *fakeCode
	}{
		{"withdraw on GitHub", "u", "GitHub", githubLike},
		{"mark ready on GitHub", "W", "GitHub", githubLike},
		{"needs work on GitLab", "X", "GitLab", gitlabLike},
	} {
		t.Run(c.name, func(t *testing.T) {
			opts, made := demoOn(t, c.like)
			s := newSession(t, opts, 100, 24)
			s.press("2", "j", "enter", c.key)
			if s.m.modal != nil {
				t.Fatalf("%s opened a modal on %s: %+v", c.key, c.host, s.m.modal.spec)
			}
			if len(*made) != 0 {
				t.Fatalf("%s built %d writers on %s; nothing should be asked", c.key, len(*made), c.host)
			}
			if !strings.Contains(s.m.status, c.host) || !strings.Contains(s.m.status, c.key+" is not offered") {
				t.Fatalf("status = %q, want one line naming %s and the key", s.m.status, c.host)
			}
		})
	}
	// And a host that can still opens the modal for the same keys.
	for _, key := range []string{"u", "W", "X"} {
		opts, _ := demoOn(t, func(f *fakeCode) *fakeCode { return f })
		s := newSession(t, opts, 100, 24)
		s.press("2", "j", "enter", key)
		if s.m.modal == nil {
			t.Fatalf("%s on a host that declares it opened no modal; status %q", key, s.m.status)
		}
	}
}

// The code menu is titled by the host's own name: it read "Bitbucket" on a
// GitHub or GitLab workspace.
func TestTheCodeMenuIsTitledByTheHost(t *testing.T) {
	opts, _ := demoOn(t, githubLike)
	s := newSession(t, opts, 100, 24)
	if !s.screen().contains("GitHub - pull requests") {
		t.Fatalf("the root menu does not name the host:\n%s", s.screen())
	}
	s.press("2")
	if got := s.m.current().Title; got != "GitHub" {
		t.Fatalf("the code menu is titled %q, want the host's own name", got)
	}
	if s.screen().contains("Bitbucket") {
		t.Fatalf("a GitHub workspace still says Bitbucket:\n%s", s.screen())
	}
}

// namedWiki is a wiki that names itself, as an adapter does (wiki.Vocabulary).
// unsearchable declares no structured query, as a GitLab wiki does.
type namedWiki struct {
	*fakeWiki
	product      string
	unsearchable bool
}

func (w namedWiki) Words() wiki.Words { return wiki.Words{Product: w.product} }

func (w namedWiki) Capabilities() wiki.Capabilities {
	if w.unsearchable {
		return wiki.Capabilities{}
	}
	return w.fakeWiki.Capabilities()
}

// `3` and its menu are named by the source that serves the wiki, by the rule
// the code menu follows: they read "Confluence" on a GitLab workspace, where
// the wiki is the project's own. A wiki that names nothing keeps this
// package's word for it.
func TestTheWikiMenuIsNamedByItsSource(t *testing.T) {
	opts := demoOptions(t)
	opts.Wiki = namedWiki{fakeWiki: opts.Wiki.(*fakeWiki), product: "GitLab wiki"}
	s := newSession(t, opts, 100, 24)
	if !s.screen().contains("GitLab wiki - search") {
		t.Fatalf("the root menu does not name the wiki's source:\n%s", s.screen())
	}
	s.press("3")
	if got := s.m.current().Title; got != "GitLab wiki" {
		t.Fatalf("the wiki menu is titled %q, want its source's own name", got)
	}
	s.press("?")
	if !strings.Contains(strings.Join(s.m.text.Lines, "\n"), "3            GitLab wiki") {
		t.Fatalf("the help does not name 3 by the wiki's source:\n%s", strings.Join(s.m.text.Lines, "\n"))
	}
	if s.screen().contains("Confluence") {
		t.Fatalf("a GitLab wiki still says Confluence:\n%s", s.screen())
	}
	if got := helpTextFor(nil, nil); !strings.Contains(got, "3            the wiki") {
		t.Fatalf("a wiki that names nothing is not the package's word:\n%s", got)
	}
}

// `x` is the host's word in the help: close where pull requests close,
// decline where they are declined. The keys a host cannot honour say so
// there too, rather than vanishing from a help that lists every key.
func TestTheHelpUsesTheHostsWords(t *testing.T) {
	gh := helpTextFor(githubLike(&fakeCode{}), nil)
	for _, want := range []string{"x            close", "2            GitHub", "not on GitHub"} {
		if !strings.Contains(gh, want) {
			t.Errorf("GitHub's help lacks %q:\n%s", want, gh)
		}
	}
	for _, row := range strings.Split(gh, "\n") {
		if strings.HasPrefix(row, "  u ") || strings.HasPrefix(row, "  W ") {
			if !strings.Contains(row, "not on GitHub") {
				t.Errorf("GitHub's help offers %q as if it worked", row)
			}
		}
	}
	bb := helpTextFor(&fakeCode{}, nil)
	if !strings.Contains(bb, "x            decline") || strings.Contains(bb, "not on") {
		t.Errorf("Bitbucket's help:\n%s", bb)
	}
}

// The confirmation of `x` is in the host's own verb too: titled, headlined
// and said done as a close where pull requests close. It read "Decline pull
// request #823" on GitHub and GitLab, under a key the footer called `x close`.
func TestTheDeclineModalSpeaksTheHostsVerb(t *testing.T) {
	for _, c := range []struct {
		name                                  string
		like                                  func(*fakeCode) *fakeCode
		title, headline, change, result, late string
	}{
		{"GitHub", githubLike, "-- close #823", "Close pull request #823", "The pull request is closed.", "close done", "close #823 sent"},
		{"GitLab", gitlabLike, "-- close #823", "Close pull request #823", "The pull request is closed.", "close done", "close #823 sent"},
		{"Bitbucket", func(f *fakeCode) *fakeCode { return f }, "-- decline #823", "Decline pull request #823",
			"The pull request is declined.", "decline done", "decline #823 sent"},
	} {
		t.Run(c.name, func(t *testing.T) {
			opts, _ := demoOn(t, c.like)
			s := newSession(t, opts, 100, 30)
			s.press("2", "j", "enter", "x")
			sc := s.screen()
			for _, want := range []string{c.title, c.headline, c.change} {
				if !sc.contains(want) {
					t.Errorf("the confirmation lacks %q:\n%s", want, sc)
				}
			}
			if c.name != "Bitbucket" && (sc.contains("Decline") || sc.contains("declined")) {
				t.Errorf("a %s confirmation still says decline:\n%s", c.name, sc)
			}
			s.typeIn("yes")
			s.press("enter")
			if s.m.modal == nil || s.m.modal.result != c.result {
				t.Fatalf("the outcome reads %+v, want %q", s.m.modal, c.result)
			}
			// And a late outcome -- the modal closed while it was sending --
			// is said in the same verb, from the same spec.
			spec := s.m.modal.spec
			s.m.modal = nil
			s.m.detached = map[int]writeSpec{99: spec}
			s.m.lateOutcome(writeDoneMsg{gen: 99})
			if s.m.outcome != c.late {
				t.Fatalf("the late outcome reads %q, want %q", s.m.outcome, c.late)
			}
		})
	}
}

// A host that says nothing of itself keeps this package's words, and is
// refused nothing: what it cannot do is its own adapter's to say.
func TestAHostThatSaysNothingKeepsThePackagesWords(t *testing.T) {
	var silent struct{ forge.Code }
	if w := hostWords(silent); w.Product != "the code host" || w.Decline != "decline" {
		t.Fatalf("words = %+v", w)
	}
	if why := hostCannot(nil, "unapprove"); why != "" {
		t.Fatalf("no code host refused %q", why)
	}
}

// "Repos in the project" with no project configured asks nothing -- GitHub's
// adapter refuses an empty owner by telling the person to "pass --project
// <owner>", a flag antler tui cannot take -- and says how to configure one
// instead, with the command internal/cli named (Options.NoProject).
func TestReposWithNoProjectSaysHowToConfigureOne(t *testing.T) {
	opts, _ := demoOn(t, githubLike)
	opts.Project = ""
	opts.NoProject = "antler config set github.project owner"
	code := opts.Code.(*fakeCode)
	s := newSession(t, opts, 100, 24)
	s.press("2", "enter")
	sc := s.screen()
	if code.repoCalls != 0 || sc.contains("--project") {
		t.Fatalf("the repositories were asked for with no project (%d reads):\n%s", code.repoCalls, sc)
	}
	for _, want := range []string{"No project configured", "antler config set github.project owner"} {
		if !sc.contains(want) {
			t.Errorf("the screen lacks %q:\n%s", want, sc)
		}
	}
	s.press("enter")
	if s.m.status != opts.NoProject {
		t.Fatalf("Enter put %q on the status line, want the command", s.m.status)
	}
}

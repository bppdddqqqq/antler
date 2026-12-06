package config

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/envvar"
)

// peoplePath is the local roster of logins that must never reach this
// repository: $ANTLER_PEOPLE, else people.local beside the user config under
// $XDG_CONFIG_HOME or ~/.config, in the directory toolDir picks. It is deliberately NOT $ANTLER_CONFIG's
// directory -- a test pointing ANTLER_CONFIG at a temporary file would otherwise
// switch this check off without saying so.
//
// It lives outside the checkout, and that is the whole design (#79). No
// profile carries a person, and a colleague roster in a shipped file would put
// personal data in the repository to keep personal data out of it -- worse
// than the problem. A file only the maintainer's machine has keeps the list
// out of the tree and out of CI, at the price of the check running only where
// that file exists. Commits are made there, so that is where it has to run.
func peoplePath() string {
	if p := envvar.Get("PEOPLE"); p != "" {
		return p
	}
	base := configBase()
	if base == "" {
		return ""
	}
	return filepath.Join(base, DirName, "people.local")
}

// rosterEntry is one login and the roster line it came from. The line number
// is what a hit reports, so the test output never repeats the login itself --
// output gets pasted into places the roster is not meant to go.
type rosterEntry struct {
	login string
	line  int
	re    *regexp.Regexp
}

// listEntry is one entry of a hand-written list -- the roster, a term file --
// and the line it is on, which is what a hit reports instead of the entry.
type listEntry struct {
	value string
	line  int
}

// parseList reads one entry per line; blank lines and #-comments are skipped.
// An entry shorter than three characters is refused rather than matched: "a"
// or "ap" would fire on most of the tree, and a check that fires everywhere
// is a check somebody deletes. The roster and the term scan's term file are
// both read by it, so the two lists cannot disagree about what a line is.
//
// A line that starts with = is the exception, meant at any length: the = and
// the spaces after it are dropped and the rest taken as written. An
// organisation known by two letters is a real term, and the public
// repository's CI has no profile to derive it from, only its secret term
// list. Opting in is per line, so a typo elsewhere is still refused, and the
// bounded match keeps a short term from firing inside a word.
func parseList(body []byte, what string) ([]listEntry, error) {
	var out []listEntry
	for i, raw := range strings.Split(string(body), "\n") {
		v := strings.TrimSpace(raw)
		if v == "" || strings.HasPrefix(v, "#") {
			continue
		}
		if short, ok := strings.CutPrefix(v, "="); ok {
			if v = strings.TrimSpace(short); v == "" {
				return nil, fmt.Errorf("line %d is an = with nothing after it; write %s after the =", i+1, what)
			}
		} else if len([]rune(v)) < 3 {
			return nil, fmt.Errorf("line %d is shorter than three characters; %s that short would match nearly everything "+
				"(start the line with = if it is meant)", i+1, what)
		}
		out = append(out, listEntry{value: v, line: i + 1})
	}
	return out, nil
}

// parseRoster reads the roster: one login per line, as parseList reads it.
func parseRoster(body []byte) ([]rosterEntry, error) {
	entries, err := parseList(body, "a login")
	if err != nil {
		return nil, err
	}
	var out []rosterEntry
	for _, e := range entries {
		// A login is bounded as any term is (boundedTerm: an underscore
		// and an escape bound it too), except that a dot may END it (a
		// sentence) but not precede it (p.sample inside x.p.sample is a
		// different token), and an address's @ ends it too, so an email
		// is caught by its local part.
		re := boundedBy(e.value, false, `[^A-Za-z0-9.]`)
		out = append(out, rosterEntry{login: e.value, line: e.line, re: re})
	}
	return out, nil
}

// scanForPeople reads each file (paths relative to root) and reports every
// line naming a roster entry, by file, line and roster line. A path is checked
// as well as its content, since a fixture can be named after the person it
// came from. A file carrying a NUL byte is binary and skipped.
func scanForPeople(root string, rels []string, roster []rosterEntry) []string {
	var hits []string
	for _, rel := range rels {
		for _, e := range roster {
			if e.re.MatchString(rel) {
				hits = append(hits, fmt.Sprintf("%s (in the path): roster line %d", rel, e.line))
			}
		}
		body, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil || bytes.IndexByte(body, 0) >= 0 {
			continue
		}
		for n, line := range strings.Split(string(body), "\n") {
			for _, e := range roster {
				if e.re.MatchString(line) {
					hits = append(hits, fmt.Sprintf("%s:%d: roster line %d", rel, n+1, e.line))
				}
			}
		}
	}
	return hits
}

// shippableFiles is every file git would carry: tracked, plus untracked and
// not ignored, which is what the next commit could add. Asked of git rather
// than walked, because a walk from the main checkout would descend into
// .claude/worktrees/ -- other sessions' trees -- and into gitignored
// recordings that exist to hold real data.
func shippableFiles(root string) ([]string, error) {
	out, err := exec.Command("git", "-C", root, "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return nil, err
	}
	var rels []string
	for _, p := range strings.Split(string(out), "\x00") {
		if p != "" {
			rels = append(rels, p)
		}
	}
	return rels, nil
}

// No login on the local roster appears anywhere git would ship (#79).
//
// TestNoCompanySpecificValueInGoSource derives its terms from the profiles,
// and no profile carries a person, so a colleague's login in prose is a
// category it structurally cannot see -- two reached docs/antler.md and sat there
// through every phase. A shape check cannot stand in for this: logins here come
// as initial.surname AND firstname.lastname, and the second is
// indistinguishable from config.Load in prose. Only a list of the actual
// people can tell them apart, and that list must not be in the repository.
//
// So it scans more than the company check does -- docs/, CLAUDE.md, AGENTS.md
// and the organisation tier included -- because a person is personal data in
// every tier, and the organisation tier is allowed to name hosts, not people.
//
// Skipped, and says where it looked, when there is no roster: CI has none, and
// a fresh machine has none until someone writes it. doctor.sh reports which.
func TestNoPersonsLoginReachesTheRepository(t *testing.T) {
	path := peoplePath()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Skipf("no people roster at %s (set $ANTLER_PEOPLE to point elsewhere); nothing to check a login against", path)
	}
	roster, err := parseRoster(body)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if len(roster) == 0 {
		t.Skipf("the people roster at %s lists nobody", path)
	}
	root := filepath.Join("..", "..")
	rels, err := shippableFiles(root)
	if err != nil {
		t.Fatalf("listing the files git would ship: %v", err)
	}
	if hits := scanForPeople(root, rels, roster); len(hits) > 0 {
		t.Fatalf("a login from %s appears in %d place(s) git would ship:\n  %s",
			path, len(hits), strings.Join(hits, "\n  "))
	}
}

// The roster check is shown to bite, against a planted tree, rather than
// trusted because the real tree comes back clean -- the same reason
// TestTheBoundaryScannerActuallyBites exists. Each case is a place a real
// leak has been, or a boundary the matcher has to get right.
func TestThePeopleCheckActuallyBites(t *testing.T) {
	roster, err := parseRoster([]byte("# colleagues\nq.person\n\nquentin.person\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, file, body string
		want             int
	}{
		{"an initial.surname login in prose", "docs/antler.md", "ask q.person to review it\n", 1},
		{"a firstname.lastname login in a skill", "skills/antler/SKILL.md", "reviewers: quentin.person, b.dev\n", 1},
		{"a login at the end of a sentence", "CLAUDE.md", "Measured by quentin.person.\n", 1},
		{"an email's local part", "AGENTS.md", "mail quentin.person@example.invalid\n", 1},
		{"a login in a fixture's path", "tests/fixtures/quentin.person/x.json", "{}\n", 1},
		{"the organisation tier names hosts, not people", "plugins/org-x/skills/org-x/SKILL.md", "lead: q.person\n", 1},
		{"case does not hide it", "docs/a.md", "Q.Person approved\n", 1},
		{"a login after an escape in a recorded response", "tests/fixtures/r/a.json", `{"body": "approved by\nq.person"}` + "\n", 1},
		{"a login between underscores in a recording's name", "tests/fixtures/r/GET_users_q.person_profile.json", "{}\n", 1},
		{"a longer login is someone else", "docs/b.md", "q.personal and xquentin.person\n", 0},
		{"a dotted prefix is a different token", "docs/c.md", "x.q.person\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, filepath.FromSlash(tc.file))
			if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			hits := scanForPeople(dir, []string{tc.file}, roster)
			if len(hits) != tc.want {
				t.Fatalf("planted %q in %s and found %d hits, want %d: %v", tc.body, tc.file, len(hits), tc.want, hits)
			}
			for _, h := range hits {
				if strings.Contains(strings.ToLower(h), "quentin.person") && !strings.Contains(tc.file, "quentin.person") {
					t.Errorf("a hit repeats the login itself: %q -- report the roster line, not the name", h)
				}
			}
		})
	}
}

// A roster entry too short to be a login is refused, not matched.
func TestAShortRosterEntryIsRefused(t *testing.T) {
	if _, err := parseRoster([]byte("q.person\nab\n")); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatalf("err = %v, want a refusal naming line 2", err)
	}
}

// The roster is found where the doc comment says, and $ANTLER_CONFIG does not
// move it -- a test that points ANTLER_CONFIG at a temporary file must not turn
// the check off.
func TestThePeopleRosterIgnoresAntlerConfig(t *testing.T) {
	t.Setenv("ANTLER_PEOPLE", "")
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	t.Setenv("ANTLER_CONFIG", "/elsewhere/config.json")
	if got, want := peoplePath(), filepath.Join("/xdg", "antler", "people.local"); got != want {
		t.Errorf("peoplePath() = %q, want %q", got, want)
	}
	t.Setenv("ANTLER_PEOPLE", "/explicit/roster")
	if got := peoplePath(); got != "/explicit/roster" {
		t.Errorf("peoplePath() = %q, want $ANTLER_PEOPLE", got)
	}
}

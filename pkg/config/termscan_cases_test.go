package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// plantProfile is a confidential organisation whose every value carries the
// planted word, so a hit on any of them can be checked for and the output
// checked for the word. Its file is named plant.json: the label a hit carries
// must not repeat the word either, and redact is not what this relies on.
const plantProfile = `{
  "schema": "3.0", "name": "zqxacme", "confidential": true,
  "description": "Zqxacme's own systems, reached through its own network.",
  "sources": {
    "zqxacme-jira": {"kind": "jira", "host": "jira.zqxacme.example", "credentialKey": "zqxacme-jira-pat"}
  },
  "organisations": {
    "zqxacme": {"roles": {"issues": "zqxacme-jira"}, "defaults": {"jira": {"project": "ZQXP"}}}
  }
}`

const planted = "zqxacme"

func plantedProfileTerms(t *testing.T) []term {
	t.Helper()
	d, err := parseDocument([]byte(plantProfile), "plant.json")
	if err != nil {
		t.Fatal(err)
	}
	terms, err := profileTerms(d, "planted profile 1 (plant.json)", true)
	if err != nil {
		t.Fatal(err)
	}
	// As readTermScan does: the profile and its organisation share a name,
	// and one occurrence is one hit.
	return distinctTerms(terms)
}

// plantTree writes files (path -> body) under a new directory.
func plantTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// plantRepo makes a repository with one commit, by author ("" for a neutral
// one) with message, and a branch beside main when branch is not "". No
// configuration of the person's is read: a global hook or signing key would
// otherwise decide whether the commit can be made at all.
func plantRepo(t *testing.T, author, message, branch string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir,
			"-c", "user.name=Neutral Author", "-c", "user.email=author@example.invalid",
			"-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main", "-c", "core.hooksPath=" + os.DevNull},
			args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	args := []string{"commit", "-q", "--allow-empty", "-m", message}
	if author != "" {
		args = append(args, "--author", author)
	}
	run(args...)
	if branch != "" {
		run("branch", branch)
	}
	return dir
}

// assertNoTermIn fails when any line repeats any term's value, in any case:
// the scan's one promise about its output.
func assertNoTermIn(t *testing.T, lines []string, terms []term) {
	t.Helper()
	for _, l := range lines {
		for _, tm := range terms {
			if strings.Contains(strings.ToLower(l), strings.ToLower(tm.value)) {
				t.Errorf("a line of the report repeats %s: %q", tm.where(), l)
			}
		}
		if strings.Contains(strings.ToLower(l), planted) {
			t.Errorf("a line of the report repeats the planted word: %q", l)
		}
	}
}

// The scan is shown to bite in each place a term can reach a published
// repository -- a file's line, its path, a commit's message and author, a
// ref's name -- and from each source a term can come from, and every report
// is checked for the term itself.
func TestTheTermScanFindsAPlantedTermWhereverItIs(t *testing.T) {
	profile := plantedProfileTerms(t)
	roster, err := parseRoster([]byte("# colleagues\nq.zqxperson\n"))
	if err != nil {
		t.Fatal(err)
	}
	extra, err := parseList([]byte("# from the secret\nzqxextra-corp\n"), "a term")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		files   map[string]string
		commit  [3]string // author, message, branch; all "" for no repository
		terms   []term
		want    string // a fragment of the hit line
		planted string // the word planted, which no line may repeat
	}{
		{"a profile's host on a line", map[string]string{"docs/a.md": "intro\nsee https://jira.zqxacme.example/browse/X-1\n"},
			[3]string{}, profile, "docs/a.md:2: planted profile 1 (plant.json), host 1", planted},
		{"a profile's organisation name on a line", map[string]string{"README.md": "run antler --for zqxacme\n"},
			[3]string{}, profile, "README.md:1: planted profile 1 (plant.json), organisation 1", planted},
		{"a project key in another case", map[string]string{"x.go": "// see zqxp-12\n"},
			[3]string{}, profile, "x.go:1: planted profile 1 (plant.json), project key 1", "zqxp"},
		{"a term in a file's path", map[string]string{"notes/zqxacme/x.txt": "nothing\n"},
			[3]string{}, profile, " (its path): planted profile 1 (plant.json), organisation 1", planted},
		{"a project key after an escape in a recorded response", map[string]string{"tests/fixtures/replay/r.json": `{"body": "first line\nZQXP-12 is the ticket"}`},
			[3]string{}, profile, "tests/fixtures/replay/r.json:1: planted profile 1 (plant.json), project key 1", "zqxp"},
		{"a project key in a recording's name, between underscores", map[string]string{"tests/fixtures/replay/GET_rest_api_1.0_projects_ZQXP_repos_x.json": "{}\n"},
			[3]string{}, profile, "(its path): planted profile 1 (plant.json), project key 1", "zqxp"},
		{"a term in a commit message", map[string]string{"README.md": "clean\n"},
			[3]string{"", "Fix the thing\n\nAs the zqxacme team asked.", ""}, profile, ": message line 3: planted profile 1 (plant.json), organisation 1", planted},
		{"a term in an author e-mail", map[string]string{"README.md": "clean\n"},
			[3]string{"Some One <some.one@zqxacme.example>", "A neutral subject", ""}, profile, ": author e-mail, line 1: planted profile 1 (plant.json), domain 1", planted},
		{"a term in a branch name", map[string]string{"README.md": "clean\n"},
			[3]string{"", "A neutral subject", "fix/zqxacme-login"}, profile, "(a branch): its name, line 1: planted profile 1 (plant.json), organisation 1", planted},
		{"a login from a roster line", map[string]string{"docs/b.md": "ask q.zqxperson to review\n"},
			[3]string{}, rosterTerms(roster), "docs/b.md:1: people roster, line 2", "zqxperson"},
		{"a term from an extra term file", map[string]string{"skills/x/SKILL.md": "hosted at zqxextra-corp.example\n"},
			[3]string{}, listTerms(extra, "term file"), "skills/x/SKILL.md:1: term file, line 2", "zqxextra"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := termScan{tree: plantTree(t, tc.files), terms: tc.terms, sources: []string{"planted"}, roster: true}
			if tc.commit[1] != "" {
				s.commits = plantRepo(t, tc.commit[0], tc.commit[1], tc.commit[2])
			}
			lines, hits, err := s.run()
			if err != nil {
				t.Fatal(err)
			}
			if hits == 0 {
				t.Fatalf("planted %q and the scan found nothing:\n%s", tc.planted, strings.Join(lines, "\n"))
			}
			found := false
			for _, l := range lines {
				if strings.Contains(l, tc.want) {
					found = true
				}
			}
			if !found {
				t.Errorf("no line says %q:\n%s", tc.want, strings.Join(lines, "\n"))
			}
			assertNoTermIn(t, lines, tc.terms)
			for _, l := range lines {
				if strings.Contains(strings.ToLower(l), tc.planted) {
					t.Errorf("a line repeats the planted %q: %q", tc.planted, l)
				}
			}
		})
	}
}

// A clean tree and a clean history pass, and say so: no hit, and a summary
// that counts what was read.
func TestACleanTreeAndHistoryPassTheTermScan(t *testing.T) {
	terms := plantedProfileTerms(t)
	s := termScan{
		tree:    plantTree(t, map[string]string{"README.md": "Antler reads Jira.\n", "docs/a.md": "acme.example is a placeholder\n"}),
		commits: plantRepo(t, "", "Add the README", "feature/neutral"),
		terms:   terms, sources: []string{"1 planted profile"}, roster: true,
	}
	lines, hits, err := s.run()
	if err != nil {
		t.Fatal(err)
	}
	if hits != 0 {
		t.Fatalf("a clean tree reported %d hit(s):\n%s", hits, strings.Join(lines, "\n"))
	}
	last := lines[len(lines)-1]
	if !strings.HasPrefix(last, "term scan: 0 hit(s) in 2 file(s) and 1 commit(s)") {
		t.Errorf("summary = %q", last)
	}
	assertNoTermIn(t, lines, terms)
}

// Without a roster the scan cannot see a colleague's login, so its last line
// says the tree is not ready to publish -- and that line alone never fails
// it: the exit is the other findings'.
func TestTheTermScanSaysWhenItRanWithoutTheRoster(t *testing.T) {
	terms := plantedProfileTerms(t)
	tree := plantTree(t, map[string]string{"README.md": "clean\n"})
	lines, hits, err := termScan{tree: tree, terms: terms}.run()
	if err != nil {
		t.Fatal(err)
	}
	if hits != 0 || lines[len(lines)-1] != withoutRoster {
		t.Fatalf("hits=%d, last line %q; want 0 and %q", hits, lines[len(lines)-1], withoutRoster)
	}
	lines, _, _ = termScan{tree: tree, terms: terms, roster: true}.run()
	for _, l := range lines {
		if l == withoutRoster {
			t.Error("said it ran without the roster when it had one")
		}
	}
}

// Every line is redacted, whatever built it: a hit's location can contain a
// term that is not the one it reports (an owned folder's path names its
// organisation), and the label of a profile is its file's name.
func TestRedactLeavesNoTermInALine(t *testing.T) {
	terms := plantedProfileTerms(t)
	s := termScan{tree: plantTree(t, map[string]string{"tests/fixtures/org-zqxacme/x.txt": "ZQXP-1\n"}), terms: terms, roster: true}
	lines, hits, err := s.run()
	if err != nil {
		t.Fatal(err)
	}
	if hits < 2 {
		t.Fatalf("hits = %d, want the path and the line", hits)
	}
	assertNoTermIn(t, lines, terms)
	if !strings.Contains(strings.Join(lines, "\n"), "tests/fixtures/org-***/x.txt:1: planted profile 1 (plant.json), project key 1") {
		t.Errorf("the redacted location is not what a person can still find:\n%s", strings.Join(lines, "\n"))
	}
}

// The git identity of whoever runs the scan is a term, so a manifest's author
// or a split's commit made under the default identity is caught -- except a
// value carrying the project's own public owner, which is what a public tree
// is meant to carry.
func TestTheGitIdentityIsATermUnlessItIsTheProjectsOwn(t *testing.T) {
	repo := plantRepo(t, "", "Start", "")
	set := func(k, v string) {
		cmd := exec.Command("git", "-C", repo, "config", k, v)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	set("user.name", "Quentin Zqxperson")
	set("user.email", "quentin@zqxmail.example")
	got := identityTerms(repo, "zqxowner")
	if len(got) != 3 || got[0].value != "Quentin Zqxperson" || got[1].value != "quentin@zqxmail.example" ||
		got[2].value != "quentin" || got[2].kind != "e-mail local part" {
		t.Fatalf("identity terms = %+v", got)
	}
	// The local part alone is what reaches a tree as an account name -- a
	// namespace in a URL or a ref -- where the whole address never appears.
	if !got[2].re.MatchString(`printed "created quentin/project#"`) || got[2].re.MatchString("quentinesque") {
		t.Fatal("the local part is not matched as a bounded term")
	}
	// Shorter than six characters it is too likely a word (dev, admin, max)
	// to be told from one, so it is no term; a +tag is no part of it; and in
	// GitHub's no-reply form the login after the + is.
	for _, c := range []struct{ email, local string }{
		{"quent@zqxmail.example", ""},
		{"quentin+lists@zqxmail.example", "quentin"},
		{"98765+zqxperson@users.noreply.github.com", "zqxperson"},
	} {
		set("user.email", c.email)
		local := ""
		for _, tm := range identityTerms(repo, "zqxowner") {
			if tm.kind == "e-mail local part" {
				local = tm.value
			}
		}
		if local != c.local {
			t.Errorf("%s: local part term %q, want %q", c.email, local, c.local)
		}
	}
	set("user.name", "zqxowner")
	set("user.email", "12345+zqxowner@users.noreply.github.com")
	if got := identityTerms(repo, "zqxowner"); len(got) != 0 {
		t.Fatalf("the project's own owner became a term: %+v", got)
	}
	if moduleOwner(filepath.Join("..", "..", "go.mod")) == "" {
		t.Fatal("go.mod's module path has no owner segment to exempt")
	}
}

// A range narrows the commit scan to what a branch offers upstream: a term in
// a commit before the range -- the fork's own history -- is not the
// branch's to answer for, and one inside it is.
func TestARangeScansOnlyTheCommitsItNames(t *testing.T) {
	terms := plantedProfileTerms(t)
	repo := plantRepo(t, "", "Name zqxacme in the fork's own history", "")
	cmd := exec.Command("git", "-C", repo, "-c", "user.name=Neutral Author", "-c", "user.email=author@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath="+os.DevNull, "commit", "-q", "--allow-empty", "-m", "A neutral change")
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	lines, hits, err := termScan{commits: repo, span: "HEAD~1..HEAD", terms: terms, roster: true}.run()
	if err != nil {
		t.Fatal(err)
	}
	if hits != 0 {
		t.Fatalf("the range reached past its start:\n%s", strings.Join(lines, "\n"))
	}
	_, hits, err = termScan{commits: repo, span: "HEAD", terms: terms, roster: true}.run()
	if err != nil || hits != 1 {
		t.Fatalf("hits = %d (%v) over the whole history, want the one message", hits, err)
	}
}

// plantGit runs git in dir as plantRepo does: a neutral identity, no signing, no
// hook and none of the person's configuration.
func plantGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir,
		"-c", "user.name=Neutral Author", "-c", "user.email=author@example.invalid",
		"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// commitFile writes body to rel in repo ("" deletes it) and commits that
// alone, returning the commit's hash.
func commitFile(t *testing.T, repo, rel, body, message string) string {
	t.Helper()
	p := filepath.Join(repo, filepath.FromSlash(rel))
	if body == "" {
		plantGit(t, repo, "rm", "-q", rel)
	} else {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		plantGit(t, repo, "add", rel)
	}
	plantGit(t, repo, "commit", "-q", "-m", message)
	return plantGit(t, repo, "rev-parse", "HEAD")
}

// The tree at the tip is not the history. A term one commit adds and the next
// takes away is gone from the tip, and a merge that is not a squash still
// publishes the commit that added it -- so the scan reads what each commit
// adds, and names the commit, the file and the line, never the term. A range
// that holds only a clean commit still passes.
func TestATermAddedInOneCommitAndRemovedInTheNextIsFound(t *testing.T) {
	terms := plantedProfileTerms(t)
	repo := plantRepo(t, "", "Start", "")
	added := commitFile(t, repo, "docs/a.md", "intro\nsee https://jira.zqxacme.example/browse/X-1\n", "Add the docs")
	commitFile(t, repo, "docs/a.md", "", "Take the docs away")
	commitFile(t, repo, "README.md", "Antler reads trackers.\n", "A neutral change")
	if _, err := os.Stat(filepath.Join(repo, "docs", "a.md")); !os.IsNotExist(err) {
		t.Fatalf("the tip still has the file: %v", err)
	}
	for _, span := range []string{"", "HEAD~3..HEAD"} {
		lines, hits, err := termScan{commits: repo, span: span, terms: terms, roster: true}.run()
		if err != nil {
			t.Fatal(err)
		}
		want := "commit " + added[:12] + ": adds docs/a.md:2: planted profile 1 (plant.json), host 1"
		// One line, three terms: the host, its domain, the organisation.
		if hits != 3 || !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Errorf("span %q: %d hit(s), want 3, one saying %q:\n%s", span, hits, want, strings.Join(lines, "\n"))
		}
		assertNoTermIn(t, lines, terms)
	}
	lines, hits, err := termScan{commits: repo, span: "HEAD~1..HEAD", terms: terms, roster: true}.run()
	if err != nil || hits != 0 {
		t.Fatalf("a range holding only the clean commit: %d hit(s) (%v):\n%s", hits, err, strings.Join(lines, "\n"))
	}
}

// A file the commit adds under a term's name is caught by its path even when
// it has no line to read: an empty file, or one the attributes call binary.
func TestAPathACommitAddsIsReadEvenWithNoLines(t *testing.T) {
	terms := plantedProfileTerms(t)
	repo := plantRepo(t, "", "Start", "")
	commitFile(t, repo, ".gitattributes", "*.dat -diff\n", "Mark data files")
	added := commitFile(t, repo, "fixtures/zqxacme.dat", "ZQXP-1\x00binary\n", "Add a data file")
	commitFile(t, repo, "fixtures/zqxacme.dat", "", "Take it away")
	lines, hits, err := termScan{commits: repo, terms: terms, roster: true}.run()
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(lines, "\n")
	for _, want := range []string{
		"commit " + added[:12] + ": changes a path: planted profile 1 (plant.json), organisation 1",
		// -diff and a NUL do not hide the line from the scan.
		"commit " + added[:12] + ": adds fixtures/***.dat:1: planted profile 1 (plant.json), project key 1",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("no line says %q (%d hits):\n%s", want, hits, all)
		}
	}
	assertNoTermIn(t, lines, terms)
}

// A file contentUnread names has its added bytes left unread by the commit
// scan, as the tree scan leaves a binary file's: the README's GIF, whose
// compressed bytes matched a short term by chance. Only that path: the same
// bytes under any other name are still read.
func TestTheCommitScanLeavesAnUnreadFilesBytesButNoOtherFiles(t *testing.T) {
	terms := plantedProfileTerms(t)
	repo := plantRepo(t, "", "Start", "")
	commitFile(t, repo, "docs/media/claude-walk.gif", "GIF89a\x00ZQXP-1\n", "Add the GIF")
	other := commitFile(t, repo, "docs/media/other.gif", "GIF89a\x00ZQXP-1\n", "Add another")
	lines, hits, err := termScan{commits: repo, terms: terms, roster: true}.run()
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(lines, "\n")
	if strings.Contains(all, "claude-walk.gif") {
		t.Errorf("the commit scan read the unread GIF's bytes:\n%s", all)
	}
	want := "commit " + other[:12] + ": adds docs/media/other.gif:1: planted profile 1 (plant.json), project key 1"
	if hits != 1 || !strings.Contains(all, want) {
		t.Errorf("%d hit(s), want 1 saying %q:\n%s", hits, want, all)
	}
}

// A note is published with its notes ref, and `git log --all` walks that ref
// like a branch: a note's text is a line its notes commit adds.
func TestATermInAGitNoteIsFound(t *testing.T) {
	terms := plantedProfileTerms(t)
	repo := plantRepo(t, "", "Start", "")
	plantGit(t, repo, "notes", "add", "-m", "reviewed with the zqxacme team", "HEAD")
	lines, hits, err := termScan{commits: repo, terms: terms, roster: true}.run()
	if err != nil {
		t.Fatal(err)
	}
	if hits != 1 || !strings.Contains(strings.Join(lines, "\n"), ":1: planted profile 1 (plant.json), organisation 1") {
		t.Errorf("%d hit(s), want the note's line:\n%s", hits, strings.Join(lines, "\n"))
	}
	assertNoTermIn(t, lines, terms)
}

// A shallow clone holds the commits its depth reached and no others, so a
// scan of it passes what it never read. It is refused rather than scanned:
// that is how a CI checkout left at its default depth of one would look.
func TestAShallowCloneIsRefusedRatherThanScanned(t *testing.T) {
	terms := plantedProfileTerms(t)
	repo := plantRepo(t, "", "Name zqxacme in the first commit", "")
	commitFile(t, repo, "README.md", "clean\n", "A neutral change")
	clone := filepath.Join(t.TempDir(), "clone")
	plantGit(t, repo, "clone", "-q", "--depth", "1", "file://"+repo, clone)
	_, _, err := termScan{commits: clone, terms: terms, roster: true}.run()
	if err == nil || !strings.Contains(err.Error(), "shallow") {
		t.Fatalf("err = %v, want a refusal naming the shallow clone", err)
	}
}

// The line number a hit gives is the hunk's own: c in "@@ -a,b +c,d @@", and
// never a word of the context git prints after the second @@.
func TestAHunkHeaderGivesTheLineInTheFileAsTheCommitLeftIt(t *testing.T) {
	for header, want := range map[string]int{
		"@@ -0,0 +1 @@":                    1,
		"@@ -3,2 +14,5 @@ func f() {":      14,
		"@@ -3 +0,0 @@ x := y +9":          0,
		"@@ -10,0 +11,2 @@ total = a +100": 11,
		"@@ malformed":                     0,
	} {
		if got := hunkStart(header); got != want {
			t.Errorf("hunkStart(%q) = %d, want %d", header, got, want)
		}
	}
}

// A hand-written entry under three characters is refused, because a typo that
// short fires everywhere -- but an organisation known by two letters is a
// real term, and the public repository's CI has no profile to derive it from.
// A leading = says the entry is meant at any length; the boundaries still
// keep it from firing inside a word.
func TestATermFileLineCanOptIntoAShortTerm(t *testing.T) {
	if _, err := parseList([]byte("zq\n"), "a term"); err == nil || !strings.Contains(err.Error(), "line 1") {
		t.Fatalf("a bare two-letter line: err = %v, want a refusal naming line 1", err)
	}
	for _, empty := range []string{"=\n", "=  \n"} {
		if _, err := parseList([]byte(empty), "a term"); err == nil {
			t.Errorf("%q: an = with nothing after it was taken as a term", empty)
		}
	}
	entries, err := parseList([]byte("# a two-letter organisation\n= zq\n"), "a term")
	if err != nil || len(entries) != 1 || entries[0].value != "zq" || entries[0].line != 2 {
		t.Fatalf("entries = %+v, err = %v; want zq from line 2", entries, err)
	}
	terms := listTerms(entries, "term file")
	s := termScan{tree: plantTree(t, map[string]string{"README.md": "run antler --for zq\n", "docs/a.md": "the azqb tool\n"}),
		terms: terms, roster: true}
	lines, hits, err := s.run()
	if err != nil {
		t.Fatal(err)
	}
	if hits != 1 || !strings.Contains(strings.Join(lines, "\n"), "README.md:1: term file, line 2") {
		t.Errorf("%d hit(s), want README.md's line alone:\n%s", hits, strings.Join(lines, "\n"))
	}
	assertNoTermIn(t, lines, terms)
}

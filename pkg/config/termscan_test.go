package config

import (
	"bufio"
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/envvar"
)

// The public tree's term scan (guard 3 of the split design, run before the
// split as much as after it). dev/term-scan.sh runs TestThePublicTreeNamesNobody
// against a tree -- the copy dev/check-public-tree.sh strips, or a split's
// output -- and, given a repository, its commit metadata.
//
// It is a test-only entry point rather than a program of its own so that it
// derives and matches terms with the very functions the boundary test uses
// (profileTerms, boundedTerm, parseRoster): a second scanner beside the first
// would be a second set of rules to drift. What it adds is reach -- every file
// and every line, not only Go source and goldens -- and sources: the
// repository's profiles, the installed ones, a term file, the people roster
// and the git identity of whoever runs it.

// termScan is one scan: what it reads, and the terms it looks for.
type termScan struct {
	tree    string // every file under it is read; "" for none
	commits string // a repository whose commit metadata is read too; "" for none
	span    string // a revision range of it to read instead of every ref, such as upstream/master..HEAD
	terms   []term
	sources []string // what the terms were read from, for the summary line
	roster  bool     // whether the people roster was among the sources
}

// withoutRoster is the scan's last line when no people roster was read: the
// scan can say nothing about a colleague's login then, and the tree must not
// be published on its word (the person's decision, 2026-12-03).
const withoutRoster = "ran without the people roster: not ready to publish"

// run scans and reports. Every line it returns has been through redact, so no
// line can carry a term, whatever a path or a label happens to contain.
func (s termScan) run() (lines []string, hits int, err error) {
	var found []string
	files, commits := 0, 0
	if s.tree != "" {
		files, found, err = scanTreeLines(s.tree, s.terms)
		if err != nil {
			return nil, 0, err
		}
	}
	if s.commits != "" {
		var more []string
		commits, more, err = scanCommits(s.commits, s.span, s.terms)
		if err != nil {
			return nil, 0, err
		}
		found = append(found, more...)
	}
	lines = append(lines, found...)
	read := fmt.Sprintf("%d file(s)", files)
	if s.commits != "" {
		read += fmt.Sprintf(" and %d commit(s) with their refs", commits)
	}
	if len(s.terms) == 0 {
		lines = append(lines, fmt.Sprintf("term scan: %s read, but there was no term to look for: "+
			"no confidential profile, term file, roster or git identity", read))
	} else {
		lines = append(lines, fmt.Sprintf("term scan: %d hit(s) in %s, against %d term(s) from %s",
			len(found), read, len(s.terms), strings.Join(s.sources, ", ")))
	}
	if !s.roster {
		lines = append(lines, withoutRoster)
	}
	redactors := make([]*regexp.Regexp, 0, len(s.terms))
	for _, tm := range s.terms {
		redactors = append(redactors, regexp.MustCompile("(?i)"+regexp.QuoteMeta(tm.value)))
	}
	for i, l := range lines {
		lines[i] = redact(l, redactors)
	}
	return lines, len(found), nil
}

// redact replaces every occurrence of every term, in any case and inside any
// word, with ***. The hit lines name where a term came from rather than the
// term, but a path, a profile's file name or a ref can still contain one --
// tests/fixtures/org-<name>/ does by design -- so the last word is this, not
// the care each line was built with.
func redact(line string, redactors []*regexp.Regexp) string {
	for _, re := range redactors {
		line = re.ReplaceAllString(line, "***")
	}
	return line
}

// scanTreeLines reads every file under root, its path as well as its lines,
// and reports each hit as "<path>:<line>: <where>". A file carrying a NUL byte
// is binary and only its path is read; a symbolic link's target is read as its
// content, which is what git stores for one.
func scanTreeLines(root string, terms []term) (int, []string, error) {
	var hits []string
	files := 0
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		files++
		for _, tm := range terms {
			if tm.re.MatchString(rel) {
				hits = append(hits, fmt.Sprintf("%s (its path): %s", rel, tm.where()))
			}
		}
		var body []byte
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			body = []byte(target)
		} else if d.Type().IsRegular() {
			if body, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		if bytes.IndexByte(body, 0) >= 0 {
			return nil
		}
		hits = append(hits, scanText(rel+":", body, terms)...)
		return nil
	})
	return files, hits, err
}

// scanText reports each line of body that a term matches, as
// "<prefix><line>: <where>".
func scanText(prefix string, body []byte, terms []term) []string {
	lower := bytes.ToLower(body)
	var present []term
	for _, tm := range terms {
		if tm.in(body, lower) {
			present = append(present, tm)
		}
	}
	if len(present) == 0 {
		return nil
	}
	var hits []string
	for n, line := range strings.Split(string(body), "\n") {
		for _, tm := range present {
			if tm.re.MatchString(line) {
				hits = append(hits, fmt.Sprintf("%s%d: %s", prefix, n+1, tm.where()))
			}
		}
	}
	return hits
}

// gitCommand is git in repo with no configuration but the repository's own,
// so a person's global settings -- a signature shown in every log, a pager, a
// colour -- cannot change what is read. Replace refs are ignored too: a clone
// is not given them, so a commit one stands in for is still what is
// published.
func gitCommand(repo string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", repo, "-c", "log.showSignature=false", "-c", "color.ui=never"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_PAGER=cat",
		"GIT_NO_REPLACE_OBJECTS=1")
	return cmd
}

// git runs gitCommand and returns its output.
func git(repo string, args ...string) ([]byte, error) {
	cmd := gitCommand(repo, args...)
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("git %s: %v: %s", args[0], err, bytes.TrimSpace(ee.Stderr))
		}
		return nil, fmt.Errorf("git %s: %v", args[0], err)
	}
	return out, nil
}

// scanCommits reads what a repository publishes beside its tree: each
// commit's author and committer, names and e-mails, and its message, line by
// line; every line each commit adds, and the paths it changes (scanAdded);
// each ref's name; and an annotated tag's tagger and message. A hit names the
// commit by its hash and a ref by its place in `git for-each-ref`'s order,
// because a ref's name is exactly what may carry the term.
//
// The lines a commit adds are read because the tree at the tip is not the
// history: a term one commit adds and the next removes is gone from the tip,
// and a merge that is not a squash publishes the commit that added it. Read
// with --all, they include git notes, whose text is what a notes ref's
// commits add.
//
// span narrows it to the commits a revision range names and to the branch
// checked out: what a branch offered upstream carries, and nothing of the
// fork's own history behind it (the graduation check, guard 1).
//
// A shallow repository is refused: its history stops where the clone did, so
// a scan of it would pass commits it never read. A CI checkout is shallow
// unless it asks for the whole history.
func scanCommits(repo, span string, terms []term) (int, []string, error) {
	which := "--all"
	if span != "" {
		which = span
	}
	shallow, err := git(repo, "rev-parse", "--is-shallow-repository")
	if err != nil {
		return 0, nil, err
	}
	if strings.TrimSpace(string(shallow)) == "true" {
		return 0, nil, fmt.Errorf("the repository is a shallow clone, so its history stops where the clone did " +
			"and a scan of it would pass the commits it never read: fetch the whole history " +
			"(git fetch --unshallow; on GitHub Actions, actions/checkout with fetch-depth: 0)")
	}
	count, err := git(repo, "rev-list", which, "--count")
	if err != nil {
		return 0, nil, err
	}
	var hits []string
	commits := 0
	if strings.TrimSpace(string(count)) != "0" {
		out, err := git(repo, "log", which, "--no-show-signature", "--format=%H%x1f%an%x1f%ae%x1f%cn%x1f%ce%x1f%B%x1e")
		if err != nil {
			return 0, nil, err
		}
		for _, rec := range strings.Split(string(out), "\x1e") {
			f := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x1f", 6)
			if len(f) != 6 {
				continue
			}
			commits++
			where := "commit " + f[0][:12]
			for i, field := range []string{"author name", "author e-mail", "committer name", "committer e-mail"} {
				hits = append(hits, scanText(where+": "+field+", line ", []byte(f[i+1]), terms)...)
			}
			hits = append(hits, scanText(where+": message line ", []byte(f[5]), terms)...)
		}
		more, err := scanAdded(repo, which, terms)
		if err != nil {
			return 0, nil, err
		}
		hits = append(hits, more...)
	}
	format := "--format=%(refname)%1f%(objecttype)%1f%(taggername)%1f%(taggeremail)%1f%(contents)%1e"
	var refs []byte
	if span == "" {
		refs, err = git(repo, "for-each-ref", format)
	} else if head, herr := git(repo, "symbolic-ref", "-q", "HEAD"); herr == nil {
		refs, err = git(repo, "for-each-ref", format, strings.TrimSpace(string(head)))
	}
	if err != nil {
		return 0, nil, err
	}
	n := 0
	for _, rec := range strings.Split(string(refs), "\x1e") {
		f := strings.SplitN(strings.TrimLeft(rec, "\n"), "\x1f", 5)
		if len(f) != 5 {
			continue
		}
		n++
		kind := "a ref"
		switch {
		case strings.HasPrefix(f[0], "refs/heads/"):
			kind = "a branch"
		case strings.HasPrefix(f[0], "refs/tags/"):
			kind = "a tag"
		case strings.HasPrefix(f[0], "refs/remotes/"):
			kind = "a remote branch"
		}
		where := fmt.Sprintf("ref %d (%s)", n, kind)
		hits = append(hits, scanText(where+": its name, line ", []byte(f[0]), terms)...)
		// A branch's contents are its commit's message, read above; only an
		// annotated tag carries words of its own.
		if f[1] == "tag" {
			hits = append(hits, scanText(where+": tagger name, line ", []byte(f[2]), terms)...)
			hits = append(hits, scanText(where+": tagger e-mail, line ", []byte(f[3]), terms)...)
			hits = append(hits, scanText(where+": message line ", []byte(f[4]), terms)...)
		}
	}
	return commits, hits, nil
}

// contentUnread names the files whose added bytes the commit scan does not
// read, each with the reason; their paths are still read. Only an image the
// person has looked at belongs here: its compressed bytes are no text a term
// can be in, but a short term matches them by chance -- the README's GIF
// matched one 38 times, none of them a word. The tree scan already reads only
// a binary file's path; this is the same for the history, by name, since
// a NUL byte or -diff alone must not hide a file's lines
// (TestAPathACommitAddsIsReadEvenWithNoLines). tests/test_path_classes.py's
// NOT_TEXT lists the same file for the same reason.
var contentUnread = map[string]string{
	"docs/media/claude-walk.gif": "the README's recording of Claude Code on the public repository, checked by eye",
}

// scanAdded reads every line the commits `which` names add, and every path
// they change, as `git log -p` prints them. A hit is "commit <sha12>: adds
// <path>:<line>: <where>", the line numbered in the file as that commit left
// it, or "commit <sha12>: changes a path: <where>".
//
// The patch is asked for in the one shape this reads, whatever the
// repository's own configuration says: no context lines, every file as text
// (an attribute marking a file binary or -diff would otherwise hide its
// lines), no textconv or external diff, renames as a deletion and an addition
// (so a renamed file's every line is read under its new path), the root
// commit's whole tree, and a merge as what it adds to its first parent. It is
// streamed rather than read whole: a repository's full history can be large.
func scanAdded(repo, which string, terms []term) ([]string, error) {
	cmd := gitCommand(repo, "-c", "log.showRoot=true", "-c", "core.quotePath=false",
		"log", which, "--no-show-signature", "--format=%x1e%H", "-p", "-U0", "--text",
		"--no-ext-diff", "--no-textconv", "--no-renames", "--no-color", "--diff-merges=first-parent",
		"--src-prefix=a/", "--dst-prefix=b/")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("git log: %v", err)
	}
	lower := make([][]byte, len(terms))
	for i, tm := range terms {
		lower[i] = bytes.ToLower([]byte(tm.value))
	}
	match := func(line []byte) []term {
		l := bytes.ToLower(line)
		var found []term
		for i, tm := range terms {
			if bytes.Contains(l, lower[i]) && tm.re.Match(line) {
				found = append(found, tm)
			}
		}
		return found
	}
	var hits []string
	commit, path := "", ""
	inHunk, next := false, 0
	r := bufio.NewReader(out)
	for {
		raw, rerr := r.ReadBytes('\n')
		line := bytes.TrimSuffix(raw, []byte("\n"))
		switch {
		case len(line) == 0:
		case line[0] == 0x1e:
			commit, path, inHunk = string(line[1:]), "", false
			if len(commit) > 12 {
				commit = commit[:12]
			}
		case bytes.HasPrefix(line, []byte("diff --git ")):
			inHunk = false
			rest := string(line[len("diff --git "):])
			path = rest
			if n := (len(rest) - 5) / 2; n > 0 && strings.HasPrefix(rest, "a/") && rest[2+n:2+n+3] == " b/" {
				path = rest[2+n+3:]
			}
			for _, tm := range match(line) {
				hits = append(hits, fmt.Sprintf("commit %s: changes a path: %s", commit, tm.where()))
			}
		case !inHunk && bytes.HasPrefix(line, []byte("+++ b/")):
			path = string(line[len("+++ b/"):])
		case bytes.HasPrefix(line, []byte("@@ ")):
			inHunk, next = true, hunkStart(string(line))
		case inHunk && line[0] == '+':
			if _, unread := contentUnread[path]; unread {
				next++
				break
			}
			for _, tm := range match(line[1:]) {
				hits = append(hits, fmt.Sprintf("commit %s: adds %s:%d: %s", commit, path, next, tm.where()))
			}
			next++
		}
		if rerr != nil {
			break
		}
	}
	if err := cmd.Wait(); err != nil {
		return nil, fmt.Errorf("git log -p: %v: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	return hits, nil
}

// hunkStart is the first line number a hunk header gives the file after the
// change: c in "@@ -a,b +c,d @@ <context>", 0 when there is none to read.
// Only the third field is read: the context git prints after the second @@
// is the file's own text, and may hold a word that starts with +.
func hunkStart(header string) int {
	fields := strings.Fields(header)
	if len(fields) < 3 || !strings.HasPrefix(fields[2], "+") {
		return 0
	}
	n, _ := strconv.Atoi(strings.SplitN(fields[2][1:], ",", 2)[0])
	return n
}

// listTerms is a hand-written list's entries as terms, matched by the
// identifier rule: a term file holds hosts and names, so a dot before one is
// a boundary, as it is for a profile's host.
func listTerms(entries []listEntry, from string) []term {
	out := make([]term, 0, len(entries))
	for _, e := range entries {
		out = append(out, term{value: e.value, from: from, kind: "line", n: e.line, re: boundedTerm(e.value, false)})
	}
	return out
}

// rosterTerms is the roster's logins as terms, each keeping the roster's own
// rule (parseRoster).
func rosterTerms(roster []rosterEntry) []term {
	out := make([]term, 0, len(roster))
	for _, e := range roster {
		out = append(out, term{value: e.login, from: "people roster", kind: "line", n: e.line, re: e.re})
	}
	return out
}

// identityTerms is the name and e-mail address git commits as in the checkout
// the scan runs from: the identity most likely to reach a public tree by
// accident -- in a manifest's author, a copyright line, a split's commit made
// without its own identity. A value that contains the project's own public
// identity, the owner in go.mod's module path, is not one: that owner's name
// and GitHub no-reply address are what the public tree is meant to carry.
//
// The address's local part is a term of its own: it is what reaches a tree
// as an account name -- a namespace in a URL, a ref, a login quoted in a
// comment -- where the whole address never does. It is one only from six
// characters up, because a shorter one is too likely a word: measured on the
// public tree, a local part of dev, max, info or admin would fire on 1016,
// 288, 103 and 69 lines, while john.smith, jsmith or martin fire on none.
func identityTerms(checkout, owner string) []term {
	var out []term
	for _, key := range []struct{ config, kind string }{{"user.name", "name"}, {"user.email", "e-mail"}} {
		v, err := exec.Command("git", "-C", checkout, "config", "--get", key.config).Output()
		value := strings.TrimSpace(string(v))
		if err != nil || len([]rune(value)) < 3 {
			continue
		}
		if owner != "" && strings.Contains(strings.ToLower(value), strings.ToLower(owner)) {
			continue
		}
		out = append(out, term{value: value, from: "git identity", kind: key.kind, n: 1, re: boundedTerm(value, false)})
		if local := accountOf(value); key.config == "user.email" && len([]rune(local)) >= 6 {
			out = append(out, term{value: local, from: "git identity", kind: "e-mail local part", n: 1, re: boundedTerm(local, false)})
		}
	}
	return out
}

// accountOf is the account name an e-mail address carries: its local part
// less a +tag, or, in GitHub's no-reply form <id>+<login>, the login.
func accountOf(address string) string {
	local, domain, ok := strings.Cut(address, "@")
	if !ok {
		return ""
	}
	if strings.EqualFold(domain, "users.noreply.github.com") {
		if _, login, ok := strings.Cut(local, "+"); ok {
			return login
		}
		return local
	}
	local, _, _ = strings.Cut(local, "+")
	return local
}

// moduleOwner is the owner segment of go.mod's module path
// (github.com/<owner>/<repository>), or "".
func moduleOwner(gomod string) string {
	raw, err := os.ReadFile(gomod)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if path, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			if parts := strings.Split(strings.TrimSpace(path), "/"); len(parts) >= 2 {
				return parts[1]
			}
		}
	}
	return ""
}

// profilesIn is the terms of every confidential profile directly in dir,
// labelled "<prefix> <n> (<file>)" with n counting on from first: a hit then
// says which profile in a way that survives redact, which blanks a file named
// after its organisation. A directory that does not exist holds none; a
// profile that does not parse stops the scan, because skipping it would hide
// its values.
func profilesIn(dir, prefix string, first int) (terms []term, read, confidential int, err error) {
	paths, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	sort.Strings(paths)
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil, 0, 0, err
		}
		d, err := parseDocument(raw, p)
		if err != nil {
			return nil, 0, 0, fmt.Errorf("%s: %w", p, err)
		}
		read++
		if !d.Confidential {
			continue
		}
		confidential++
		more, err := profileTerms(d, fmt.Sprintf("%s %d (%s)", prefix, first+read-1, filepath.Base(p)), true)
		if err != nil {
			return nil, 0, 0, err
		}
		terms = append(terms, more...)
	}
	return terms, read, confidential, nil
}

// readTermScan gathers a scan from dev/term-scan.sh's environment:
//
//	ANTLER_TERMSCAN_TREE       the tree to scan
//	ANTLER_TERMSCAN_COMMITS    a repository whose commit metadata is scanned
//	ANTLER_TERMSCAN_RANGE      only this revision range of it, and its branch
//	ANTLER_TERMSCAN_PROFILES   directories of the repository's own profiles
//	ANTLER_TERMSCAN_INSTALLED  "0" to leave the installed profiles out
//	ANTLER_TERMSCAN_TERMS      a term file: one term per line, # comments
//
// plus the people roster where the roster check finds it ($ANTLER_PEOPLE,
// else people.local beside the user config) and the git identity of this
// checkout.
func readTermScan() (termScan, error) {
	s := termScan{tree: envvar.Get("TERMSCAN_TREE"), commits: envvar.Get("TERMSCAN_COMMITS"), span: envvar.Get("TERMSCAN_RANGE")}
	add := func(terms []term, read, confidential int, what string) {
		if read > 0 {
			s.terms = append(s.terms, terms...)
			s.sources = append(s.sources, fmt.Sprintf("%d %s profile(s), %d confidential", read, what, confidential))
		}
	}
	n := 1
	for _, dir := range filepath.SplitList(envvar.Get("TERMSCAN_PROFILES")) {
		if dir == "" {
			continue
		}
		terms, read, confidential, err := profilesIn(dir, "repository profile", n)
		if err != nil {
			return s, err
		}
		n += read
		add(terms, read, confidential, "repository")
	}
	if envvar.Get("TERMSCAN_INSTALLED") != "0" {
		n = 1
		var all []term
		read, confidential := 0, 0
		for _, dir := range profileSearchPath() {
			terms, r, c, err := profilesIn(dir.Path, "installed profile", n)
			if err != nil {
				return s, err
			}
			n += r
			read += r
			confidential += c
			all = append(all, terms...)
		}
		add(all, read, confidential, "installed")
	}
	if f := envvar.Get("TERMSCAN_TERMS"); f != "" {
		body, err := os.ReadFile(f)
		if err != nil {
			return s, fmt.Errorf("the term file: %w", err)
		}
		entries, err := parseList(body, "a term")
		if err != nil {
			return s, fmt.Errorf("the term file: %w", err)
		}
		s.terms = append(s.terms, listTerms(entries, "term file")...)
		s.sources = append(s.sources, fmt.Sprintf("the term file (%d)", len(entries)))
	}
	if body, err := os.ReadFile(peoplePath()); err == nil {
		roster, err := parseRoster(body)
		if err != nil {
			return s, fmt.Errorf("the people roster: %w", err)
		}
		if len(roster) > 0 {
			s.terms = append(s.terms, rosterTerms(roster)...)
			s.sources = append(s.sources, fmt.Sprintf("the people roster (%d)", len(roster)))
			s.roster = true
		}
	}
	checkout := filepath.Join("..", "..")
	if identity := identityTerms(checkout, moduleOwner(filepath.Join(checkout, "go.mod"))); len(identity) > 0 {
		s.terms = append(s.terms, identity...)
		s.sources = append(s.sources, fmt.Sprintf("the git identity (%d)", len(identity)))
	}
	s.terms = distinctTerms(s.terms)
	return s, nil
}

// TestThePublicTreeNamesNobody is dev/term-scan.sh's entry point; without
// ANTLER_TERMSCAN_TREE or ANTLER_TERMSCAN_COMMITS it skips, so `go test ./...`
// never runs it by accident. It writes its report to $ANTLER_TERMSCAN_REPORT
// for the script to print, and fails on any hit.
func TestThePublicTreeNamesNobody(t *testing.T) {
	if envvar.Get("TERMSCAN_TREE") == "" && envvar.Get("TERMSCAN_COMMITS") == "" {
		t.Skip("dev/term-scan.sh runs this, naming the tree or repository to scan")
	}
	s, err := readTermScan()
	if err != nil {
		t.Fatal(err)
	}
	lines, hits, err := s.run()
	if err != nil {
		t.Fatal(err)
	}
	text := strings.Join(lines, "\n") + "\n"
	if report := envvar.Get("TERMSCAN_REPORT"); report != "" {
		if err := os.WriteFile(report, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	} else {
		t.Log("\n" + text)
	}
	if hits > 0 {
		t.Errorf("%d hit(s); each names a location and the term's source, never the term", hits)
	}
}

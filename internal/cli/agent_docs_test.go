package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The two files an agent is handed, and the one rail they share: each
// enumerates the write commands and tells the reader the list is exhaustive.
//
// skills/antler/SKILL.md is Claude Code's; AGENTS.md is every other harness's.
var agentFacingFiles = []string{
	filepath.Join("..", "..", "skills", "antler", "SKILL.md"),
	filepath.Join("..", "..", "AGENTS.md"),
}

// writeSet re-reads the emitted document rather than calling
// collectWriteCommands, so these tests grade the same bytes a harness gate
// does -- which is the thing the prose has to agree with.
func writeSet(t *testing.T) (shared, local []string) {
	t.Helper()
	out, errb, code := runAntler(t, "__write-commands")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	var doc struct {
		Commands []struct {
			Path  []string `json:"path"`
			Scope string   `json:"scope"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	for _, c := range doc.Commands {
		name := strings.Join(c.Path, " ")
		switch writeScope(c.Scope) {
		case scopeShared:
			shared = append(shared, name)
		case scopeLocal, scopeConfig:
			local = append(local, name)
		default:
			t.Fatalf("%s has scope %q, which this test does not know how to count", name, c.Scope)
		}
	}
	if len(shared) == 0 || len(local) == 0 {
		t.Fatal("the write set came back empty; there would be nothing to check")
	}
	return shared, local
}

// Every write command is named in both agent-facing files.
//
// CLAUDE.md has carried the instruction since these lists existed -- "New write
// commands must be added to the enumerated write-command list in both SKILL.md
// and AGENTS.md; agents are told those lists are exhaustive" -- and nothing
// enforced it. A command missing from a list an agent is told is exhaustive is
// a command that agent reads as a read: it runs it to find out, and finds out
// by writing to shared state.
//
// The rule is one sentence on purpose, so an editor can follow it without
// reading this test: the command appears in backticks, spelled in full, with or
// without the `antler ` prefix. Both files used their own shorthand for the un-
// forms before this landed -- `antler issue vote` / `unvote` in one, `(+ un- forms)`
// in the other -- and shorthand is exactly what a reader has to expand by
// guessing. `pr unapprove` is the case that shows why: its base verb is
// `approve`, so "the un- form" of the row naming approve is a guess that
// happens to be right, and nothing says so.
// writeListSection returns just the section that carries a file's enumerated
// write list, so a name mentioned ANYWHERE else in the file cannot satisfy the
// check.
//
// That is not hypothetical tidiness. Searching the whole file, AGENTS.md passed
// with `issue unvote` deleted from its enumerated list, because a capability
// table further down also names it -- so the rail CLAUDE.md describes ("a write
// command added without a row fails the build") did not hold for any command
// mentioned twice, which is most of them. Measured, then fixed.
func writeListSection(t *testing.T, path, heading string) string {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	start := strings.Index(text, "\n"+heading+"\n")
	if start < 0 {
		t.Fatalf("%s has no %q section; this test is looking for the wrong thing",
			filepath.Base(path), heading)
	}
	rest := text[start+1:]
	end := strings.Index(rest, "\n## ")
	if end < 0 {
		t.Fatalf("%s's %q section runs to the end of the file; expected a following heading",
			filepath.Base(path), heading)
	}
	return rest[:end]
}

func TestEveryWriteCommandIsNamedInTheAgentFacingFiles(t *testing.T) {
	shared, local := writeSet(t)
	for _, path := range agentFacingFiles {
		text := writeListSection(t, path, "## Write commands")
		for _, group := range [][]string{shared, local} {
			for _, cmd := range group {
				re := regexp.MustCompile("`(?:antler )?" + regexp.QuoteMeta(cmd) + `\b`)
				if !re.MatchString(text) {
					t.Errorf("%s's write list never names %q", filepath.Base(path), cmd)
				}
			}
		}
	}
}

// numberWords covers the range a count of write commands can plausibly take.
// Spelled out because both files spell theirs out.
var numberWords = map[string]int{
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6,
	"seven": 7, "eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12,
	"thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16,
	"seventeen": 17, "eighteen": 18, "nineteen": 19, "twenty": 20,
	"twenty-one": 21, "twenty-two": 22, "twenty-three": 23, "twenty-four": 24,
	"twenty-five": 25, "twenty-six": 26, "twenty-seven": 27, "twenty-eight": 28,
	"twenty-nine": 29,
}

var (
	sharedCountRe = regexp.MustCompile(`naming (\d+) commands`)
	localCountRe  = regexp.MustCompile(`([\w-]+) commands (?:also )?write(?:, but)? only to local disk`)
	whitespaceRe  = regexp.MustCompile(`\s+`)
)

// The counts in prose match the registry.
//
// CLAUDE.md: "Both lists are counted in prose ('Eight commands also write...'),
// so adding one means fixing the number too." A count is the cheapest thing in
// either file to leave behind, and the most quietly wrong: a reader who counts
// the rows and gets a different answer has no way to tell which half is stale.
//
// The local count is len(local)+1, and the +1 is not slack. Both files count
// `log --seen` among the local writes, because it is a thing an agent can
// invoke that writes to disk -- but it is a flag on a read command, so the
// registry has no entry for it and never will. Encoding that here is what stops
// the check firing on two files that are correct; the alternative was rewording
// both to "seven commands and one flag", which trades a true sentence for an
// easier assertion.
func TestTheProseWriteCountsMatchTheRegistry(t *testing.T) {
	shared, local := writeSet(t)
	const seenFlag = 1 // log --seen; see above
	for _, path := range agentFacingFiles {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		// Normalised: both sentences wrap across lines, and a reflow should
		// not be able to switch this check off.
		text := whitespaceRe.ReplaceAllString(string(body), " ")
		name := filepath.Base(path)

		m := localCountRe.FindStringSubmatch(text)
		if m == nil {
			t.Errorf("%s no longer states how many commands write only to local disk; "+
				"the sentence this reads is the one CLAUDE.md says to keep in step", name)
		} else {
			got, ok := numberWords[strings.ToLower(m[1])]
			if !ok {
				t.Errorf("%s: %q is not a number word this test knows", name, m[1])
			} else if want := len(local) + seenFlag; got != want {
				t.Errorf("%s says %d commands write only to local disk; the registry has %d, "+
					"plus log --seen, so the number is %d", name, got, len(local), want)
			}
		}

		// Only SKILL.md counts the shared commands in prose; AGENTS.md
		// enumerates them without a total.
		if m := sharedCountRe.FindStringSubmatch(text); m != nil {
			got := 0
			for _, c := range m[1] {
				got = got*10 + int(c-'0')
			}
			if got != len(shared) {
				t.Errorf("%s says the table names %d commands; the registry has %d shared writes",
					name, got, len(shared))
			}
		}
	}
}

// docs/antler.md is the human reference, and its Writes section makes the same
// promise the two agent-facing files do -- "writes are confined to the commands
// above". It was not covered by the check above, and it had drifted: it named
// 17 of the 23, silently missing the watch, unwatch and vote pairs on both
// nouns. A reader counting on "confined to the commands above" was counting on
// a list six short.
//
// Only the shared set is graded here. The local writes are prose in this file
// rather than an enumerated list -- `config --init` and `context --init` write
// local state and are flags on read commands, so the registry has no entry for
// them, the same way it has none for `log --seen`.
func TestTheReferenceNamesEveryWriteCommandToSharedState(t *testing.T) {
	shared, _ := writeSet(t)
	text := writeListSection(t, filepath.Join("..", "..", "docs", "antler.md"), "## Writes")
	for _, cmd := range shared {
		re := regexp.MustCompile("`(?:antler )?" + regexp.QuoteMeta(cmd) + `\b`)
		if !re.MatchString(text) {
			t.Errorf("docs/antler.md's Writes section never names %q", cmd)
		}
	}
}

// Both agent-facing files tell an agent never to run `antler tui`, and give
// both reasons: it hangs waiting for keystrokes that never come, and the hung
// process is one that could change shared state if a keystroke landed.
//
// CLAUDE.md asks for exactly this ("Keep both reasons, in both files") and
// nothing checked it. A file cut down to a core, with the rest moved to
// references loaded on demand, is the edit most likely to drop a paragraph
// that reads like background -- and the second reason is the one that does.
func TestBothAgentFilesGiveBothReasonsNeverToRunTheTUI(t *testing.T) {
	for _, path := range agentFacingFiles {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text := strings.ToLower(whitespaceRe.ReplaceAllString(string(body), " "))
		for _, want := range []struct{ phrase, what string }{
			{"never run `antler tui`", "the instruction itself"},
			{"waits for keystrokes", "the first reason: it hangs"},
			{"change shared state", "the second reason: the hung process can write"},
		} {
			if !strings.Contains(text, want.phrase) {
				t.Errorf("%s no longer says %q (%s)", filepath.Base(path), want.phrase, want.what)
			}
		}
	}
}

// skillReferences lists skills/antler/references/*.md by base name.
func skillReferences(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("..", "..", "skills", "antler", "references", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("skills/antler/references/ holds no .md file; the skill's core points at files that are not there")
	}
	names := make([]string, len(paths))
	for i, p := range paths {
		names[i] = filepath.Base(p)
	}
	return names
}

var referenceNameRe = regexp.MustCompile("references/([A-Za-z0-9._-]+\\.md)")

// The skill is a core an agent reads on every trigger and references it reads
// only when the core sends it there. The core's index is the only way an
// agent learns a reference exists -- nothing lists a skill's other files for
// it -- so a reference the core does not name is never read, and a name the
// core gives for a file that is not there sends the agent to nothing.
//
// And an agent decides from a reference's first line whether it was the right
// one to open, so each says when to read it, in the same words.
func TestTheSkillsCoreIndexesEveryReferenceAndEachSaysWhenToReadIt(t *testing.T) {
	refs := skillReferences(t)
	core, err := os.ReadFile(filepath.Join("..", "..", "skills", "antler", "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	named := map[string]bool{}
	for _, m := range referenceNameRe.FindAllStringSubmatch(string(core), -1) {
		named[m[1]] = true
	}
	have := map[string]bool{}
	for _, name := range refs {
		have[name] = true
		if !named[name] {
			t.Errorf("references/%s is never named in SKILL.md, so no agent will open it", name)
		}
		body, err := os.ReadFile(filepath.Join("..", "..", "skills", "antler", "references", name))
		if err != nil {
			t.Fatal(err)
		}
		first, _, _ := strings.Cut(string(body), "\n")
		if !strings.HasPrefix(first, "Read this when ") {
			t.Errorf("references/%s's first line is %q; it should say when to read it (\"Read this when ...\")", name, first)
		}
	}
	for name := range named {
		if !have[name] {
			t.Errorf("SKILL.md names references/%s, which does not exist", name)
		}
	}
}

// AGENTS.md mirrors the skill's core and, for everything else, points at the
// same references by path: a harness without skills can still read a file. It
// is one file on purpose (the skills-tiering design's D4), so the references
// are how it stays short -- and a reference it never names is one no harness
// but Claude Code will find, while a path it names that is not there sends the
// reader to nothing.
//
// This pins the index, not the prose. Whether the two cores say the same thing
// is still for a reviewer to read; the write lists, their counts and the two
// reasons never to run `antler tui` are graded above.
func TestAGENTSLinksEverySkillReference(t *testing.T) {
	refs := skillReferences(t)
	body, err := os.ReadFile(filepath.Join("..", "..", "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	named := map[string]bool{}
	for _, m := range regexp.MustCompile("skills/antler/references/([A-Za-z0-9._-]+\\.md)").FindAllStringSubmatch(string(body), -1) {
		named[m[1]] = true
	}
	have := map[string]bool{}
	for _, name := range refs {
		have[name] = true
		if !named[name] {
			t.Errorf("AGENTS.md never names skills/antler/references/%s", name)
		}
	}
	for name := range named {
		if !have[name] {
			t.Errorf("AGENTS.md names skills/antler/references/%s, which does not exist", name)
		}
	}
}

// sectionOf returns the body of a "## " section, up to the next one or the end
// of the file, and whether the file has it.
func sectionOf(text, heading string) (string, bool) {
	start := strings.Index(text, "\n"+heading+"\n")
	if start < 0 {
		return "", false
	}
	rest := text[start+len(heading)+2:]
	if end := strings.Index(rest, "\n## "); end >= 0 {
		rest = rest[:end]
	}
	return rest, true
}

// mirroredSections are the parts of the skill's core that AGENTS.md carries
// word for word: what an agent needs on every use whatever its harness. The
// others differ on purpose -- the core's tool names and write queue are Claude
// Code's -- and the write lists in both are graded above.
var mirroredSections = []string{
	"## Addressing: roles, refs and `--for`",
	"## Reading",
	"## Guardrails",
}

// AGENTS.md is the harness-neutral mirror of the skill's core, and CLAUDE.md's
// one-line rule for the pair is that they must not drift. Two hand-kept copies
// of the same paragraphs drift by default: an edit lands in the file its author
// had open. So the shared sections are compared, after the one difference the
// mirror is allowed -- AGENTS.md names a reference by its path from the
// repository root, the skill by its path from the skill -- and after whitespace,
// so a reflow is free.
func TestAGENTSMirrorsTheCoresSharedSectionsWordForWord(t *testing.T) {
	read := func(parts ...string) string {
		body, err := os.ReadFile(filepath.Join(append([]string{"..", ".."}, parts...)...))
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	core := read("skills", "antler", "SKILL.md")
	mirror := read("AGENTS.md")
	for _, heading := range mirroredSections {
		c, ok := sectionOf(core, heading)
		if !ok {
			t.Errorf("SKILL.md has no %q section", heading)
			continue
		}
		m, ok := sectionOf(mirror, heading)
		if !ok {
			t.Errorf("AGENTS.md has no %q section; it mirrors the skill's", heading)
			continue
		}
		cw := strings.Fields(strings.ReplaceAll(c, "`references/", "`skills/antler/references/"))
		mw := strings.Fields(m)
		for i := 0; i < len(cw) || i < len(mw); i++ {
			if i >= len(cw) || i >= len(mw) || cw[i] != mw[i] {
				at := func(w []string) string {
					lo, hi := max(0, i-4), min(len(w), i+5)
					return strings.Join(w[lo:hi], " ")
				}
				t.Errorf("%s: AGENTS.md and SKILL.md part at word %d:\n  SKILL.md:  ...%s...\n  AGENTS.md: ...%s...",
					heading, i, at(cw), at(mw))
				break
			}
		}
	}
}

// A fork keeps the rules its agents must follow -- where its toolchain may be
// named, which servers take a test write -- in .claude/rules/, which Claude
// Code loads beside CLAUDE.md and no other harness reads unprompted. A harness
// that reads only AGENTS.md (Codex reads it from the repository root by
// convention) would otherwise work in a fork's checkout without them, so the
// opening, which no mirror test holds to the skill's words, sends it there.
// It names no file: public Antler ships none, and the sentence is still true.
func TestAGENTSSendsAHarnessToAForksRulesBeforeItsFirstWrite(t *testing.T) {
	body, err := os.ReadFile(filepath.Join("..", "..", "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	opening, _, _ := strings.Cut(string(body), "\n## ")
	flat := strings.Join(strings.Fields(opening), " ")
	for _, want := range []string{"`.claude/rules/`", "before your first commit or write"} {
		if !strings.Contains(flat, want) {
			t.Errorf("AGENTS.md's opening does not say %q: a harness reading only it misses a fork's rules", want)
		}
	}
}

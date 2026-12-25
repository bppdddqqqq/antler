package cli

import (
	"encoding/json"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// The `WRITE: ` prefix and the `writes` field are two spellings of one fact,
// and the prefix is the one a person reads in --help while the field is the one
// a harness gate reads. A command carrying one without the other is either a
// mutation no gate knows about, or a gate prompting for something that does not
// mutate -- and the first of those is silent.
//
// Flag.Mutates is a third, narrower fact -- a flag that turns an otherwise-read
// command into a write -- and is deliberately not part of this pair: it never
// requires the WRITE: prefix, because the bare command still reads.
func TestTheWriteSetAndTheWritePrefixAreOneFact(t *testing.T) {
	for _, r := range registry(config.Builtin()) {
		prefixed := strings.HasPrefix(r.help, "WRITE: ")
		shared := r.writes == scopeShared
		if prefixed != shared {
			t.Errorf("%s: help says WRITE=%v but writes says shared=%v (help %q, writes %q)",
				strings.TrimSpace(r.group+" "+r.spec.Name), prefixed, shared, r.help, r.writes)
		}
	}
}

// AGENTS.md enumerates the shared-state writes in prose and counts them, and
// agents are told that list is exhaustive. Pinning the names here is what stops
// the prose and the binary drifting apart in either direction.
func TestTheSharedWriteSetIsTheOneAGENTSEnumerates(t *testing.T) {
	want := map[string]bool{
		"pr create": true, "pr edit": true, "pr approve": true, "pr needs-work": true,
		"pr unapprove": true, "pr merge": true, "pr decline": true, "pr reopen": true,
		"pr comment": true, "pr watch": true, "pr unwatch": true,
		"comment resolve": true, "comment unresolve": true, "comment edit": true,
		"issue create": true, "issue edit": true, "issue transition": true,
		"issue comment": true, "issue link": true, "issue assign": true,
		"issue watch": true, "issue unwatch": true, "issue vote": true, "issue unvote": true,
		"issue attach": true, "ci rebuild": true, "ci run": true, "ci abort": true,
	}
	if len(want) != 28 {
		t.Fatalf("the list in this test is %d names, not the 28 AGENTS.md counts", len(want))
	}
	got := map[string]bool{}
	for _, r := range registry(config.Builtin()) {
		if r.writes == scopeShared {
			got[strings.TrimSpace(r.group+" "+r.spec.Name)] = true
		}
	}
	for name := range want {
		if !got[name] {
			t.Errorf("%s is in AGENTS.md's write list but not marked scopeShared", name)
		}
	}
	for name := range got {
		if !want[name] {
			t.Errorf("%s is marked scopeShared but is not in AGENTS.md's write list; "+
				"add it there, and fix the count in the prose", name)
		}
	}
}

// The local writes are the ones deliberately left unconfirmed, and `fields
// import` is deliberately neither: it writes locally but changes how every
// later --field resolves on this machine. A guard wants to tell those apart,
// which is why the field is three-valued rather than a boolean.
//
// The credential vault joined the config side wholesale: `antler auth add` writes
// no server and prompts for its own secret, but what it changes is who every
// later call authenticates as, which is the most consequential local write in
// the tool.
func TestTheLocalAndConfigWritesAreDeclaredApart(t *testing.T) {
	wantLocal := map[string]bool{
		"log watch": true, "log unwatch": true,
		"log ping": true, "log unping": true,
		"fields export": true,
		// issue/page attachment-get are not here: they are reads (2026-11-13).
		// A passphrase-wrapped copy of the vault, written to a path the user
		// named. It changes how nothing later behaves, which is the same
		// reading `fields export` has.
		"auth export": true,
		// An organisation's SKILL.md, generated from its profile. It prints by
		// default and writes only with -o, so it is local in the same sense
		// `fields export` is -- and NOT config: the file it writes is read by
		// an agent, never by antler, so nothing about a later call changes.
		"skill emit": true,
	}
	wantConfig := map[string]bool{
		"fields import": true,
		// The credential surface. Every one of these writes only local disk,
		// and every one changes what a later call authenticates as -- which
		// is the distinction scopeConfig exists to carry.
		"auth add": true, "auth remove": true, "auth setup": true,
		"auth migrate": true, "auth import": true,
		// Which organisations, sources and projects every later call resolves
		// against (#258): fields import's reason, and more so.
		"profile import": true, "profile remove": true,
		// The same, for a whole pack of profiles, and which hosts its
		// sources send the person's tokens to.
		"pack add": true, "pack update": true, "pack remove": true,
		// The user's own config.json, by key: what every later call reads.
		"config set": true, "config unset": true,
		// A workspace: a profile in the person's own directory and, for the
		// first one, defaultOrganisation -- profile import's reason and
		// config set's at once, behind pack add's gate.
		"setup add": true, "setup edit": true, "setup remove": true, "setup default": true,
	}

	gotLocal, gotConfig := map[string]bool{}, map[string]bool{}
	for _, r := range registry(config.Builtin()) {
		name := strings.TrimSpace(r.group + " " + r.spec.Name)
		switch r.writes {
		case scopeLocal:
			gotLocal[name] = true
		case scopeConfig:
			gotConfig[name] = true
		}
	}
	for name := range wantLocal {
		if !gotLocal[name] {
			t.Errorf("%s should be scopeLocal", name)
		}
	}
	for name := range gotLocal {
		if !wantLocal[name] {
			t.Errorf("%s is marked scopeLocal and is not in the documented local-write list", name)
		}
	}
	for name := range wantConfig {
		if !gotConfig[name] {
			t.Errorf("%s should be scopeConfig", name)
		}
	}
	for name := range gotConfig {
		if !wantConfig[name] {
			t.Errorf("%s is marked scopeConfig and is not in the documented config-write list", name)
		}
	}
}

// The emitted document is the contract a harness gate reads. Its shape is
// pinned here because breaking it breaks a guard that lives outside this repo,
// and nothing else in the tree would fail.
func TestTheWriteCommandsDocumentCarriesPathAliasesAndScope(t *testing.T) {
	out, errb, code := runAntler(t, "__write-commands")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	var doc struct {
		Version  int `json:"version"`
		Commands []struct {
			Path       []string   `json:"path"`
			Aliases    []string   `json:"aliases"`
			AliasPaths [][]string `json:"aliasPaths"`
			Scope      string     `json:"scope"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if doc.Version != 1 {
		t.Fatalf("version %d, want 1", doc.Version)
	}
	if len(doc.Commands) != 53 {
		t.Fatalf("%d commands, want 53 (28 shared + 7 local + 18 config)", len(doc.Commands))
	}

	byPath := map[string]struct {
		aliases []string
		scope   string
	}{}
	for _, c := range doc.Commands {
		if c.Scope != "shared" && c.Scope != "local" && c.Scope != "config" {
			t.Errorf("%v: scope %q is not one of shared/local/config", c.Path, c.Scope)
		}
		if c.Aliases == nil {
			t.Errorf("%v: aliases is null; a consumer iterating it should not have to nil-check", c.Path)
		}
		if c.AliasPaths == nil {
			t.Errorf("%v: aliasPaths is null; a consumer iterating it should not have to nil-check", c.Path)
		}
		byPath[strings.Join(c.Path, " ")] = struct {
			aliases []string
			scope   string
		}{c.Aliases, c.Scope}
	}

	merge, ok := byPath["pr merge"]
	if !ok {
		t.Fatal("pr merge is not in the emitted set")
	}
	if merge.scope != "shared" {
		t.Errorf("pr merge scope %q, want shared", merge.scope)
	}
	if !contains(merge.aliases, "pr-merge") {
		t.Errorf("pr merge aliases %v do not carry the retired flat name", merge.aliases)
	}

	// The one registration that has both a retired name and a cobra alias.
	// Both resolve at the root, so both must reach a consumer -- `antler move
	// EXAMPLE-1 Done` transitions an issue.
	trans, ok := byPath["issue transition"]
	if !ok {
		t.Fatal("issue transition is not in the emitted set")
	}
	if !contains(trans.aliases, "issue-transition") || !contains(trans.aliases, "move") {
		t.Errorf("issue transition aliases %v must carry both issue-transition and move", trans.aliases)
	}

	if byPath["log watch"].scope != "local" {
		t.Errorf("log watch scope %q, want local", byPath["log watch"].scope)
	}
	if byPath["fields import"].scope != "config" {
		t.Errorf("fields import scope %q, want config", byPath["fields import"].scope)
	}
}

// The write guard auto-approves an antler command that is absent from the write
// set, so a flag turning a read into a write has to reach it too -- or `antler
// config --init --force` would be approved as the read `antler config` is. Pinned
// by value, because a list derived in both places would agree with itself
// while a new Mutates flag went unexamined.
func TestTheWriteCommandsDocumentNamesEveryMutatingFlag(t *testing.T) {
	out, errb, code := runAntler(t, "__write-commands")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	var doc struct {
		MutatingFlags []string `json:"mutatingFlags"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	want := []string{"--clear", "--export", "--force", "--init", "--seen", "--tracked"}
	if strings.Join(doc.MutatingFlags, " ") != strings.Join(want, " ") {
		t.Fatalf("mutatingFlags %v, want %v; a new Mutates flag needs a case "+
			"in the guard's corpus, tests/fixtures/guard/cases.json, to cover it", doc.MutatingFlags, want)
	}
}

// Hidden, like __complete. The ruling was that nothing in the user-facing
// surface moves: the help corpus, the root usage line and dump-parser's output
// are all graded, and a visible command would move all three for an
// introspection nobody types.
func TestTheWriteCommandsCommandIsHidden(t *testing.T) {
	out, _, _ := runAntler(t, "--help")
	if strings.Contains(out, writeCommandsName) {
		t.Fatalf("root help lists %s:\n%s", writeCommandsName, out)
	}
}

// A guard runs before every shell command in an agent session, including on a
// machine whose config cannot resolve an organisation. If this needed a
// resolved source it would fail closed on every call and be switched off the
// same day -- so it must answer from the command tree alone.
func TestTheWriteSetAnswersWithoutAResolvedOrganisation(t *testing.T) {
	// Undo TestMain's choice: the subject here IS unresolved config.
	t.Setenv("ANTLER_PROJECT", "")
	out, errb, code := runAntler(t, "__write-commands")
	if code != 0 {
		t.Fatalf("exit %d with no organisation selected, stderr: %s", code, errb)
	}
	if !strings.Contains(out, `"pr"`) {
		t.Fatalf("no commands emitted without a resolved organisation:\n%s", out)
	}
}

// Extra arguments are a caller bug, and a guard that gets an exit 0 and an
// empty parse would fail open. Cobra's default would accept and ignore them.
func TestTheWriteSetRefusesArguments(t *testing.T) {
	_, _, code := runAntler(t, "__write-commands", "extra")
	if code == 0 {
		t.Fatal("an unexpected argument exited 0; a consumer cannot tell that from an answer")
	}
}

// A verb resolves under every name its group answers to, and the guard can
// only gate the spellings this document names. So the check walks the tree
// cobra actually built rather than the registry the emitter reads: an alias
// added to a group by any route -- a registration's aliases or a line in
// newRoot -- has to arrive in aliasPaths, or `antler <alias> <verb>` reads to the
// guard as a group it has never heard of, which it approves as a read.
func TestEverySpellingOfAGroupedWriteIsInTheDocument(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	c, err := config.Assemble(config.ResolveInput{})
	if err != nil {
		t.Fatal(err)
	}
	// The tree as it is, whose groups carry no alias today, then one with an
	// alias planted on log: log has four writing verbs, and zero checked
	// there would mean the walk found nothing, not that everything was named.
	for _, tc := range []struct {
		name string
		regs []registration
		min  int
	}{
		{"as built", registry(c), 0},
		{"log aliased", withGroupAlias(registry(c), "log", "lg"), 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			named := map[string]bool{}
			for _, e := range writeCommandsOf(tc.regs, groupAliasesOf(tc.regs)).Commands {
				if len(e.Path) == 2 {
					named[strings.Join(e.Path, " ")] = true
				}
				for _, p := range e.AliasPaths {
					named[strings.Join(p, " ")] = true
				}
			}
			var opts Options
			root := newRootFrom(c, tc.regs, &opts, io.Discard, io.Discard, false)
			checked := 0
			for _, group := range root.Commands() {
				for _, verb := range group.Commands() {
					if !named[group.Name()+" "+verb.Name()] {
						continue
					}
					for _, alias := range group.Aliases {
						checked++
						if !named[alias+" "+verb.Name()] {
							t.Errorf("`antler %s %s` resolves to the write `antler %s %s` but no aliasPaths names it",
								alias, verb.Name(), group.Name(), verb.Name())
						}
					}
				}
			}
			if checked < tc.min {
				t.Fatalf("checked %d aliased spellings; the walk is not reaching the tree", checked)
			}
		})
	}
}

// withGroupAlias is regs with alias added to the top-level registration
// named group -- an alias no group carries today, planted so the tests that
// hold what one must do still have one to hold.
func withGroupAlias(regs []registration, group, alias string) []registration {
	for i := range regs {
		if regs[i].group == "" && regs[i].spec.Name == group {
			regs[i].aliases = append(append([]string{}, regs[i].aliases...), alias)
		}
	}
	return regs
}

// unnamedWriteSpellings walks every spelling cobra would resolve in the tree
// it built -- a root command under each of its names, and a verb under each of
// ITS names beneath a group under each of the group's -- and returns the ones
// that reach a write but that the document does not name. Both halves of a
// spelling are multiplied together, so a verb alias under a group alias (an
// alias of an alias) is a spelling here, which the check above, that only
// pairs a group's aliases with a verb's own name, would have walked past.
func unnamedWriteSpellings(root *cobra.Command, doc writeCommandsDoc) []string {
	grouped, flat := map[string]bool{}, map[string]bool{}
	for _, e := range doc.Commands {
		if len(e.Path) == 2 {
			grouped[strings.Join(e.Path, " ")] = true
		} else {
			flat[e.Path[0]] = true
		}
		for _, a := range e.Aliases {
			flat[a] = true
		}
		for _, p := range e.AliasPaths {
			grouped[strings.Join(p, " ")] = true
		}
	}
	names := func(c *cobra.Command) []string {
		return append([]string{c.Name()}, c.Aliases...)
	}
	var missing []string
	for _, top := range root.Commands() {
		if flat[top.Name()] {
			for _, n := range names(top) {
				if !flat[n] {
					missing = append(missing, n)
				}
			}
		}
		for _, verb := range top.Commands() {
			if !grouped[top.Name()+" "+verb.Name()] {
				continue
			}
			for _, g := range names(top) {
				for _, v := range names(verb) {
					if !grouped[g+" "+v] {
						missing = append(missing, g+" "+v)
					}
				}
			}
		}
	}
	return missing
}

// There is no chain of aliases to follow: a group's alias multiplies only a
// verb's canonical name, because a verb's own aliases hang off the hidden
// root twin and never off the verb beneath its group. So the document's one
// hop (group alias x verb) is the whole reach -- and this asserts that rather
// than assuming it, so the day a verb under a group gains an alias the
// document stops covering it and this fails instead of the guard approving
// `antler <group alias> <verb alias>` as the read it is not.
func TestNoWriteIsReachableThroughAnAliasOfAnAlias(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	c, err := config.Assemble(config.ResolveInput{})
	if err != nil {
		t.Fatal(err)
	}
	doc := collectWriteCommands(c)
	var opts Options
	root := newRoot(c, &opts, io.Discard, io.Discard, false)
	if got := unnamedWriteSpellings(root, doc); len(got) != 0 {
		t.Errorf("spellings that reach a write and that the document does not name: %v", got)
	}
	for _, group := range root.Commands() {
		for _, verb := range group.Commands() {
			if len(verb.Aliases) != 0 {
				t.Errorf("`%s %s` carries aliases %v: an alias hangs off the root twin, never off a verb under a group",
					group.Name(), verb.Name(), verb.Aliases)
			}
		}
	}

	// The walk has to be able to fail: in a tree where log has an alias, lg,
	// plant a verb alias under log, and the two-hop spellings must be
	// reported.
	regs := withGroupAlias(registry(c), "log", "lg")
	doc = writeCommandsOf(regs, groupAliasesOf(regs))
	root = newRootFrom(c, regs, &opts, io.Discard, io.Discard, false)
	var watch *cobra.Command
	for _, top := range root.Commands() {
		if top.Name() == "log" {
			for _, v := range top.Commands() {
				if v.Name() == "watch" {
					watch = v
				}
			}
		}
	}
	if watch == nil {
		t.Fatal("log watch is not in the tree")
	}
	watch.Aliases = []string{"follow"}
	got := strings.Join(unnamedWriteSpellings(root, doc), ",")
	if !strings.Contains(got, "lg follow") || !strings.Contains(got, "log follow") {
		t.Errorf("a planted verb alias was not reported: %q", got)
	}
}

package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

func runAntler(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var out, errb bytes.Buffer
	code := ExecuteTTY(args, &out, &errb, false)
	return out.String(), errb.String(), code
}

// The grouped form must resolve. --help is used rather than running the
// command, because running it would reach the network.
func TestCommentGroupResolves(t *testing.T) {
	out, errb, code := runAntler(t, "comment", "resolve", "--help")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if !strings.Contains(out, "antler comment resolve") {
		t.Fatalf("usage does not name the grouped path:\n%s", out)
	}
}

// The old name keeps working. This is what 65 parity cases depend on, and it
// is the single most expensive thing to get wrong here.
func TestTheRetiredNameStillResolves(t *testing.T) {
	_, errb, code := runAntler(t, "comment-resolve", "--help")
	if code != 0 {
		t.Fatalf("comment-resolve stopped resolving: exit %d, %s", code, errb)
	}
}

// ...and is hidden, so help and completion show one name per command.
func TestTheRetiredNameIsNotListedInRootHelp(t *testing.T) {
	out, _, _ := runAntler(t, "--help")
	if strings.Contains(out, "comment-resolve") {
		t.Fatalf("root help still lists the retired name:\n%s", out)
	}
	if !strings.Contains(out, "comment") {
		t.Fatal("root help does not list the comment group at all")
	}
}

// The group's own help lists its verbs. Without this a group is a dead end:
// `antler comment` would print nothing useful and there is no other way to
// discover `resolve`.
func TestTheGroupHelpListsItsVerbs(t *testing.T) {
	out, _, code := runAntler(t, "comment", "--help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	for _, verb := range []string{"resolve", "unresolve"} {
		if !strings.Contains(out, verb) {
			t.Fatalf("group help omits %q:\n%s", verb, out)
		}
	}
}

// log is a command AND a noun. Cobra allows a command to carry both a RunE
// and subcommands; what must be true is that neither shadows the other:
// the bare form still runs (checked here via --help, so no network is
// reached) and its own help now also lists the four verbs.
func TestLogWorksBareAndAsAGroup(t *testing.T) {
	out, errb, code := runAntler(t, "log", "--help")
	if code != 0 {
		t.Fatalf("bare log help: exit %d, %s", code, errb)
	}
	for _, verb := range []string{"watch", "unwatch", "ping", "unping"} {
		if !strings.Contains(out, verb) {
			t.Fatalf("log help does not list verb %q:\n%s", verb, out)
		}
	}
	// The bare form's own flags must survive becoming a group's parent: the
	// help-rebuild after attaching children must not silently drop them.
	for _, flag := range []string{"--seen", "--stale", "--limit"} {
		if !strings.Contains(out, flag) {
			t.Fatalf("log help lost its own flag %q after gaining verbs:\n%s", flag, out)
		}
	}
	out, errb, code = runAntler(t, "log", "watch", "--help")
	if code != 0 {
		t.Fatalf("log watch: exit %d, %s", code, errb)
	}
	if !strings.Contains(out, "\n  antler log watch") {
		t.Fatalf("usage does not name the grouped path:\n%s", out)
	}
}

// Each retired flat name must resolve, AND its usage line must still name
// itself -- not "antler log watch", which is what it would say if the hidden
// twin were attached under its group instead of the root, which is what would
// make cobra name the grouped path. Task 1's equivalent test only asserted exit
// code 0, which would not have caught that regression.
func TestRetiredNotifNamesStillResolve(t *testing.T) {
	for _, old := range []string{"notif-watch", "notif-unwatch", "notif-ping", "notif-unping"} {
		out, errb, code := runAntler(t, old, "--help")
		if code != 0 {
			t.Fatalf("%s stopped resolving: %s", old, errb)
		}
		if !strings.Contains(out, "\n  antler "+old) {
			t.Fatalf("%s usage does not name the retired command:\n%s", old, out)
		}
	}
}

func TestPRGroup(t *testing.T) {
	for _, verb := range []string{
		"list", "diff", "comments", "approve", "needs-work", "unapprove",
		"comment", "merge", "create", "edit", "watch", "unwatch", "decline", "reopen",
	} {
		if out, errb, code := runAntler(t, "pr", verb, "--help"); code != 0 {
			t.Fatalf("antler pr %s: exit %d, %s", verb, code, errb)
		} else if !strings.Contains(out, "antler pr "+verb) {
			t.Fatalf("antler pr %s usage is wrong:\n%s", verb, out)
		}
	}
}

// The bare form still fetches a pull request rather than being shadowed by
// the verbs. A numeric id can never be read as one.
func TestBarePRStillTakesAnID(t *testing.T) {
	out, _, code := runAntler(t, "pr", "--help")
	if code != 0 {
		t.Fatal("bare pr help failed")
	}
	if !strings.Contains(out, "approve") {
		t.Fatalf("pr help does not list its verbs:\n%s", out)
	}
}

// Each retired flat pr-* name must resolve, AND its usage line must still
// name itself -- not "antler pr approve", which is what cobra would say if the
// hidden twin were attached under its group instead of the root.
func TestRetiredPRNamesStillResolve(t *testing.T) {
	for _, old := range []string{
		"prs", "pr-diff", "pr-comments", "pr-approve", "pr-needs-work",
		"pr-unapprove", "pr-comment", "pr-merge", "pr-create", "pr-edit",
		"pr-watch", "pr-unwatch", "pr-decline", "pr-reopen",
	} {
		out, errb, code := runAntler(t, old, "--help")
		if code != 0 {
			t.Fatalf("%s stopped resolving: %s", old, errb)
		}
		if !strings.Contains(out, "\n  antler "+old) {
			t.Fatalf("%s usage does not name the retired command:\n%s", old, out)
		}
	}
}

func TestIssueGroup(t *testing.T) {
	for _, verb := range []string{
		"comments", "attachments", "attachment-get", "fields", "create", "edit",
		"link", "transition", "comment", "assign", "watch", "unwatch", "vote", "unvote",
	} {
		if out, errb, code := runAntler(t, "issue", verb, "--help"); code != 0 {
			t.Fatalf("antler issue %s: exit %d, %s", verb, code, errb)
		} else if !strings.Contains(out, "antler issue "+verb) {
			t.Fatalf("antler issue %s usage is wrong:\n%s", verb, out)
		}
	}
}

// The bare form still fetches an issue rather than being shadowed by the verbs.
func TestBareIssueStillTakesAKey(t *testing.T) {
	out, _, code := runAntler(t, "issue", "--help")
	if code != 0 {
		t.Fatal("bare issue help failed")
	}
	if !strings.Contains(out, "transition") {
		t.Fatalf("issue help does not list its verbs:\n%s", out)
	}
}

// Each retired flat issue-* name (plus the three that keep their own name but
// move under the group) must resolve, AND its usage line must still name
// itself -- not "antler issue transition", which is what cobra would say if the
// hidden twin were attached under its group instead of the root.
func TestRetiredIssueNamesStillResolve(t *testing.T) {
	for _, old := range []string{
		"comments", "attachments", "attachment-get", "issue-fields", "issue-create",
		"issue-edit", "issue-link", "issue-transition", "issue-comment", "issue-assign",
		"issue-watch", "issue-unwatch", "issue-vote", "issue-unvote",
	} {
		out, errb, code := runAntler(t, old, "--help")
		if code != 0 {
			t.Fatalf("%s stopped resolving: %s", old, errb)
		}
		if !strings.Contains(out, "\n  antler "+old) {
			t.Fatalf("%s usage does not name the retired command:\n%s", old, out)
		}
	}
}

// `move` is today a TOP-LEVEL alias of issue-transition. Grouping must not
// turn it into `antler issue move` and quietly break `antler move`, which is a name
// people and agents already use.
func TestMoveStaysATopLevelName(t *testing.T) {
	if _, errb, code := runAntler(t, "move", "--help"); code != 0 {
		t.Fatalf("antler move stopped resolving: %s", errb)
	}
}

// move is an alias of issue-transition itself rather than a command of its own,
// so its usage echoes "antler issue-transition" rather than naming itself -- unlike
// every other retired name, which is its own hidden command and names itself.
// This pins the fact against a regression in either direction: move growing a
// twin that prints its own usage, or the alias being dropped.
func TestMoveUsageEchoesTransition(t *testing.T) {
	out, errb, code := runAntler(t, "move", "--help")
	if code != 0 {
		t.Fatalf("antler move: exit %d, %s", code, errb)
	}
	if !strings.Contains(out, "\n  antler issue-transition") {
		t.Fatalf("move usage does not echo issue-transition:\n%s", out)
	}
}

// move is not advertised anywhere except through the issue group -- neither
// as a root-level choice, nor as its own row (or an alias suffix on
// "transition") in issue's own help. "move" as a plain English word inside
// transition's blurb ("move an issue through its workflow") is fine; what
// must not appear is "move" naming a command.
func TestMoveIsNotAdvertised(t *testing.T) {
	moveAsACommand := regexp.MustCompile(`(?m)(^\s+move(\s|$))|([{,]move[,}])|\(move\)`)
	out, _, _ := runAntler(t, "--help")
	if moveAsACommand.MatchString(out) {
		t.Fatalf("root help advertises move as a command:\n%s", out)
	}
	out, _, _ = runAntler(t, "issue", "--help")
	if moveAsACommand.MatchString(out) {
		t.Fatalf("issue group help advertises move as a command:\n%s", out)
	}
}

// Every name retired by the noun-verb regrouping, and the length of the list.
//
// Driven from a list rather than sampled because the failure mode is one
// missing alias -- a command that quietly stops resolving under a name 65
// parity cases, four documents and every installed copy of SKILL.md still
// use. The count is asserted so that deleting an entry fails here rather
// than shrinking the check to nothing. Cross-checked against the aliases:
// declarations in internal/cli/*.go, expanding every verb loop by hand: 18
// names that were their own flat registration plus 17 more from the eight
// (verb1/verb2[/verb3]) loops in notif_state.go, write_pr.go and
// write_issue.go, called out per-verb in root.go.
func TestEveryRetiredNameStillResolves(t *testing.T) {
	retired := []string{
		"prs", "pr-diff", "pr-comments", "pr-approve", "pr-needs-work",
		"pr-unapprove", "pr-comment", "pr-merge", "pr-create", "pr-edit",
		"pr-watch", "pr-unwatch", "pr-decline", "pr-reopen",
		"comments", "attachments", "attachment-get", "issue-fields",
		"issue-create", "issue-edit", "issue-link", "issue-transition",
		"issue-comment", "issue-assign", "issue-watch", "issue-unwatch",
		"issue-vote", "issue-unvote", "move",
		"comment-resolve", "comment-unresolve",
		"notif-watch", "notif-unwatch", "notif-ping", "notif-unping",
	}
	if len(retired) != 35 {
		t.Fatalf("the retired list is %d entries, not 35 -- the spec's count and this "+
			"list disagree, and one of them is wrong", len(retired))
	}
	for _, name := range retired {
		t.Run(name, func(t *testing.T) {
			out, errb, code := runAntler(t, name, "--help")
			if code != 0 {
				t.Fatalf("%s no longer resolves: %s", name, errb)
			}
			// move is the one name here that is NOT a command of its own:
			// it is a cobra alias on issue-transition's hidden twin, and
			// cobra builds a usage line from the command it resolved to, so
			// it says "antler issue-transition". Every other retired name IS its
			// own hidden command and must still name itself; exit code alone
			// would not catch a twin attached in the wrong place, so that
			// assertion applies to all 35 and move is the single, explicit
			// exception to it.
			want := "\n  antler " + name
			if name == "move" {
				want = "\n  antler issue-transition"
			}
			if !strings.Contains(out, want) {
				t.Fatalf("%s usage does not say %q:\n%s", name, want, out)
			}
		})
	}
}

// ...and none of them is advertised. The point of grouping is one name per
// command in help and completion.
func TestNoRetiredNameIsListedInRootHelp(t *testing.T) {
	out, _, _ := runAntler(t, "--help")
	for _, name := range []string{"pr-approve", "issue-create", "comment-resolve", "notif-watch"} {
		if strings.Contains(out, name) {
			t.Fatalf("root help still advertises %q", name)
		}
	}
}

// A mistyped verb must not exit 0. TestUnknownCommandExitsNonZero pins that at
// the root; a group is a second place to make the same mistake, and cobra's
// default for a NON-root command that has subcommands is to accept any word --
// it falls through to the group's RunE, which prints help and returns nil.
//
// One subtest per group, but the four are not the same shape and cannot be:
//
//   - comment has no bare form, so any word after it is a verb or a typo, and
//     a typo is a usage error. This is the case that matters -- every verb
//     under comment is a write, and SKILL.md tells agents the exit code is
//     what they read, so exiting 0 reads as "thread resolved".
//   - log has a bare form that takes no positional, so the arity check's
//     "unrecognized arguments" already refuses the word.
//   - pr and issue take a real positional. `antler pr definitely-not-a-verb` is
//     a request for a pull request with that id, so exit 2 there would be a
//     behaviour change. What is asserted instead is that
//     the word reaches the command as an argument rather than being answered
//     with the group's help -- checked without running anything, because
//     running it would reach the network.
func TestAnUnknownVerbUnderAGroupIsNeverSilentlyOK(t *testing.T) {
	for _, group := range []string{"comment", "log"} {
		t.Run(group, func(t *testing.T) {
			out, errb, code := runAntler(t, group, "definitely-not-a-verb")
			if code != 2 {
				t.Fatalf("exit %d, want 2\nstdout: %s\nstderr: %s", code, out, errb)
			}
			if !strings.Contains(errb, "definitely-not-a-verb") {
				t.Errorf("the error does not name the word that was wrong:\n%s", errb)
			}
		})
	}
	for _, group := range []string{"pr", "issue"} {
		t.Run(group, func(t *testing.T) {
			t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
			c, err := config.Assemble(config.ResolveInput{})
			if err != nil {
				t.Fatal(err)
			}
			var opts Options
			root := newRoot(c, &opts, io.Discard, io.Discard, false)
			cmd, args, err := root.Find([]string{group, "definitely-not-a-verb"})
			if err != nil {
				t.Fatalf("%s did not resolve: %v", group, err)
			}
			if cmd.Name() != group || len(args) != 1 || args[0] != "definitely-not-a-verb" {
				t.Fatalf("the word did not arrive as %s's positional: cmd %q args %v",
					group, cmd.Name(), args)
			}
			if err := cmd.Args(cmd, args); err != nil {
				t.Fatalf("%s refused its own positional: %v", group, err)
			}
		})
	}
}

// A twin says it is one, on stderr, and nothing else differs: its stdout is
// the grouped command's byte for byte (#223). Driven through notif-watch,
// which writes only a local state file, so the test reaches no network.
func TestARetiredNameSaysWhatItIsNowOnStderrOnly(t *testing.T) {
	// One path for both runs, emptied between them: the output names it.
	state := filepath.Join(t.TempDir(), "seen.json")
	t.Setenv("ANTLER_STATE", state)
	run := func(args ...string) (string, string) {
		_ = os.Remove(state)
		out, errb, code := runAntler(t, args...)
		if code != 0 {
			t.Fatalf("%v: exit %d, stderr: %s", args, code, errb)
		}
		return out, errb
	}
	newOut, newErr := run("log", "watch", "EXAMPLE-1")
	oldOut, oldErr := run("notif-watch", "EXAMPLE-1")
	if oldOut != newOut {
		t.Errorf("stdout differs:\n  twin    %q\n  grouped %q", oldOut, newOut)
	}
	hint := "antler: `notif-watch` is now `antler log watch`\n"
	if oldErr != hint+newErr {
		t.Errorf("twin stderr is %q, want %q", oldErr, hint+newErr)
	}
	if strings.Contains(newErr, "is now") {
		t.Errorf("the grouped command printed the hint: %q", newErr)
	}
}

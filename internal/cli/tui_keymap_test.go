package cli

import (
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// TestEveryWriteHintNamesACommandTheBinaryHas is the Go form of
// tests/test_keymap.py's check, and it asks the BINARY rather than a list.
//
// A write hint is what an unwired key hands the user to run themselves, so a
// template naming a command that does not exist is the feature breaking
// rather than a cosmetic slip: the user copies it, runs it, and gets a usage
// error from a tool that just told them what to type.
//
// It lives in internal/cli, not internal/tui, because newRoot is unexported
// here and internal/cli imports internal/tui -- importing back would be a
// cycle. Reading the table from the package that owns the command tree is the
// direction that works, and duplicating the tree into internal/tui is the
// failure the whole port exists to avoid.
//
// It asserts the GROUPED spelling by construction: root.Find walks the real
// tree, and `antler pr-approve` would resolve too (the retired flat names are
// hidden top-level twins), so this passing does not by itself prove the hints
// were modernised. internal/tui's TestTheHintsTeachTheGroupedNames pins that
// half.
func TestEveryWriteHintNamesACommandTheBinaryHas(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	c, err := config.Assemble(config.ResolveInput{})
	if err != nil {
		t.Fatal(err)
	}
	var opts Options
	root := newRoot(c, &opts, io.Discard, io.Discard, false)

	templates := tui.ActionTemplates()
	if len(templates) == 0 {
		t.Fatal("the TUI reports no write hints at all")
	}
	for keystroke, tpl := range templates {
		words := commandWordsOf(tpl)
		if len(words) == 0 {
			t.Errorf("key %q has a template that names no command: %q", keystroke, tpl)
			continue
		}
		cmd, _, err := root.Find(words)
		if err != nil {
			t.Errorf("key %q: %q names no command antler has (%v)", keystroke, tpl, err)
			continue
		}
		// Find returns the deepest command it could resolve, so a typo in the
		// verb resolves to the GROUP and reports no error. Comparing the name
		// is what catches that -- without it `antler pr aprove` would pass.
		if cmd.Name() != words[len(words)-1] {
			t.Errorf("key %q: %q resolved only as far as %q; the verb %q does not exist",
				keystroke, tpl, cmd.Name(), words[len(words)-1])
		}
	}
}

// commandWordsOf takes the command words out of a hint template: everything
// after "antler" and before the first placeholder, flag or quoted argument.
//
//	"antler pr comment {id} --repo {repo} -m \"...\"" -> ["pr", "comment"]
func commandWordsOf(tpl string) []string {
	fields := strings.Fields(tpl)
	if len(fields) == 0 || fields[0] != "antler" {
		return nil
	}
	var out []string
	for _, f := range fields[1:] {
		if strings.HasPrefix(f, "{") || strings.HasPrefix(f, "-") || strings.HasPrefix(f, `"`) {
			break
		}
		out = append(out, f)
	}
	return out
}

// TestTheTUIsPRStateCycleNamesOnlyRealStates reads the TUI's cycle from the
// side of the import that works, the same way the test above reads its write
// hints.
//
// `s` steps a pull-request list through these names and hands each one to
// forge.PRFilter, where the adapter maps it. A name no adapter recognises is
// not an error: internal/bitbucket.LookupState answers "not found" and the
// list quietly shows whatever the fallback fetched, so the user gets a screen
// titled "draffts" holding open pull requests. The cycle is written out in
// internal/tui because the aliases have to be left out of it by hand -- that
// is a presentation decision -- and this is what stops the two drifting.
func TestTheTUIsPRStateCycleNamesOnlyRealStates(t *testing.T) {
	cycle := tui.PRStateCycle()
	if len(cycle) == 0 {
		t.Fatal("the TUI reports no pull-request states at all")
	}
	for _, name := range cycle {
		if _, ok := bitbucket.LookupState(name); !ok {
			t.Errorf("the TUI cycles to state %q, which is not one antler accepts: %s",
				name, strings.Join(bitbucket.StateNames(), ", "))
		}
	}
}

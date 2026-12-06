package cli

import (
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

type classified struct {
	Version int      `json:"version"`
	Path    []string `json:"path"`
	Scope   string   `json:"scope"`
	DryRun  bool     `json:"dryRun"`
	Help    bool     `json:"help"`
	For     bool     `json:"for"`
	// A pointer, so a binary that does not report it fails the test rather
	// than reading as "parsed cleanly".
	ParseError *string `json:"parseError"`

	// Pointers where a missing field must fail the test, not read as false.
	EffectiveScope *string   `json:"effectiveScope"`
	MutatingFlag   *bool     `json:"mutatingFlag"`
	HasDryRun      *bool     `json:"hasDryRun"`
	HasYes         *bool     `json:"hasYes"`
	UnknownFlag    *bool     `json:"unknownFlag"`
	InputFiles     *[]string `json:"inputFiles"`
	Short          *string   `json:"short"`
}

func classify(t *testing.T, argv ...string) (classified, string) {
	t.Helper()
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", t.TempDir())
	t.Setenv("ANTLER_CONFIG", t.TempDir()+"/absent.json")
	out, errb, code := runAntler(t, append([]string{classifyName, "--"}, argv...)...)
	if code != 0 {
		t.Fatalf("classify %v: exit %d, stderr %s", argv, code, errb)
	}
	var got classified
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("classify %v: not JSON: %v\n%s", argv, err, out)
	}
	return got, out
}

// The mod queues on `scope`, so every spelling the write set names has to
// classify as the write set says.
func TestClassifyAgreesWithTheWriteSet(t *testing.T) {
	doc := collectWriteCommands(config.Builtin())
	if len(doc.Commands) == 0 {
		t.Fatal("empty write set")
	}
	for _, e := range doc.Commands {
		spellings := [][]string{e.Path}
		spellings = append(spellings, e.AliasPaths...)
		for _, a := range e.Aliases {
			spellings = append(spellings, []string{a})
		}
		for _, sp := range spellings {
			got, _ := classify(t, append(append([]string{}, sp...), "X-1")...)
			if got.Scope != e.Scope {
				t.Errorf("%v: scope %q, want %q", sp, got.Scope, e.Scope)
			}
			if strings.Join(got.Path, " ") != strings.Join(e.Path, " ") {
				t.Errorf("%v: path %v, want %v", sp, got.Path, e.Path)
			}
		}
	}
}

func TestClassifyReadsFlagsAsPflagDoes(t *testing.T) {
	cases := []struct {
		argv         []string
		dryRun, for_ bool
	}{
		{[]string{"pr", "comment", "1", "-m", "x", "--dry-run"}, true, false},
		{[]string{"pr", "comment", "1", "-m", "x", "--dry-run=false"}, false, false},
		{[]string{"pr", "comment", "1", "-m", "--dry-run"}, false, false},
		{[]string{"pr", "comment", "1", "--", "--dry-run"}, false, false},
		{[]string{"pr", "comment", "1", "--for", "x"}, false, true},
		{[]string{"pr", "comment", "1", "--for=x"}, false, true},
		{[]string{"--for", "x", "pr", "comment", "1"}, false, true},
		{[]string{"pr", "comment", "1", "-m", "--for"}, false, false},
		{[]string{"pr", "comment", "1", "--", "--for", "x"}, false, false},
	}
	for _, c := range cases {
		got, out := classify(t, c.argv...)
		if got.Scope != "shared" || strings.Join(got.Path, " ") != "pr comment" {
			t.Errorf("%v: %s", c.argv, out)
		}
		if got.DryRun != c.dryRun || got.For != c.for_ {
			t.Errorf("%v: dryRun=%v for=%v, want %v %v", c.argv, got.DryRun, got.For, c.dryRun, c.for_)
		}
	}
}

// A preview is `<argv> --dry-run`. When the agent's last token is a flag that
// wants a value, pflag hands it `--dry-run`, and the "preview" is a real write;
// the mod runs one only when this says dryRun with no parse error.
func TestClassifyReportsAParseError(t *testing.T) {
	got, out := classify(t, "pr", "comment", "42", "--yes", "-m")
	if got.ParseError == nil || *got.ParseError == "" {
		t.Fatalf("a flag missing its value: no parseError\n%s", out)
	}
	got, out = classify(t, "pr", "comment", "42", "--yes", "-m", "--dry-run")
	if got.DryRun || got.ParseError == nil {
		t.Fatalf("`-m --dry-run` read as a dry run, or no parseError field\n%s", out)
	}
	for _, argv := range [][]string{
		{"pr", "comment", "42", "-m", "x", "--dry-run"},
		{"pr", "comment", "42", "--unknown-flag", "-m", "x"},
		{"mine"},
	} {
		got, out := classify(t, argv...)
		if got.ParseError == nil || *got.ParseError != "" {
			t.Errorf("%v: want parseError \"\"\n%s", argv, out)
		}
	}
	if got, _ := classify(t, "pr", "comment", "42", "-m", "x", "--dry-run"); !got.DryRun {
		t.Error("clean dry run not read as one")
	}
}

func TestClassifyReadsHelp(t *testing.T) {
	for _, argv := range [][]string{{"pr", "merge", "--help"}, {"pr", "merge", "1", "-h"}, {"help", "pr", "merge"}} {
		if got, _ := classify(t, argv...); !got.Help {
			t.Errorf("%v: help false", argv)
		}
	}
	if got, _ := classify(t, "pr", "merge", "1"); got.Help {
		t.Error("help true without a help flag")
	}
}

func TestClassifyCallsAReadNothing(t *testing.T) {
	for _, argv := range [][]string{{"mine"}, {"issue", "PROJ-1"}, {"pr"}} {
		got, out := classify(t, argv...)
		if got.Scope != "" || got.Path == nil {
			t.Errorf("%v: %s", argv, out)
		}
	}
}

func TestClassifyAnUnknownCommandIsNullAndExitsZero(t *testing.T) {
	got, out := classify(t, "frobnicate", "1")
	if got.Path != nil || got.Scope != "" || !strings.Contains(out, `"path": null`) {
		t.Fatalf("%s", out)
	}
	if got.Version != 1 {
		t.Fatalf("version %d", got.Version)
	}
}

func TestTheClassifyCommandIsHidden(t *testing.T) {
	out, _, _ := runAntler(t, "--help")
	if strings.Contains(out, classifyName) {
		t.Fatalf("root help lists %s", classifyName)
	}
}

func TestClassifyEffectiveScope(t *testing.T) {
	cases := []struct {
		argv       []string
		scope      string
		effective  string
		mutating   bool
		hasYes     bool
		hasDryRun  bool
		inputFiles []string
	}{
		{argv: []string{"log", "--seen"}, scope: "", effective: "local", mutating: true},
		{argv: []string{"log", "--seen=false"}, scope: "", effective: ""},
		{argv: []string{"log"}, scope: "", effective: ""},
		{argv: []string{"context", "--init"}, scope: "", effective: "config", mutating: true},
		{argv: []string{"context", "--init", "--tracked"}, scope: "", effective: "config", mutating: true},
		{argv: []string{"config", "--init", "--force"}, scope: "", effective: "config", mutating: true},
		{argv: []string{"fields", "export"}, scope: "local", effective: ""},
		{argv: []string{"fields", "export", "-o", "x.json"}, scope: "local", effective: "local"},
		{argv: []string{"fields", "export", "--output=x.json"}, scope: "local", effective: "local"},
		{argv: []string{"skill", "emit", "--org", "a"}, scope: "local", effective: ""},
		{argv: []string{"skill", "emit", "--org", "a", "-o", "S.md"}, scope: "local", effective: "local"},
		{argv: []string{"log", "watch", "K"}, scope: "local", effective: "local"},
		{argv: []string{"pack", "add", "x.zip"}, scope: "config", effective: "config", hasYes: true, hasDryRun: true, inputFiles: []string{"x.zip"}},
		{argv: []string{"pack", "add", "https://example.invalid/p.git"}, scope: "config", effective: "config", hasYes: true, hasDryRun: true},
		{argv: []string{"pack", "add", "https://example.invalid/p.zip"}, scope: "config", effective: "config", hasYes: true, hasDryRun: true},
		{argv: []string{"issue", "attach", "K", "a.png", "b.log"}, scope: "shared", effective: "shared", hasYes: true, hasDryRun: true, inputFiles: []string{"a.png", "b.log"}},
		{argv: []string{"issue", "attach", "K", "--", "--odd.png"}, scope: "shared", effective: "shared", hasYes: true, hasDryRun: true, inputFiles: []string{"--odd.png"}},
		{argv: []string{"fields", "import", "f.json"}, scope: "config", effective: "config", inputFiles: []string{"f.json"}},
		{argv: []string{"profile", "import", "p1.json", "p2.json"}, scope: "config", effective: "config", inputFiles: []string{"p1.json", "p2.json"}},
		{argv: []string{"issue", "K"}, scope: "", effective: ""},
		// No registration, so no flag changes how far it writes.
		{argv: []string{"__snapshot", "--dir", "x", "--", "f.json"}, scope: "config", effective: "config"},
	}
	for _, c := range cases {
		got, out := classify(t, c.argv...)
		if got.EffectiveScope == nil || got.MutatingFlag == nil || got.HasYes == nil ||
			got.HasDryRun == nil || got.InputFiles == nil || got.Short == nil {
			t.Fatalf("%v: a new field is missing\n%s", c.argv, out)
		}
		if got.Scope != c.scope || *got.EffectiveScope != c.effective || *got.MutatingFlag != c.mutating {
			t.Errorf("%v: scope %q effective %q mutatingFlag %v, want %q %q %v",
				c.argv, got.Scope, *got.EffectiveScope, *got.MutatingFlag, c.scope, c.effective, c.mutating)
		}
		// hasYes and hasDryRun are only asserted for the commands that name
		// them: the default false is what every other row must report.
		if *got.HasYes != c.hasYes || *got.HasDryRun != c.hasDryRun {
			t.Errorf("%v: hasYes %v hasDryRun %v, want %v %v", c.argv, *got.HasYes, *got.HasDryRun, c.hasYes, c.hasDryRun)
		}
		want := c.inputFiles
		if want == nil {
			want = []string{}
		}
		if strings.Join(*got.InputFiles, "\x00") != strings.Join(want, "\x00") || len(*got.InputFiles) != len(want) {
			t.Errorf("%v: inputFiles %q, want %q", c.argv, *got.InputFiles, want)
		}
		if !strings.Contains(out, `"inputFiles": [`) {
			t.Errorf("%v: inputFiles not an array: %s", c.argv, out)
		}
	}
}

// A write command whose arguments can make it a read -- `issue transition K`
// lists the moves, `issue link --types` lists the link types -- must classify
// that form as a read, or the queue holds a listing for a person to approve.
// The write form of the same command must still classify as shared.
func TestClassifyAWriteCommandsReadFormIsARead(t *testing.T) {
	cases := []struct {
		argv      []string
		effective string
	}{
		{[]string{"issue", "transition", "K"}, ""},
		{[]string{"issue", "transition", "K", "--json"}, ""},
		{[]string{"issue", "transition", "K", "-c", "why"}, ""},
		{[]string{"--for", "x", "issue", "transition", "K"}, ""},
		{[]string{"move", "K"}, ""},
		{[]string{"issue-transition", "K"}, ""},
		{[]string{"issue", "transition", "K", "Done"}, "shared"},
		{[]string{"issue", "transition", "K", "-c", "why", "Done"}, "shared"},
		{[]string{"issue", "transition", "K", "--", "Done"}, "shared"},
		{[]string{"move", "K", "Done"}, "shared"},
		{[]string{"issue", "link", "--types"}, ""},
		{[]string{"issue", "link", "A", "B", "--types"}, ""},
		{[]string{"issue-link", "--types"}, ""},
		{[]string{"issue", "link", "A", "B"}, "shared"},
		{[]string{"issue", "link", "A", "B", "--types=false"}, "shared"},
		{[]string{"issue", "link", "A", "--remove", "B"}, "shared"},
	}
	for _, c := range cases {
		got, out := classify(t, c.argv...)
		if got.EffectiveScope == nil {
			t.Fatalf("%v: no effectiveScope\n%s", c.argv, out)
		}
		if *got.EffectiveScope != c.effective {
			t.Errorf("%v: effectiveScope %q, want %q", c.argv, *got.EffectiveScope, c.effective)
		}
		// The write set's own scope is unchanged: it names the command.
		if got.Scope != "shared" {
			t.Errorf("%v: scope %q, want shared", c.argv, got.Scope)
		}
	}
}

func TestClassifyShortIsTheCommandsOneLine(t *testing.T) {
	got, _ := classify(t, "pr", "merge", "1")
	if got.Short == nil || *got.Short == "" {
		t.Fatalf("short %v", got.Short)
	}
	got, _ = classify(t, "frobnicate")
	if got.Short == nil || *got.Short != "" {
		t.Errorf("an unresolved command: short %v, want \"\"", got.Short)
	}
}

// An unknown flag is tolerated by the whitelisted parse (the real command
// refuses it and sends nothing), so a consumer that previews with --yes cannot
// tell "this command has no --yes" from a clean parse by parseError. The strict
// re-parse says so.
func TestClassifyReportsAnUnknownFlag(t *testing.T) {
	cases := []struct {
		argv []string
		want bool
	}{
		{[]string{"log", "watch", "K", "--yes"}, true},
		{[]string{"log", "watch", "K", "-z"}, true},
		{[]string{"pack", "add", "x.zip", "--yes"}, false},
		{[]string{"pr", "comment", "1", "-m", "--yes"}, false},
		{[]string{"pr", "comment", "1", "--", "--yes"}, false},
		{[]string{"pr", "comment", "1", "-m"}, false},
	}
	for _, c := range cases {
		got, out := classify(t, c.argv...)
		if got.UnknownFlag == nil || *got.UnknownFlag != c.want {
			t.Errorf("%v: unknownFlag %v (nil: missing), want %v\n%s", c.argv, got.UnknownFlag != nil && *got.UnknownFlag, c.want, out)
		}
	}
	// The whitelisted parse's own answer is unchanged by it.
	if got, _ := classify(t, "log", "watch", "K", "--yes"); got.ParseError == nil || *got.ParseError != "" {
		t.Errorf("an unknown flag became a parseError: %v", got.ParseError)
	}
}

// hasYes and hasDryRun are what a queue appends to preview and to send, so they
// must be what the built command really has -- read off the tree, not a table.
func TestClassifyCapabilityMatchesTheTree(t *testing.T) {
	c := config.Builtin()
	root := newRoot(c, &Options{}, io.Discard, io.Discard, false)
	for _, e := range collectWriteCommands(c).Commands {
		cmd, _, err := root.Find(e.Path)
		if err != nil || cmd == nil || cmd == root {
			t.Fatalf("%v: not in the tree: %v", e.Path, err)
		}
		got, out := classify(t, append(append([]string{}, e.Path...), "X-1")...)
		if got.HasYes == nil || got.HasDryRun == nil {
			t.Fatalf("%v: fields missing\n%s", e.Path, out)
		}
		if want := cmd.Flags().Lookup("yes") != nil; *got.HasYes != want {
			t.Errorf("%v: hasYes %v, tree says %v", e.Path, *got.HasYes, want)
		}
		if want := cmd.Flags().Lookup("dry-run") != nil; *got.HasDryRun != want {
			t.Errorf("%v: hasDryRun %v, tree says %v", e.Path, *got.HasDryRun, want)
		}
	}
}

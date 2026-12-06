package cli

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// helpUnderTheFixture pins the environment TestEveryHelpMatchesItsGolden runs
// in, so these read the same help the goldens hold.
func helpUnderTheFixture(t *testing.T) {
	t.Helper()
	t.Setenv("COLUMNS", "80")
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", fixtureProfileDir(t, "example.json"))
	t.Setenv("ANTLER_PROJECT", "example-project")
}

// F1: the root help said whatever the active profile's description said --
// nothing at all with no profile -- and never what antler is.
func TestTheRootHelpSaysWhatAntlerIs(t *testing.T) {
	helpUnderTheFixture(t)
	out, _, code := runAntler(t, "--help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	want := "Your tickets, pull requests and wiki pages, from the terminal.\n\n" +
		"Acting for: example -- see antler context\n\nUsage:"
	if !strings.HasPrefix(out, want) {
		t.Errorf("root help opens:\n%s\nwant it to open:\n%s", out[:min(len(out), 200)], want)
	}
	if strings.Contains(out, "Example placeholder profile.") {
		t.Error("the root help still carries the profile's description")
	}
}

func TestTheRootHelpWithNoProfileStillSaysWhatAntlerIs(t *testing.T) {
	noProfilesHere(t)
	out, _, code := runAntler(t, "--help")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !strings.HasPrefix(out, "Your tickets, pull requests and wiki pages, from the terminal.\n\nUsage:") {
		t.Errorf("root help with no profile opens:\n%s", out[:min(len(out), 200)])
	}
}

// F3: one ungrouped list of 29 commands. Every command a person can run is
// in exactly one group, and the groups are listed in rootGroups' order.
func TestTheRootHelpListsEveryCommandInOneGroup(t *testing.T) {
	helpUnderTheFixture(t)
	out, _, _ := runAntler(t, "--help")
	var titles []string
	for _, g := range rootGroups {
		titles = append(titles, g.title+":")
	}
	at := 0
	for _, title := range titles {
		i := strings.Index(out[at:], "\n"+title+"\n")
		if i < 0 {
			t.Fatalf("no %q heading after offset %d in:\n%s", title, at, out)
		}
		at += i + 1
	}
	if strings.Contains(out, "Available Commands:") {
		t.Error("an ungrouped Available Commands block is still printed")
	}
	root := newRoot(config.Builtin(), &Options{}, nil, nil, false)
	listed := map[string]int{}
	for _, g := range rootGroups {
		for _, name := range g.commands {
			listed[name]++
		}
	}
	for _, c := range root.Commands() {
		if !c.IsAvailableCommand() {
			continue
		}
		if listed[c.Name()] != 1 {
			t.Errorf("%s is in %d root help groups, want 1", c.Name(), listed[c.Name()])
		}
		if c.GroupID == "" {
			t.Errorf("%s has no group, so the root help leaves it out", c.Name())
		}
	}
}

// F3: an argparse leftover, and six listings whose -n said nothing.
func TestEveryLimitAndTheVersionFlagSayWhatTheyDo(t *testing.T) {
	helpUnderTheFixture(t)
	out, _, _ := runAntler(t, "--help")
	if !strings.Contains(out, "--version         print the version\n") {
		t.Errorf("--version help:\n%s", out)
	}
	for _, r := range registry(config.Builtin()) {
		for _, f := range r.spec.allFlags() {
			if f.Long == "--limit" && !strings.HasPrefix(f.Help, "at most N ") {
				t.Errorf("%s %s: --limit says %q, want \"at most N <things>\"", r.group, r.spec.Name, f.Help)
			}
		}
	}
}

// F2: a one-line description names a product only where the command is that
// product's alone. These are the ones that are; every other description says
// what the command does whichever host fills the role.
var hostSpecificCommands = map[string]bool{
	"board":                true, // Jira boards
	"cql":                  true, // Confluence's query language
	"issue fields":         true, // Jira's create screens
	"issue link":           true, // typed links: Jira's
	"issue vote":           true,
	"issue unvote":         true,
	"issue attachments":    true, // GitHub issues have none; GitLab's are project uploads
	"issue attachment-get": true,
	"issue attach":         true, // "not GitHub"
	"issue query":          true, // names each tracker's language
	"page attachments":     true, // Confluence's alone
	"page attachment-get":  true,
	"users":                true, // the Bitbucket user directory
	"setup":                true, // names the products it connects
	"setup add":            true,
	"issue watch":          true, // "not GitHub"
	"issue unwatch":        true,
}

func TestADescriptionNamesAProductOnlyWhereTheCommandIsThatProducts(t *testing.T) {
	product := regexp.MustCompile(`(?i)\b(jira|bitbucket|confluence|github|gitlab|jenkins|pats?)\b`)
	for _, r := range registry(config.Builtin()) {
		name := strings.TrimSpace(r.group + " " + r.spec.Name)
		if product.MatchString(r.help) && !hostSpecificCommands[name] {
			t.Errorf("%s: %q names a product, and the command is not that product's alone", name, r.help)
		}
	}
}

// F4: --json-raw is the server's own JSON and --max-chars cuts a body. A
// command with neither reads no server document and prints no body, so its
// help leaves both out and it refuses them by name rather than ignoring them.
func TestServerFlagsAreLeftOutWhereTheyMeanNothing(t *testing.T) {
	helpUnderTheFixture(t)
	for _, args := range [][]string{
		{"context"}, {"config"}, {"config", "get"}, {"auth"}, {"auth", "list"}, {"profile"},
		{"profile", "import"}, {"pack", "list"}, {"setup"}, {"setup", "add"}, {"completion"},
		{"skill", "emit"}, {"mcp"},
	} {
		out, _, code := runAntler(t, append(args, "--help")...)
		if code != 0 {
			t.Fatalf("%v --help exit %d", args, code)
		}
		if strings.Contains(out, "--json-raw") || strings.Contains(out, "--max-chars") {
			t.Errorf("%v --help still offers a server flag:\n%s", args, out)
		}
		if !strings.Contains(out, "--json ") {
			t.Errorf("%v --help lost --json:\n%s", args, out)
		}
	}
	for _, args := range [][]string{{"issue"}, {"pr", "list"}, {"page"}} {
		out, _, _ := runAntler(t, append(args, "--help")...)
		if !strings.Contains(out, "--json-raw") || !strings.Contains(out, "--max-chars") {
			t.Errorf("%v --help lost a server flag it takes:\n%s", args, out)
		}
	}
}

func TestServerFlagsAreRefusedByNameWhereTheyMeanNothing(t *testing.T) {
	helpUnderTheFixture(t)
	for _, tc := range []struct {
		args []string
		flag string
	}{
		{[]string{"context", "--json-raw"}, "--json-raw"},
		{[]string{"--json-raw", "context"}, "--json-raw"},
		{[]string{"profile", "list", "--json-raw"}, "--json-raw"},
	} {
		_, errb, code := runAntler(t, tc.args...)
		if code != 2 {
			t.Errorf("%v: exit %d, want 2 (%s)", tc.args, code, errb)
		}
		last := errb[strings.LastIndex(strings.TrimRight(errb, "\n"), "\n")+1:]
		if !strings.Contains(last, ": error: argument "+tc.flag+":") {
			t.Errorf("%v: the refusal does not name %s: %q", tc.args, tc.flag, last)
		}
	}
}

// M9: --max-chars is kept valid everywhere so `alias antler='antler
// --max-chars 0'` keeps working, which is the reason it stays a root flag at
// all; refusing it on the Local commands broke that alias on nine of them. It
// is accepted there and still left out of their help.
func TestMaxCharsIsAcceptedWhereItMeansNothing(t *testing.T) {
	helpUnderTheFixture(t)
	for _, args := range [][]string{
		{"config", "--max-chars", "10"},
		{"--max-chars", "0", "auth", "list"},
		{"--max-chars", "0", "context", "--list"},
		{"--max-chars", "0", "profile", "list"},
	} {
		out, errb, code := runAntler(t, args...)
		if code != 0 {
			t.Errorf("%v: exit %d\n%s%s", args, code, out, errb)
		}
	}
}

// A single issue's raw read is the fields `issue` asks Jira for plus each
// --field, so a custom field not named is absent from it -- which a reader
// took for "not set", told by the help and the tool that raw output carries
// "fields the model leaves out". `issue`'s --json-raw help and its tool's
// json_raw say which fields it carries and how to bring one; a command
// without the caveat keeps the root's own line.
func TestARawIssueReadSaysWhichFieldsItCarries(t *testing.T) {
	helpUnderTheFixture(t)
	const caveat = "a custom field not named is absent, not unset"
	out, _, _ := runAntler(t, "issue", "--help")
	flat := strings.Join(strings.Fields(out), " ")
	for _, want := range []string{caveat, "--field <name or id>", "--all-fields --json-raw"} {
		if !strings.Contains(flat, want) {
			t.Errorf("issue --help lacks %q:\n%s", want, out)
		}
	}
	if out, _, _ := runAntler(t, "pr", "--help"); strings.Contains(strings.Join(strings.Fields(out), " "), caveat) {
		t.Errorf("pr --help carries the issue caveat:\n%s", out)
	}

	describe := map[string]string{}
	for _, tool := range mcpTools(config.Builtin()) {
		p := tool.InputSchema["properties"].(map[string]any)
		if raw, ok := p["json_raw"].(map[string]any); ok {
			describe[tool.Name], _ = raw["description"].(string)
		}
	}
	if d := describe["antler_issue"]; !strings.Contains(d, caveat) || !strings.Contains(d, "--field") {
		t.Errorf("antler_issue json_raw = %q", d)
	}
	for name, d := range describe {
		if strings.Contains(d, "fields the model leaves out.") {
			t.Errorf("%s json_raw still promises every field the model leaves out: %q", name, d)
		}
	}
}

// The MCP tool for such a command offers neither parameter, so a caller is
// refused by name there too rather than by the command line underneath.
func TestAToolForALocalCommandOffersNoServerParameters(t *testing.T) {
	tools := map[string]map[string]any{}
	for _, tool := range mcpTools(config.Builtin()) {
		tools[tool.Name] = tool.InputSchema["properties"].(map[string]any)
	}
	for _, name := range []string{"antler_context", "antler_config", "antler_auth_list", "antler_profile_list"} {
		p, ok := tools[name]
		if !ok {
			t.Fatalf("no tool %s", name)
		}
		if _, ok := p["json_raw"]; ok {
			t.Errorf("%s offers json_raw", name)
		}
		if _, ok := p["max_chars"]; ok {
			t.Errorf("%s offers max_chars", name)
		}
	}
	if _, err := mcpArgv("antler_context", map[string]any{"max_chars": float64(5)}); err == nil ||
		!strings.Contains(err.Error(), "max_chars") {
		t.Errorf("antler_context with max_chars: %v", err)
	}
	if _, ok := tools["antler_issue"]["json_raw"]; !ok {
		t.Error("antler_issue lost json_raw")
	}
}

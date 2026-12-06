package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// sectionsDocOrganisations are the organisation shapes docs/configuration.md
// says its copyable tui.sections block starts on: an Atlassian Data Center one
// (Jira, Bitbucket, Confluence) and a GitLab one, with one repository and with
// several. Each fills all three roles; the block itself needs only code and
// issues, since it states no wiki section (#163).
var sectionsDocOrganisations = map[string]string{
	"atlassian": `{
	  "schema": 2, "name": "sections-atlassian", "description": "placeholder",
	  "sources": {
	    "ex-jira": {"kind": "jira",       "host": "jira.example", "credentialKey": "ex-jira"},
	    "ex-code": {"kind": "bitbucket",  "host": "code.example", "credentialKey": "ex-code"},
	    "ex-wiki": {"kind": "confluence", "host": "wiki.example", "credentialKey": "ex-wiki"}
	  },
	  "organisations": {"sections-example": {
	    "roles": {"issues": "ex-jira", "code": "ex-code", "wiki": "ex-wiki"},
	    "defaults": {"jira": {"project": "EXAMPLE"},
	                 "bitbucket": {"project": "PROJ", "repos": ["repo-one"]},
	                 "confluence": {"space": "OPS"}}
	  }},
	  "projects": {"sections-atlassian": {"organisation": "sections-example", "roots": ["/nowhere/sections-atlassian"]}}
	}`,
	"gitlab, one repo": `{
	  "schema": 2, "name": "sections-gitlab-one", "description": "placeholder",
	  "sources": {"ex-gitlab": {"kind": "gitlab", "host": "gitlab.example", "credentialKey": "ex-gitlab"}},
	  "organisations": {"sections-example": {
	    "roles": {"issues": "ex-gitlab", "code": "ex-gitlab", "wiki": "ex-gitlab"},
	    "defaults": {"gitlab": {"repos": ["acme/widgets"]}}
	  }},
	  "projects": {"sections-gitlab-one": {"organisation": "sections-example", "roots": ["/nowhere/sections-gitlab-one"]}}
	}`,
	"gitlab, two repos": `{
	  "schema": 2, "name": "sections-gitlab-two", "description": "placeholder",
	  "sources": {"ex-gitlab": {"kind": "gitlab", "host": "gitlab.example", "credentialKey": "ex-gitlab"}},
	  "organisations": {"sections-example": {
	    "roles": {"issues": "ex-gitlab", "code": "ex-gitlab", "wiki": "ex-gitlab"},
	    "defaults": {"gitlab": {"repos": ["acme/widgets", "acme/gadgets"]}}
	  }},
	  "projects": {"sections-gitlab-two": {"organisation": "sections-example", "roots": ["/nowhere/sections-gitlab-two"]}}
	}`,
}

// copyableSectionsBlock is the first json block under the dashboard heading of
// docs/configuration.md -- the one the doc tells a person to copy.
func copyableSectionsBlock(t *testing.T) json.RawMessage {
	t.Helper()
	doc, err := os.ReadFile("../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "## The `antler tui` dashboard")
	if !ok {
		t.Fatal("docs/configuration.md has no dashboard heading; this test reads its copyable block from under it")
	}
	_, rest, ok = strings.Cut(rest, "```json\n")
	block, _, closed := strings.Cut(rest, "```")
	if !ok || !closed {
		t.Fatal("no json block under the dashboard heading of docs/configuration.md")
	}
	var file struct {
		TUI json.RawMessage `json:"tui"`
	}
	if err := json.Unmarshal([]byte(block), &file); err != nil || len(file.TUI) == 0 {
		t.Fatalf("the copyable block is not a config file with a tui key (err = %v):\n%s", err, block)
	}
	return file.TUI
}

// runTUIUnder runs runTUI's real load path -- real config assembly, the real
// adapters each contract builds, their real Capabilities -- against a profile
// and a user config carrying tuiBlock, with only the program itself stubbed.
// Nothing reaches a network: building an adapter and asking what it declares
// sends no request.
func runTUIUnder(t *testing.T, profile string, tuiBlock json.RawMessage) (bool, []string, error) {
	t.Helper()
	profiles := t.TempDir()
	if err := os.WriteFile(filepath.Join(profiles, "p.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	user := filepath.Join(t.TempDir(), "config.json")
	body := `{}`
	if tuiBlock != nil {
		body = `{"tui": ` + string(tuiBlock) + `}`
	}
	if err := os.WriteFile(user, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	t.Setenv("ANTLER_CONFIG", user)
	t.Setenv("ANTLER_PROJECT", "")
	cfg, err := config.Assemble(config.ResolveInput{For: "sections-example", SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Resolution == nil {
		t.Fatalf("the test organisation did not resolve: %v", cfg.ResolutionErr)
	}
	var ran bool
	var titles []string
	env := &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Stdin: strings.NewReader(""),
		Store: secret.Fake{"ex-jira": "NOTAREALTOKEN", "ex-code": "NOTAREALTOKEN",
			"ex-wiki": "NOTAREALTOKEN", "ex-gitlab": "NOTAREALTOKEN"},
		StdinIsTTY: true,
		tuiRun: func(o tui.Options) error {
			ran = true
			for _, s := range o.Sections {
				titles = append(titles, s.Title)
			}
			return nil
		},
	}
	err = runTUI(env, Spec{Name: "tui"}, flagLookup{}, nil)
	return ran, titles, err
}

// The copyable block in docs/configuration.md starts antler tui on every
// organisation shape the doc says it does, checked through runTUI rather than
// by reading. The doc's promise is that the block states no field a source has
// to declare, and that promise is broken by editing either side: a field
// gaining a capability (code.mine did, #149), or the block gaining a field.
func TestTheCopyableSectionsExampleStartsWhereTheDocSaysItDoes(t *testing.T) {
	block := copyableSectionsBlock(t)
	for name, profile := range sectionsDocOrganisations {
		t.Run(name, func(t *testing.T) {
			ran, titles, err := runTUIUnder(t, profile, block)
			if err != nil {
				t.Fatalf("the copyable tui.sections block in docs/configuration.md stops antler tui on %s: %v", name, err)
			}
			if !ran || len(titles) == 0 {
				t.Fatalf("antler tui did not start with the block's sections on %s: ran=%v sections=%v", name, ran, titles)
			}
		})
	}
}

// A person who wrote no tui.sections down gets the Overview and the tabs
// antler derives, and on every one of those shapes antler tui still starts.
// The built-in Mine, Review and Assigned to me stand-ins are gone: none of
// them may come back through some other door.
func TestNoTUISectionsStillStartsOnEveryOrganisationShape(t *testing.T) {
	for name, profile := range sectionsDocOrganisations {
		t.Run(name, func(t *testing.T) {
			ran, titles, err := runTUIUnder(t, profile, nil)
			if err != nil || !ran {
				t.Fatalf("with no tui.sections, antler tui on %s gave ran=%v err=%v", name, ran, err)
			}
			if len(titles) == 0 || titles[0] != "Overview" {
				t.Fatalf("on %s the board is %v, want the Overview first", name, titles)
			}
			for _, title := range titles {
				switch title {
				case "Mine", "Review", "Assigned to me":
					t.Errorf("on %s the retired stand-in %q reached the program", name, title)
				}
			}
		})
	}
}

// A wiki section naming only a space is refused at load on a GitLab wiki, by
// title and field, and starts on Confluence (#163). A space alone is still a
// search -- the CQL Enter on the spaces list sends -- and GitLab's wiki cannot
// be searched, so it used to pass the load-time check and then fail its tab.
// Checked through runTUI, so it is the real adapters' declarations answering.
func TestASpaceOnlyWikiSectionIsDecidedAtLoadByTheWikisOwnDeclaration(t *testing.T) {
	block := json.RawMessage(`{"sections": [{"title": "Runbooks", "role": "wiki", "wiki": {"space": "OPS"}}]}`)

	ran, _, err := runTUIUnder(t, sectionsDocOrganisations["atlassian"], block)
	if err != nil || !ran {
		t.Fatalf("on Confluence: ran=%v err=%v, want it to start", ran, err)
	}
	for _, shape := range []string{"gitlab, one repo", "gitlab, two repos"} {
		ran, _, err := runTUIUnder(t, sectionsDocOrganisations[shape], block)
		if err == nil || ran {
			t.Fatalf("on %s: ran=%v err=%v, want a refusal at load", shape, ran, err)
		}
		for _, want := range []string{`"Runbooks"`, `"wiki.space"`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("on %s: %q does not name %s", shape, err, want)
			}
		}
	}
}

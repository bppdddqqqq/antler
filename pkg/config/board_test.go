package config

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

// boardConfig is the person's file with a project p resolved, whose
// definition carries project as its board.
func boardConfig(t *testing.T, user string, project *ProjectTUI) *Config {
	t.Helper()
	c, err := Parse([]byte(user), "config.json")
	if err != nil {
		t.Fatal(err)
	}
	c.Resolution = &Resolution{Project: "p", Org: "o", project: &Project{Name: "p", Organisation: "o", TUI: project,
		Origin: "/packs/x/projects/p.json", Location: LocationCentral}}
	return c
}

// titles is each section's title, nil for an empty list, so DeepEqual
// against a nil want holds.
func titles(ss []Section) []string {
	var out []string
	for _, s := range ss {
		out = append(out, s.Title)
	}
	return out
}

func minutes(n int) *int { return &n }

// The spec's four layers, first match wins, for sections and -- separately --
// for refetchMinutes (rulings 3 and 4).
func TestTheBoardIsTheFirstLayerThatStatesIt(t *testing.T) {
	proj := &ProjectTUI{Sections: []Section{{Title: "Project", Role: RoleCode}}, RefetchMinutes: minutes(20)}
	for _, tc := range []struct {
		name, user string
		project    *ProjectTUI
		titles     []string
		origin     string
		every      time.Duration
	}{
		{"person's own projects entry wins", `{"tui":{"sections":[{"title":"Global","role":"code"}],"refetchMinutes":10},"projects":{"p":{"tui":{"sections":[{"title":"Mine here","role":"code"}],"refetchMinutes":30}}}}`,
			proj, []string{"Mine here"}, "projects.p.tui in your config.json", 30 * time.Minute},
		{"project config next", `{"tui":{"sections":[{"title":"Global","role":"code"}],"refetchMinutes":10}}`,
			proj, []string{"Project"}, "project config /packs/x/projects/p.json", 20 * time.Minute},
		{"global next", `{"tui":{"sections":[{"title":"Global","role":"code"}],"refetchMinutes":10}}`,
			nil, []string{"Global"}, "", 10 * time.Minute},
		{"nothing stated", `{}`, nil, nil, "", 0},
		{"each key on its own", `{"tui":{"sections":[{"title":"Global","role":"code"}]}}`,
			&ProjectTUI{RefetchMinutes: minutes(15)}, []string{"Global"}, "", 15 * time.Minute},
		{"a project's 0 turns the global timer off", `{"tui":{"refetchMinutes":10}}`,
			&ProjectTUI{RefetchMinutes: minutes(0)}, nil, "", 0},
		{"an empty list is a board with nothing on it", `{"tui":{"sections":[{"title":"Global","role":"code"}]}}`,
			&ProjectTUI{Sections: []Section{}}, nil, "project config /packs/x/projects/p.json", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := boardConfig(t, tc.user, tc.project)
			got := c.Sections()
			if !reflect.DeepEqual(titles(got), tc.titles) {
				t.Errorf("Sections = %v, want %v", titles(got), tc.titles)
			}
			if o := c.BoardOrigin(); o != tc.origin {
				t.Errorf("BoardOrigin = %q, want %q", o, tc.origin)
			}
			if d, err := c.RefetchInterval(); err != nil || d != tc.every {
				t.Errorf("RefetchInterval = %v, %v; want %v", d, err, tc.every)
			}
		})
	}
}

// Layers 3 and 4 alone: with no project resolved, a projects entry for some
// project is nobody's board here.
func TestNoProjectMeansTheGlobalBoard(t *testing.T) {
	c, err := Parse([]byte(`{"tui":{"sections":[{"title":"Global","role":"code"}],"refetchMinutes":10},`+
		`"projects":{"p":{"tui":{"sections":[{"title":"Mine here","role":"code"}],"refetchMinutes":30}}}}`), "config.json")
	if err != nil {
		t.Fatal(err)
	}
	c.Resolution = &Resolution{Org: "o"}
	got := c.Sections()
	if !reflect.DeepEqual(titles(got), []string{"Global"}) {
		t.Fatalf("Sections = %v, want the global board", titles(got))
	}
	if o := c.BoardOrigin(); o != "" {
		t.Fatalf("BoardOrigin = %q", o)
	}
	if d, err := c.RefetchInterval(); err != nil || d != 10*time.Minute {
		t.Fatalf("RefetchInterval = %v, %v", d, err)
	}
}

func TestAnOutOfBoundsRefetchNamesItsLayer(t *testing.T) {
	c := boardConfig(t, `{"projects":{"p":{"tui":{"refetchMinutes":2}}}}`, nil)
	if _, err := c.RefetchInterval(); err == nil || err.Error() !=
		"projects.p.tui.refetchMinutes is 2; it takes a whole number of minutes from 5 to 1440, or 0 for no timed refetch in this project" {
		t.Errorf("user layer: %v", err)
	}
	c = boardConfig(t, `{}`, &ProjectTUI{RefetchMinutes: minutes(9999)})
	if _, err := c.RefetchInterval(); err == nil || err.Error() !=
		"tui.refetchMinutes in project config /packs/x/projects/p.json is 9999; it takes a whole number of minutes from 5 to 1440, or 0 for no timed refetch in this project" {
		t.Errorf("project layer: %v", err)
	}
}

// Review focus 5, the config half.
func TestAMalformedProjectBoardStopsOnlyTheTUI(t *testing.T) {
	c := boardConfig(t, `{"projects":{"p":{"tui":{"sectons":[]}}}}`, nil)
	if got := c.IgnoredProjectKeys(); !reflect.DeepEqual(got, []string{"projects.p.tui"}) {
		t.Fatalf("ignored = %q", got)
	}
	err := c.BoardProblem()
	if err == nil || !strings.HasPrefix(err.Error(), `projects.p.tui in your config.json is set aside, because `) ||
		!strings.HasSuffix(err.Error(), "; antler tui refuses rather than draw a board you did not write -- fix it or remove it") {
		t.Fatalf("BoardProblem = %v", err)
	}
	other := boardConfig(t, `{"projects":{"q":{"tui":{"sectons":[]}}}}`, nil)
	if other.BoardProblem() != nil {
		t.Fatal("another project's broken board stopped this one's TUI")
	}
}

// Ruling 16: antler config shows the board antler tui draws.
func TestTheEffectiveViewShowsTheBoardAntlerTUIDraws(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog([]*Document{base})
	const user = `{"tui":{"mouse":false,"sections":[{"title":"Global","role":"code"}]}}`
	for _, tc := range []struct {
		name         string
		project      *ProjectTUI
		want, absent string
	}{
		{"a project board", &ProjectTUI{Sections: []Section{{Title: "Project", Role: RoleCode}}}, `"Project"`, `"Global"`},
		{"no project board", nil, `"Global"`, `"Project"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Parse([]byte(user), "config.json")
			if err != nil {
				t.Fatal(err)
			}
			c.Catalog = cat
			c.finish(&Resolution{Org: "acme", Project: "p", project: &Project{Name: "p", Organisation: "acme", TUI: tc.project}})
			got := string(c.Eff.JSON())
			if !strings.Contains(got, tc.want) || strings.Contains(got, tc.absent) {
				t.Errorf("effective view:\n%s\nwant %s and not %s", got, tc.want, tc.absent)
			}
			if !strings.Contains(got, `"mouse"`) {
				t.Errorf("the person's own tui.mouse went missing:\n%s", got)
			}
		})
	}
}

// Final review M2: what CHANGELOG.md tells a program reading antler config
// --json. A project layer's refetchMinutes is a NEW key where the person's
// file had no tui block, or a tui block without that key -- additive, not
// only a value change under a key that was there.
func TestAProjectLayersRefetchAddsATuiKeyTheEffectiveViewLacked(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ user, want string }{
		{`{}`, `"tui":{"refetchMinutes":0}`},
		{`{"tui":{"mouse":false}}`, `"tui":{"mouse":false,"refetchMinutes":0}`},
	} {
		c, err := Parse([]byte(tc.user), "config.json")
		if err != nil {
			t.Fatal(err)
		}
		c.Catalog = BuildCatalog([]*Document{base})
		c.finish(&Resolution{Org: "acme", Project: "p",
			project: &Project{Name: "p", Organisation: "acme", TUI: &ProjectTUI{RefetchMinutes: minutes(0)}}})
		var compact bytes.Buffer
		if err := json.Compact(&compact, c.Eff.JSON()); err != nil {
			t.Fatal(err)
		}
		if got := compact.String(); !strings.Contains(got, tc.want) {
			t.Errorf("with %s the effective view is\n%s\nwant it to carry %s", tc.user, got, tc.want)
		}
	}
}

// A written board is shown as written: the descriptor's other fields, zero,
// are not what anybody wrote, and "from": "" would read as a stated value.
func TestTheEffectiveViewShowsAProjectBoardAsWritten(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse([]byte(`{"projects":{"p":{"tui":{"sections":[{"title":"Mine here","role":"issues","issues":{"mine":true}}]}}}}`), "config.json")
	if err != nil {
		t.Fatal(err)
	}
	c.Catalog = BuildCatalog([]*Document{base})
	c.finish(&Resolution{Org: "acme", Project: "p", project: &Project{Name: "p", Organisation: "acme"}})
	var eff struct {
		TUI struct {
			Sections []map[string]any `json:"sections"`
		} `json:"tui"`
	}
	if err := json.Unmarshal(c.Eff.JSON(), &eff); err != nil {
		t.Fatal(err)
	}
	if len(eff.TUI.Sections) != 1 || !reflect.DeepEqual(eff.TUI.Sections[0], map[string]any{
		"title": "Mine here", "role": "issues", "issues": map[string]any{"mine": true}}) {
		t.Fatalf("effective tui.sections = %v", eff.TUI.Sections)
	}
}

// Task 2's review carry m1: a tui block of the wrong JSON type is set aside
// with a sentence a person can act on, not encoding/json's account of the Go
// value it failed to fill -- "config.block" names nothing in their file.
func TestAProjectBoardOfTheWrongTypeIsSetAsideInItsOwnWords(t *testing.T) {
	for _, tc := range []struct{ block, want string }{
		{`[]`, `tui: it is an array; a project's tui is an object taking "sections" (a list of sections), "refetchMinutes" (a number) and "hide" (a list of tab titles)`},
		{`"x"`, `tui: it is a string; a project's tui is an object taking "sections" (a list of sections), "refetchMinutes" (a number) and "hide" (a list of tab titles)`},
		{`{"sections":"x"}`, `tui: "sections" is a string; a project's tui is an object taking "sections" (a list of sections), "refetchMinutes" (a number) and "hide" (a list of tab titles)`},
		{`{"refetchMinutes":"10"}`, `tui: "refetchMinutes" is a string; a project's tui is an object taking "sections" (a list of sections), "refetchMinutes" (a number) and "hide" (a list of tab titles)`},
		{`{"refetchMinutes":1.5}`, `tui: "refetchMinutes" is 1.5; it takes a whole number of minutes`},
		{`{"sections":[{"title":"A","role":"code"},1]}`, `tui: "sections" holds a number at position 2; each section is an object`},
	} {
		c := boardConfig(t, `{"projects":{"p":{"tui":`+tc.block+`}}}`, nil)
		err := c.BoardProblem()
		if err == nil {
			t.Errorf("%s: BoardProblem = nil", tc.block)
			continue
		}
		if !strings.Contains(err.Error(), "because "+tc.want+"; antler tui refuses") {
			t.Errorf("%s: BoardProblem = %v\nwant the reason %q", tc.block, err, tc.want)
		}
		for _, leak := range []string{"json:", "Go ", "config.block", "config.Section", "unmarshal"} {
			if strings.Contains(err.Error(), leak) {
				t.Errorf("%s: the reason leaks %q: %v", tc.block, leak, err)
			}
		}
	}
}

// Task 2's review carry m3: "tui": null in a projects entry states nothing.
// It is not set aside, so antler tui starts, and every layer below it answers
// as though the key were absent.
func TestANullProjectBoardFallsThroughToTheNextLayer(t *testing.T) {
	c := boardConfig(t, `{"tui":{"sections":[{"title":"Global","role":"code"}],"refetchMinutes":10},"projects":{"p":{"tui":null}}}`,
		&ProjectTUI{RefetchMinutes: minutes(20)})
	if err := c.BoardProblem(); err != nil {
		t.Fatalf("BoardProblem = %v", err)
	}
	if got := c.IgnoredProjectKeys(); len(got) != 0 {
		t.Fatalf("ignored = %q", got)
	}
	got := c.Sections()
	if !reflect.DeepEqual(titles(got), []string{"Global"}) || c.BoardOrigin() != "" {
		t.Fatalf("Sections = %v (origin %q), want the global board", titles(got), c.BoardOrigin())
	}
	if d, err := c.RefetchInterval(); err != nil || d != 20*time.Minute {
		t.Fatalf("RefetchInterval = %v, %v; want the project config's 20m", d, err)
	}
}

// Task 2's review carry m5: antler config set refuses a projects entry's
// board in the words antler tui would refuse it with at start -- the
// section's own sentence, then where the board came from -- rather than
// "projects.p.tui: tui section ...".
func TestAProjectsEntrySectionRefusalReadsAsAntlerTUIsOwn(t *testing.T) {
	c := boardConfig(t, `{"projects":{"p":{"tui":{"sections":[{"title":"A","role":"code"},{"title":"A","role":"code"}]}}}}`, nil)
	errs := c.CheckStartup()
	if len(errs) != 1 {
		t.Fatalf("CheckStartup = %v", errs)
	}
	sections := c.Sections()
	want := WithBoardOrigin(ValidateSections(sections), c.BoardOrigin()).Error()
	if errs[0].Error() != want || !strings.HasSuffix(want, "\n  This board is from projects.p.tui in your config.json.") {
		t.Fatalf("CheckStartup said\n%v\nantler tui would say\n%s", errs[0], want)
	}
	if strings.Contains(errs[0].Error(), "tui: tui") || strings.HasPrefix(errs[0].Error(), "projects.") {
		t.Fatalf("the refusal still leads with the entry's name: %v", errs[0])
	}
}

func TestHideIsTheFirstBoardLayerThatStatesIt(t *testing.T) {
	const user = `{"tui":{"hide":["A"]}}`
	c := boardConfig(t, user, &ProjectTUI{Hide: []string{"B"}})
	if got := c.Hide(); !reflect.DeepEqual(got, []string{"B"}) {
		t.Errorf("project config over global: Hide() = %v, want [B]", got)
	}
	c.Projects = map[string]UserProject{"p": {TUI: &ProjectTUI{Hide: []string{}}}}
	if got := c.Hide(); got == nil || len(got) != 0 {
		t.Errorf("an empty user-project hide must stop the lower layers: got %#v", got)
	}
	c.Resolution = nil
	if got := c.Hide(); !reflect.DeepEqual(got, []string{"A"}) {
		t.Errorf("no project resolved: Hide() = %v, want [A]", got)
	}
	if got := (*Config)(nil).Hide(); got != nil {
		t.Errorf("nil config: Hide() = %v", got)
	}
	if got := boardConfig(t, `{}`, nil).Hide(); got != nil {
		t.Errorf("nothing states hide: Hide() = %v, want nil", got)
	}
}

func TestHideIsChosenApartFromSections(t *testing.T) {
	c := boardConfig(t, `{"tui":{"hide":["G"]}}`, &ProjectTUI{Sections: []Section{{Title: "Project", Role: RoleCode}}})
	if got := titles(c.mustSections()); !reflect.DeepEqual(got, []string{"Project"}) {
		t.Errorf("sections = %v", got)
	}
	if got := c.Hide(); !reflect.DeepEqual(got, []string{"G"}) {
		t.Errorf("Hide() = %v, want [G]", got)
	}
}

func (c *Config) mustSections() []Section { return c.Sections() }

func TestSectionsIsNilWhenNoLayerStatesThem(t *testing.T) {
	c := boardConfig(t, `{}`, nil)
	if got := c.Sections(); got != nil {
		t.Fatalf("Sections = %v, want nil", got)
	}
	var nilCfg *Config
	if got := nilCfg.Sections(); got != nil {
		t.Fatalf("a nil Config's Sections = %v", got)
	}
}

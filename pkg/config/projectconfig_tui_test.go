package config

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestTuiIsReadFromSchema3_4AndRefusedBelowIt(t *testing.T) {
	board := `,"tui":{"sections":[{"title":"Mainline","role":"issues","issues":{"mine":true}}],"refetchMinutes":15}`
	for _, v := range []string{"3.1", "3.2", "3.3"} {
		_, err := ParseProjectConfig([]byte(`{"schema":"`+v+`","name":"x","organisations":{"primary":"o"}`+board+`}`), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), `tui -- a project's board is read from schema 3.4; write "schema": "3.4"`) {
			t.Errorf("tui at %s: %v", v, err)
		}
	}
	p, err := ParseProjectConfig([]byte(`{"schema":"3.4","name":"x","organisations":{"primary":"o"}`+board+`}`), "f", LocationRepository)
	if err != nil {
		t.Fatal(err)
	}
	got := p.Project().TUI
	if got == nil || len(got.Sections) != 1 || got.Sections[0].Title != "Mainline" || got.RefetchMinutes == nil || *got.RefetchMinutes != 15 {
		t.Fatalf("Project().TUI = %+v", got)
	}
	if len(p.Warnings) != 0 {
		t.Fatalf("a known key warned: %v", p.Warnings)
	}
}

func TestAProjectsTuiRefusesThemeAndMouseByName(t *testing.T) {
	for _, k := range []string{"theme", "mouse"} {
		_, err := ParseProjectConfig([]byte(`{"schema":"3.4","name":"x","organisations":{"primary":"o"},"tui":{"`+k+`":{}}}`), "f", LocationRepository)
		want := `tui.` + k + ` -- how a terminal looks is a fact about you, not a project; keep it in your own config.json "tui" block`
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", k, want, err)
		}
	}
}

func TestARepeatedKeyInsideATuiSectionIsRefused(t *testing.T) {
	_, err := ParseProjectConfig([]byte(`{"schema":"3.4","name":"x","organisations":{"primary":"o","also":["b"]},`+
		`"tui":{"sections":[{"title":"T","role":"issues","from":"b","from":"o"}]}}`), "f", LocationRepository)
	if err == nil || !strings.Contains(err.Error(), "tui.sections.from: appears twice") {
		t.Fatalf("a section repeating from loaded: %v", err)
	}
}

// Review focus 4, the top-level half (pre-flight F1).
func TestAHigherMinorTuiKeyIsIgnoredWithAWarning(t *testing.T) {
	p, err := ParseProjectConfig([]byte(`{"schema":"`+higherMinor()+`","name":"x","organisations":{"primary":"o"},`+
		`"tui":{"layout":{},"refetchMinutes":15}}`), "f", LocationRepository)
	if err != nil {
		t.Fatalf("a higher-minor tui key stopped the file loading: %v", err)
	}
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "tui.layout") {
		t.Fatalf("warnings = %q, want one naming tui.layout", p.Warnings)
	}
	if tb := p.Project().TUI; tb == nil || tb.RefetchMinutes == nil || *tb.RefetchMinutes != 15 {
		t.Fatalf("the rest of the block was lost: %+v", tb)
	}
	// theme and mouse are refused by name only at a known minor; a newer one
	// may read them, so there they are stripped and warned about like any
	// other key this antler cannot read.
	for _, k := range []string{"theme", "mouse"} {
		p, err := ParseProjectConfig([]byte(`{"schema":"`+higherMinor()+`","name":"x","organisations":{"primary":"o"},`+
			`"tui":{"`+k+`":{},"refetchMinutes":15}}`), "f", LocationRepository)
		if err != nil {
			t.Fatalf("a higher-minor tui.%s stopped the file loading: %v", k, err)
		}
		if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "tui."+k) {
			t.Fatalf("warnings = %q, want one naming tui.%s", p.Warnings, k)
		}
		if tb := p.Project().TUI; tb == nil || tb.RefetchMinutes == nil || *tb.RefetchMinutes != 15 {
			t.Fatalf("%s: the rest of the block was lost: %+v", k, tb)
		}
	}
}

// A key directly under tui holding a dot is one key, not a path: at a newer
// minor it is stripped like any other, rather than surviving to the strict
// decoder because the walk's report of it reads like a nested path.
func TestAHigherMinorTuiKeyHoldingADotIsIgnoredToo(t *testing.T) {
	p, err := ParseProjectConfig([]byte(`{"schema":"`+higherMinor()+`","name":"x","organisations":{"primary":"o"},`+
		`"tui":{"a.b":1,"refetchMinutes":15}}`), "f", LocationRepository)
	if err != nil {
		t.Fatalf("a higher-minor tui key holding a dot stopped the file loading: %v", err)
	}
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "tui.a.b") {
		t.Fatalf("warnings = %q, want one naming tui.a.b", p.Warnings)
	}
	if tb := p.Project().TUI; tb == nil || tb.RefetchMinutes == nil || *tb.RefetchMinutes != 15 {
		t.Fatalf("the rest of the block was lost: %+v", tb)
	}
}

// A section key differing from a known one only by case is the strict
// decoder's to read, as it is at a known minor -- not an unread key that
// refuses the section with advice to update antler.
func TestAHigherMinorSectionKeyInAnotherCaseIsNotUnread(t *testing.T) {
	doc := `{"schema":"` + higherMinor() + `","name":"x","organisations":{"primary":"o"},` +
		`"tui":{"sections":[{"Title":"Cased","role":"issues","Issues":{"Mine":true}}]}}`
	p, err := ParseProjectConfig([]byte(doc), "f", LocationRepository)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Warnings) != 0 {
		t.Fatalf("a case variant was reported unread: %q", p.Warnings)
	}
	s := p.Project().TUI.Sections[0]
	if err := s.Validate(); err != nil {
		t.Fatalf("Validate = %v", err)
	}
	if s.Title != "Cased" || !s.Issues.Mine {
		t.Fatalf("section = %+v", s)
	}
}

// Stripping tui re-encodes the whole document; nothing outside tui may be
// lost on the way.
func TestStrippingAHigherMinorTuiKeepsTheRestOfTheFile(t *testing.T) {
	doc := `{"schema":"` + higherMinor() + `","name":"x","organisations":{"primary":"o","also":["b"]},` +
		`"roots":["git@code.example:team/one.git"],"settings":{"jira":{"project":"EXP"}},` +
		`"tui":{"layout":{},"sections":[{"title":"Soon","role":"code","code":{"reviewer":"me","soon":1}}]}}`
	p, err := ParseProjectConfig([]byte(doc), "f", LocationRepository)
	if err != nil {
		t.Fatal(err)
	}
	pr := p.Project()
	if !reflect.DeepEqual(pr.Roots, []string{"git@code.example:team/one.git"}) {
		t.Errorf("Roots = %q", pr.Roots)
	}
	if !reflect.DeepEqual(pr.Also, []string{"b"}) {
		t.Errorf("Also = %q", pr.Also)
	}
	var settings map[string]map[string]string
	if err := json.Unmarshal(pr.Settings, &settings); err != nil || settings["jira"]["project"] != "EXP" {
		t.Errorf("Settings = %s (%v)", pr.Settings, err)
	}
	if pr.TUI == nil || len(pr.TUI.Sections) != 1 || pr.TUI.Sections[0].Validate() == nil {
		t.Errorf("the stripped section did not survive to be refused: %+v", pr.TUI)
	}
}

// Review focus 4, the section half.
func TestANewerSectionKeyLoadsTheFileAndRefusesTheSectionAtStart(t *testing.T) {
	doc := `{"schema":"` + higherMinor() + `","name":"x","organisations":{"primary":"o"},` +
		`"tui":{"sections":[{"title":"Soon","role":"issues","issues":{"mine":true,"priority":"high"}},{"title":"Fine","role":"code"}]}}`
	p, err := ParseProjectConfig([]byte(doc), "f", LocationRepository)
	if err != nil {
		t.Fatalf("a higher-minor section key stopped the file loading: %v", err)
	}
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "issues.priority") {
		t.Fatalf("warnings = %q, want one naming the key", p.Warnings)
	}
	secs := p.Project().TUI.Sections
	err = secs[0].Validate()
	want := `tui section "Soon" states "issues.priority", which this antler does not read -- its project config is a newer schema; update antler, or drop the key`
	if err == nil || err.Error() != want {
		t.Fatalf("Validate = %v, want %q", err, want)
	}
	if err := secs[1].Validate(); err != nil {
		t.Fatalf("the other section was refused too: %v", err)
	}
}

func TestAProjectConfigBelow37StatingHideIsRefusedWithTheSchemaToWrite(t *testing.T) {
	doc := func(v string) string {
		return `{"schema":"` + v + `","name":"x","organisations":{"primary":"o"},"tui":{"hide":["B"]}}`
	}
	_, err := ParseProjectConfig([]byte(doc("3.6")), "f", LocationRepository)
	if err == nil || !strings.Contains(err.Error(), `write "schema": "3.7"`) {
		t.Fatalf("hide at 3.6: %v", err)
	}
	p, err := ParseProjectConfig([]byte(doc("3.7")), "f", LocationRepository)
	if err != nil {
		t.Fatal(err)
	}
	if h := p.Project().TUI.Hide; !reflect.DeepEqual(h, []string{"B"}) {
		t.Fatalf("Hide = %v", h)
	}
}

func TestAntlerConfigShowsAProjectsHideInForce(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse([]byte(`{"tui":{"hide":["G"]}}`), "config.json")
	if err != nil {
		t.Fatal(err)
	}
	c.Catalog = BuildCatalog([]*Document{base})
	c.finish(&Resolution{Org: "acme", Project: "p", project: &Project{Name: "p", Organisation: "acme", TUI: &ProjectTUI{Hide: []string{"B"}}}})
	got := string(c.Eff.JSON())
	if !strings.Contains(got, `"hide"`) || !strings.Contains(got, `"B"`) {
		t.Errorf("effective view lacks the project's hide:\n%s", got)
	}
	if strings.Contains(got, `"G"`) {
		t.Errorf("the global hide shows over the project's:\n%s", got)
	}
}

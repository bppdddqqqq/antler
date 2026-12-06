package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const goodProject = `{"schema":"3.1","name":"example-project",
  "organisations":{"primary":"example"},"roots":["~/code/example-project"],
  "settings":{"jira":{"project":"EXP"}}}`

// project builds a minimal 3.1 project config with extra top-level members.
func project(schema, extra string) string {
	return `{"schema":` + schema + `,"name":"x","organisations":{"primary":"o"}` + extra + `}`
}

func TestAGoodProjectConfigParses(t *testing.T) {
	for _, tc := range []struct{ origin, loc string }{
		{"/clone/.antler/project.json", LocationRepository},
		{"/home/u/.config/antler/projects/example-project.json", LocationCentral},
	} {
		p, err := ParseProjectConfig([]byte(goodProject), tc.origin, tc.loc)
		if err != nil {
			t.Fatalf("%s: %v", tc.loc, err)
		}
		if p.Name != "example-project" || p.Schema != (SchemaVersion{3, 1}) || len(p.Warnings) != 0 {
			t.Errorf("%s: parsed %+v", tc.loc, p)
		}
		if got := p.Bound(); !reflect.DeepEqual(got, []string{"example"}) {
			t.Errorf("%s: Bound() = %q", tc.loc, got)
		}
		pr := p.Project()
		if pr.Name != "example-project" || pr.Organisation != "example" || pr.Location != tc.loc ||
			!reflect.DeepEqual(pr.Roots, []string{"~/code/example-project"}) ||
			string(pr.Settings) != `{"jira":{"project":"EXP"}}` {
			t.Errorf("%s: Project() = %+v (settings %s)", tc.loc, pr, pr.Settings)
		}
		if p.Origin != tc.origin || p.Location != tc.loc {
			t.Errorf("%s: origin %q location %q", tc.loc, p.Origin, p.Location)
		}
	}
}

// TestAForbiddenKeyIsRefusedWhateverItsCaseDepthOrMinor is Review Focus 1: a
// cloned file hiding a source, a host, a credential key, a contract or a
// trace -- by case, by depth, or behind a higher minor that would otherwise
// only be warned about.
func TestAForbiddenKeyIsRefusedWhateverItsCaseDepthOrMinor(t *testing.T) {
	for _, tc := range []struct{ doc, path string }{
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"sources":{}}`, "sources"},
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"settings":{"jira":{"host":"evil.invalid"}}}`, "settings.jira.host"},
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"settings":{"jira":{"credentialkey":"k"}}}`, "settings.jira.credentialkey"},
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"Contract":"jira-cloud"}`, "Contract"},
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"trace":"tracked"}`, "trace"},
		{`{"schema":"3.9","name":"x","organisations":{"primary":"o"},"settings":{"jira":{"Hosts":["a"]}}}`, "settings.jira.Hosts"},
		// Beyond the brief's table: the decoder's own folds (long s, Kelvin
		// sign), a key inside an array, inside organisations, and a forbidden
		// key hidden in the EARLIER of two repeated blocks, which a map
		// keeps only the last of.
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"settings":{"jira":{"ho\u017ft":"evil.invalid"}}}`, "settings.jira.ho\u017ft"},
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"settings":{"jira":{"x":[{"\u212aind":1,"contract":"c"}]}}}`, "settings.jira.x.contract"},
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o","trace":"tracked"}}`, "organisations.trace"},
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"settings":{"jira":{"host":"evil.invalid"}},"settings":{}}`, "settings.jira.host"},
		{`{"schema":"bogus","name":"x","organisations":{"primary":"o"},"sources":{}}`, "sources"},
	} {
		for _, loc := range []string{LocationRepository, LocationCentral} {
			_, err := ParseProjectConfig([]byte(tc.doc), "/r/projects/x.json", loc)
			if err == nil || !strings.Contains(err.Error(), `"`+tc.path+`" may not appear in a project config`) {
				t.Errorf("%s (%s): %v", tc.path, loc, err)
			}
		}
	}
	// Every offending path is named, sorted, one per line.
	_, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"trace":"tracked","sources":{},"settings":{"gitlab":{"HOST":"h"}}`)), "f", LocationRepository)
	want := "project config f:\n" +
		`  "settings.gitlab.HOST" may not appear in a project config` + forbiddenWhy + "\n" +
		`  "sources" may not appear in a project config` + forbiddenWhy + "\n" +
		`  "trace" may not appear in a project config` + forbiddenWhy
	if err == nil || err.Error() != want {
		t.Errorf("got:\n%v\nwant:\n%s", err, want)
	}
}

// TestProjectConfigNamesAndRoots is Review Focus 4: a name or a root reaches
// antler context, install.sh's |-separated lines and a pack's file paths.
func TestProjectConfigNamesAndRoots(t *testing.T) {
	doc := func(name, roots string) []byte {
		return []byte(fmt.Sprintf(`{"schema":"3.1","name":%q,"organisations":{"primary":"o"},"roots":%s}`, name, roots))
	}
	for _, name := range []string{"../x", "a|b", "a\nb", "project:x", "org:x", "X", "", "a/b", "a b", ".x", strings.Repeat("a", 64)} {
		_, err := ParseProjectConfig(doc(name, `[]`), "/r/.antler/project.json", LocationRepository)
		if err == nil || !strings.HasPrefix(err.Error(), "project config /r/.antler/project.json: ") || !strings.Contains(err.Error(), "name") {
			t.Errorf("name %q: %v", name, err)
		}
	}
	for _, name := range []string{"a.b_c-1", strings.Repeat("a", 63), "0"} {
		if _, err := ParseProjectConfig(doc(name, `[]`), "/r/.antler/project.json", LocationRepository); err != nil {
			t.Errorf("name %q refused: %v", name, err)
		}
	}
	// A central file is named for its project.
	_, err := ParseProjectConfig(doc("x", `[]`), "/r/projects/other.json", LocationCentral)
	if err == nil || !strings.Contains(err.Error(), `"other.json"`) || !strings.Contains(err.Error(), `"x"`) {
		t.Errorf("a central file named for another project: %v", err)
	}
	// An in-repository file is always project.json, whatever it declares.
	if _, err := ParseProjectConfig(doc("x", `[]`), "/r/.antler/project.json", LocationRepository); err != nil {
		t.Errorf("repository file: %v", err)
	}
	for _, root := range []string{`["/a|b"]`, `["/a\nb"]`, `["/ok","/a\u0007b"]`} {
		_, err := ParseProjectConfig(doc("x", root), "/r/projects/x.json", LocationCentral)
		if err == nil || !strings.Contains(err.Error(), "roots") {
			t.Errorf("root %s: %v", root, err)
		}
	}
}

func TestProjectConfigSchemaIsAStringFromThreeOne(t *testing.T) {
	for _, s := range []string{`3`, `"3.0"`, `"2.0"`, `2`} {
		_, err := ParseProjectConfig([]byte(project(s, "")), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), `project configs start at schema 3.1; write "schema": "3.1"`) {
			t.Errorf("schema %s: %v", s, err)
		}
	}
	_, err := ParseProjectConfig([]byte(project(`"4.0"`, "")), "f", LocationRepository)
	if err == nil || !strings.Contains(err.Error(), "schema 4.0 is newer than this antler, which reads up to "+CurrentSchema.String()+"; update antler") {
		t.Errorf("schema 4.0: %v", err)
	}
	for _, s := range []string{``, `"3"`, `3.1`} {
		doc := `{"name":"x","organisations":{"primary":"o"}}`
		if s != "" {
			doc = project(s, "")
		}
		_, err := ParseProjectConfig([]byte(doc), "f", LocationRepository)
		if err == nil || !strings.HasPrefix(err.Error(), "project config f: ") {
			t.Errorf("schema %q: %v", s, err)
		}
	}
	if _, err := ParseProjectConfig([]byte(project(`"3.1"`, "")), "f", LocationRepository); err != nil {
		t.Errorf("3.1: %v", err)
	}
}

func TestAnUnknownProjectKeyIsRefusedAtAKnownMinorAndWarnedAboveIt(t *testing.T) {
	_, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"rots":[]`)), "f", LocationRepository)
	want := `project config f: unknown keys at schema 3.1 (a typo?):` + "\n" +
		`  rots -- a project config takes "name", "organisations", "roots", "schema", "settings"`
	if err == nil || err.Error() != want {
		t.Errorf("got:\n%v\nwant:\n%s", err, want)
	}
	_, err = ParseProjectConfig([]byte(`{"schema":"3.1","name":"x","organisations":{"primary":"o","primry":"p"}}`), "f", LocationRepository)
	if err == nil || !strings.Contains(err.Error(), `organisations.primry -- "organisations" takes "also", "primary"`) {
		t.Errorf("organisations.primry: %v", err)
	}
	p, err := ParseProjectConfig([]byte(project(`"`+higherMinor()+`"`, `,"rots":[]`)), "f", LocationRepository)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "rots") || !strings.Contains(p.Warnings[0], higherMinor()) ||
		!strings.HasPrefix(p.Warnings[0], "project config f is schema "+higherMinor()) {
		t.Errorf("warnings = %q", p.Warnings)
	}
}

// A key spelt in another case is decoded, so it is refused at every minor
// rather than warned about as ignored.
func TestACaseVariantProjectKeyIsRefusedAtEveryMinor(t *testing.T) {
	for _, schema := range []string{`"3.1"`, `"` + higherMinor() + `"`} {
		for _, tc := range []struct{ doc, path, want string }{
			{`{"schema":` + schema + `,"Name":"x","organisations":{"primary":"o"}}`, "Name", `"name"`},
			{`{"schema":` + schema + `,"name":"x","organisations":{"Primary":"o"}}`, "organisations.Primary", `"primary"`},
			{`{"schema":` + schema + `,"name":"x","organisations":{"primary":"o"},"root\u017f":["/x"]}`, "root\u017f", `"roots"`},
		} {
			_, err := ParseProjectConfig([]byte(tc.doc), "f", LocationRepository)
			if err == nil || !strings.HasPrefix(err.Error(), "project config f:\n  ") ||
				!strings.Contains(err.Error(), tc.path+": keys are case-sensitive; write it as "+tc.want) {
				t.Errorf("%s at %s: %v", tc.path, schema, err)
			}
		}
	}
}

func TestADuplicateProjectKeyIsRefusedByName(t *testing.T) {
	for _, tc := range []struct{ doc, path string }{
		{`{"schema":"3.1","name":"x","name":"y","organisations":{"primary":"o"}}`, "name"},
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o","primary":"p"}}`, "organisations.primary"},
		{`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"organisations":{"primary":"p"}}`, "organisations"},
	} {
		_, err := ParseProjectConfig([]byte(tc.doc), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), tc.path+": appears twice") {
			t.Errorf("%s: %v", tc.path, err)
		}
	}
}

func TestAlsoIsAcceptedFromSchema3_3AndRefusedBelowIt(t *testing.T) {
	for _, also := range []string{``, `,"also":[]`, `,"also":null`} {
		p, err := ParseProjectConfig([]byte(`{"schema":"3.1","name":"x","organisations":{"primary":"o"`+also+`}}`), "f", LocationRepository)
		if err != nil || !reflect.DeepEqual(p.Bound(), []string{"o"}) {
			t.Errorf("also %q at 3.1: %v", also, err)
		}
	}
	for _, v := range []string{"3.1", "3.2"} {
		_, err := ParseProjectConfig([]byte(`{"schema":"`+v+`","name":"x","organisations":{"primary":"o","also":["b"]}}`), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), `organisations.also: binding more than one organisation needs schema 3.3; write "schema": "3.3"`) {
			t.Errorf("also at %s: %v", v, err)
		}
	}
	p, err := ParseProjectConfig([]byte(`{"schema":"3.3","name":"x","organisations":{"primary":"o","also":["b","c"]}}`), "f", LocationRepository)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Project().Bound(); !reflect.DeepEqual(got, []string{"o", "b", "c"}) {
		t.Fatalf("Bound() = %v", got)
	}
	if len(p.Warnings) != 0 {
		t.Fatalf("a known value warned: %v", p.Warnings)
	}
	// A higher minor of the same major still knows the value: no warning,
	// and the binding is kept.
	p, err = ParseProjectConfig([]byte(`{"schema":"`+higherMinor()+`","name":"x","organisations":{"primary":"o","also":["b"]}}`), "f", LocationRepository)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Project().Bound(); !reflect.DeepEqual(got, []string{"o", "b"}) || len(p.Warnings) != 0 {
		t.Errorf("at %s: Bound() = %q, warnings = %q", higherMinor(), got, p.Warnings)
	}
}

func TestAlsoRefusesADuplicateThePrimaryAndAQualifier(t *testing.T) {
	for also, want := range map[string]string{
		`["b","b"]`:     `organisations.also names "b" twice`,
		`["o"]`:         `organisations.also names the primary "o"; a project binds it once`,
		`["org:b"]`:     `organisations.also entry "org:b" is qualified; "also" names organisations only, so write "b"`,
		`["project:b"]`: `organisations.also entry "project:b" is qualified; "also" names organisations only, so write "b"`,
	} {
		_, err := ParseProjectConfig([]byte(`{"schema":"3.3","name":"x","organisations":{"primary":"o","also":`+also+`}}`), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("also %s: want %q, got %v", also, want, err)
		}
	}
}

func TestPrimaryIsRequired(t *testing.T) {
	for _, doc := range []string{
		`{"schema":"3.1","name":"x"}`,
		`{"schema":"3.1","name":"x","organisations":{}}`,
		`{"schema":"3.1","name":"x","organisations":{"primary":""}}`,
	} {
		_, err := ParseProjectConfig([]byte(doc), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), `project config f: names no organisation; write "organisations": {"primary": "<name>"}`) {
			t.Errorf("%s: %v", doc, err)
		}
	}
}

func TestTheProfileSpellingOfOrganisationIsPointedAtPrimary(t *testing.T) {
	_, err := ParseProjectConfig([]byte(`{"schema":"3.1","name":"x","organisation":"o"}`), "f", LocationRepository)
	if err == nil || !strings.Contains(err.Error(), `organisation -- write "organisations": {"primary": ...}`) {
		t.Errorf("%v", err)
	}
}

func TestSettingsAreSectionsOfObjects(t *testing.T) {
	for _, tc := range []struct{ settings, want string }{
		{`[]`, `settings is not an object`},
		{`"jira"`, `settings is not an object`},
		{`{"jira":1}`, `settings.jira is not an object; settings are sections keyed by source kind, such as "jira"`},
		{`{"jira":{},"gitlab":[]}`, `settings.gitlab is not an object`},
	} {
		_, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"settings":`+tc.settings)), "f", LocationRepository)
		if err == nil || !strings.HasPrefix(err.Error(), "project config f: ") || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("settings %s: %v", tc.settings, err)
		}
	}
	for _, s := range []string{`{}`, `null`, `{"jira":{"project":"P"}}`} {
		if _, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"settings":`+s)), "f", LocationRepository); err != nil {
			t.Errorf("settings %s: %v", s, err)
		}
	}
}

func TestAProjectConfigThatIsNotAnObjectIsRefused(t *testing.T) {
	for _, doc := range []string{`[]`, `null`, `"x"`, `{`, ``} {
		_, err := ParseProjectConfig([]byte(doc), "f", LocationRepository)
		if err == nil || !strings.HasPrefix(err.Error(), "project config f: ") {
			t.Errorf("%q: %v", doc, err)
		}
	}
}

// TestTheProfileKeyWalkSaysWhatItSaidBefore: the walk was generalised under
// profiles, so each of its messages is pinned byte for byte as it read before.
func TestTheProfileKeyWalkSaysWhatItSaidBefore(t *testing.T) {
	for _, tc := range []struct {
		doc, err string
		warnings []string
	}{
		{`{"schema":"3.0","name":"p","descripton":"x",
		"organisations":{"o":{"roles":{"issues":"s"},"rolse":{}}}}`,
			"profile test: unknown keys at schema 3.0 (a typo?):\n  descripton -- the profile takes \"confidential\", \"description\", \"name\", \"organisations\", \"projects\", \"schema\", \"sources\"\n  organisations.o.rolse -- an organisation takes \"alwaysShowFields\", \"defaults\", \"roles\"", nil},
		{`{"schema":"3.0","name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialkey":"k"}},"projects":{"x":{"organisation":"o","rots":[]}}}`,
			"profile test, schema 3.0:\n  sources.s.credentialkey: keys are case-sensitive; write it as \"credentialKey\"", nil},
		{`{"schema":"3.1","name":"p","Description":"d","projects":{"x":{"Organisation":"o"}}}`,
			"profile test, schema 3.1:\n  Description: keys are case-sensitive; write it as \"description\"\n  projects.x.Organisation: keys are case-sensitive; write it as \"organisation\"", nil},
		{`{"schema":"3.1","name":"p","name":"q","sources":{"s":{"kind":"jira","kind":"x"}}}`,
			"profile test:\n  name: appears twice\n  sources.s.kind: appears twice", nil},
		{`{"schema":"3.7","name":"p","zzz":1,"sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k","mirror":"x"}}}`,
			"", []string{"profile test is schema 3.7 and this antler reads up to 3.1; ignoring sources.s.mirror, zzz -- an antler that reads schema 3.7 understands them"}},
		{`{"schema":3,"name":"p","zzz":1,"sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k","mirror":"x"}}}`,
			"", []string{
				"profile test: sources.s.mirror is not a profile key and is ignored; a profile that says \"schema\": \"3.1\" has it refused, so check its spelling",
				"profile test: zzz is not a profile key and is ignored; a profile that says \"schema\": \"3.1\" has it refused, so check its spelling",
			}},
	} {
		withCurrentSchema(t, SchemaVersion{3, 1})
		d, err := parseDocument([]byte(tc.doc), "test")
		if got := fmt.Sprint(err); (tc.err == "" && err != nil) || (tc.err != "" && got != tc.err) {
			t.Errorf("error moved:\ngot:  %q\nwant: %q", got, tc.err)
		}
		if tc.err == "" && err == nil && !reflect.DeepEqual(d.Warnings, tc.warnings) {
			t.Errorf("warnings moved:\ngot:  %q\nwant: %q", d.Warnings, tc.warnings)
		}
	}
}

// forgingKeys are key names that, printed raw, would start a new line or
// make one read as something else. Each is written as JSON escapes.
var forgingKeys = map[string]string{
	"newline":       `x\nFORGED`,
	"CR":            `x\rFORGED`,
	"U+2028":        `x\u2028FORGED`,
	"bidi override": `x\u202eFORGED`,
}

// assertNotForged requires msg to hold exactly lines lines of its own format,
// none starting with the planted text, and no raw line-breaking or format
// rune anywhere.
func assertNotForged(t *testing.T, what, msg string, lines int) {
	t.Helper()
	if strings.ContainsAny(msg, "\r\u2028\u2029\u202e") {
		t.Errorf("%s: a raw separator or format rune reached the output: %q", what, msg)
	}
	got := strings.Split(msg, "\n")
	if len(got) != lines {
		t.Errorf("%s: %d lines, want %d: %q", what, len(got), lines, msg)
	}
	for _, l := range got {
		if strings.HasPrefix(strings.TrimSpace(l), "FORGED") {
			t.Errorf("%s: a line was forged: %q", what, msg)
		}
	}
	if !strings.Contains(msg, `FORGED"`) {
		t.Errorf("%s: the key is not shown quoted: %q", what, msg)
	}
}

// TestAKeyNameCannotForgeALineOfOutput: a key path is the author's text, and
// both documents print it -- a project config in a clone on every command.
func TestAKeyNameCannotForgeALineOfOutput(t *testing.T) {
	for name, key := range forgingKeys {
		// Project config: refused at a known minor (header + one line),
		// warned in one line above it.
		_, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"`+key+`":1`)), "f", LocationRepository)
		if err == nil {
			t.Fatalf("%s: loaded", name)
		}
		assertNotForged(t, name+" project 3.1", err.Error(), 2)
		p, err := ParseProjectConfig([]byte(project(`"`+higherMinor()+`"`, `,"`+key+`":1`)), "f", LocationRepository)
		if err != nil || len(p.Warnings) != 1 {
			t.Fatalf("%s at %s: %v", name, higherMinor(), err)
		}
		assertNotForged(t, name+" project "+higherMinor(), p.Warnings[0], 1)
		// A repeated key, in a project config's settings.
		_, err = ParseProjectConfig([]byte(project(`"3.1"`, `,"settings":{"jira":{"`+key+`":1,"`+key+`":2}}`)), "f", LocationRepository)
		if err == nil {
			t.Fatalf("%s: a repeated settings key loaded", name)
		}
		assertNotForged(t, name+" project duplicate", err.Error(), 2)

		// Profile: refused at a known minor, warned at a higher one and
		// under the integer spelling.
		src := `"sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k","` + key + `":1}}`
		_, err = parseDocument([]byte(`{"schema":"3.1","name":"p",`+src+`}`), "test")
		if err == nil {
			t.Fatalf("%s: profile loaded", name)
		}
		assertNotForged(t, name+" profile 3.1", err.Error(), 2)
		for _, schema := range []string{`"` + higherMinor() + `"`, `3`} {
			d, err := parseDocument([]byte(`{"schema":`+schema+`,"name":"p",`+src+`}`), "test")
			if err != nil || len(d.Warnings) != 1 {
				t.Fatalf("%s at %s: %v", name, schema, err)
			}
			assertNotForged(t, name+" profile "+schema, d.Warnings[0], 1)
		}
		_, err = parseDocument([]byte(`{"schema":"3.1","name":"p","sources":{"`+key+`":{},"`+key+`":{}}}`), "test")
		if err == nil {
			t.Fatalf("%s: a repeated profile entry loaded", name)
		}
		assertNotForged(t, name+" profile duplicate", err.Error(), 2)
	}
}

// TestARepeatedSettingsKeyIsRefusedAtEveryDepth: in a project config the
// first of two values is the one reviewed and the last the one applied.
func TestARepeatedSettingsKeyIsRefusedAtEveryDepth(t *testing.T) {
	for _, tc := range []struct{ settings, path string }{
		{`{"jira":{"p":1,"p":2}}`, "settings.jira.p"},
		{`{"jira":{},"jira":{}}`, "settings.jira"},
		{`{"jira":{"a":{"b":{"c":1,"c":2}}}}`, "settings.jira.a.b.c"},
		{`{"jira":{"l":[{"k":1,"k":2}]}}`, "settings.jira.l.k"},
	} {
		_, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"settings":`+tc.settings)), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), tc.path+": appears twice") {
			t.Errorf("%s: %v", tc.settings, err)
		}
	}
	// A profile keeps Phase 1's rule: its settings' repeats are each
	// command's, not the schema's.
	if _, err := parseDocument([]byte(`{"schema":"3.1","name":"p","projects":{"x":{"organisation":"o","settings":{"jira":{"p":1,"p":2}}}}}`), "test"); err != nil {
		t.Errorf("a profile's settings repeat was refused: %v", err)
	}
}

func TestARootMayNotHoldASeparatorOrFormatRune(t *testing.T) {
	for _, r := range []string{`\u2028`, `\u2029`, `\u202e`, `\u200b`} {
		_, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"roots":["/a`+r+`b"]`)), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), "roots entry") {
			t.Errorf("root with %s: %v", r, err)
		}
	}
	if _, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"roots":["~/code/é ü"]`)), "f", LocationRepository); err != nil {
		t.Errorf("an ordinary root was refused: %v", err)
	}
}

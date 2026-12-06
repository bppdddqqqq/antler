package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// breakers are the runes each echo site is tried with: one that starts a
// line everywhere, and one that starts a line in some renderers and passes
// render.Guard.
var breakers = map[string]string{"newline": "\n", "U+2028": "\u2028"}

// jsonEscape spells a breaker inside a JSON string.
func jsonEscape(r string) string {
	if r == "\n" {
		return `\n`
	}
	return `\u2028`
}

// assertShown requires msg to carry the planted text only escaped: no raw
// breaker, and the text still there, quoted, so the reader can see it.
func assertShown(t *testing.T, what, msg string) {
	t.Helper()
	if strings.ContainsAny(msg, "\n\u2028") {
		t.Errorf("%s: a raw line break reached the message: %q", what, msg)
	}
	if !strings.Contains(msg, `FORGED`) {
		t.Errorf("%s: the planted value is not shown at all: %q", what, msg)
	}
}

func TestShowValueLeavesOrdinaryTextAlone(t *testing.T) {
	for _, s := range []string{"", "sources.acme-jira.host", "/home/u/.config/antler/profiles/x y.json", "café"} {
		if got := showValue(s); got != s {
			t.Errorf("showValue(%q) = %q", s, got)
		}
	}
	if got := showValue("a\nb"); got != `"a\nb"` {
		t.Errorf("showValue = %q", got)
	}
	inner := errors.New("x")
	if !errors.Is(showErr(inner), inner) || showErr(nil) != nil {
		t.Error("showErr must unwrap to the original and keep nil nil")
	}
}

func TestNoDocumentValueBreaksALineOfAMessage(t *testing.T) {
	for name, r := range breakers {
		e := jsonEscape(r)
		// schema.go: the raw schema value, as a string and as an object.
		for _, schema := range []string{`"3.1` + r + `FORGED"`, `{"FORGED":` + r + `1}`} {
			_, _, err := ParseSchemaVersion([]byte(schema))
			if err == nil {
				t.Fatalf("%s: %q parsed", name, schema)
			}
			assertShown(t, name+" schema", err.Error())
		}
		// trace.go: a trace that is not a string, echoed as raw JSON. A raw
		// newline is JSON whitespace; a raw U+2028 is legal inside a string.
		trace := `{"FORGED":` + r + `1}`
		if r != "\n" {
			trace = `["FORGED` + r + `"]`
		}
		_, err := parseDocument([]byte(`{"schema":"3.1","name":"p",
			"sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
			"organisations":{"o":{"roles":{"issues":"s"},"trace":`+trace+`}}}`), "test")
		if err == nil || !strings.Contains(err.Error(), "is not a string") {
			t.Fatalf("%s trace: %v", name, err)
		}
		assertShown(t, name+" trace", err.Error())
		// profile.go: the origin, and a decode error naming a map key.
		_, err = parseDocument([]byte(`{"schema":"3.1"}`), "/p/FORGED"+r+".json")
		if err == nil {
			t.Fatalf("%s: loaded", name)
		}
		assertShown(t, name+" profile origin", err.Error())
		_, err = parseDocument([]byte(`{"schema":"3.1","name":"p","sources":{"FORGED`+e+`":{"kind":1}}}`), "test")
		if err == nil {
			t.Fatalf("%s: loaded", name)
		}
		assertShown(t, name+" profile decode", err.Error())

		// projectconfig.go: origin, a settings section key, primary.
		_, err = ParseProjectConfig([]byte(`{"schema":"3.1"}`), "/c/FORGED"+r+"/.antler/project.json", LocationRepository)
		if err == nil {
			t.Fatalf("%s: loaded", name)
		}
		assertShown(t, name+" project origin", err.Error())
		_, err = ParseProjectConfig([]byte(project(`"3.1"`, `,"settings":{"FORGED`+e+`":1}`)), "f", LocationRepository)
		if err == nil {
			t.Fatalf("%s: loaded", name)
		}
		assertShown(t, name+" settings key", err.Error())
		_, err = ParseProjectConfig([]byte(`{"schema":"3.1","name":"x","organisations":{"primary":"o`+e+`FORGED"}}`), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), "organisations.primary") {
			t.Fatalf("%s: primary: %v", name, err)
		}
		assertShown(t, name+" primary", err.Error())

		// catalog.go: a clash names both origins.
		d1 := &Document{Name: "a", Origin: "/a/FORGED" + r, Sources: map[string]Source{"s": {Name: "s", Kind: "jira", Host: "h.invalid"}}}
		d2 := &Document{Name: "b", Origin: "/b/FORGED" + r, Sources: map[string]Source{"s": {Name: "s", Kind: "jira", Host: "h.invalid"}}}
		c := BuildCatalog([]*Document{d1, d2})
		if len(c.Clashes) == 0 {
			t.Fatalf("%s: no clash", name)
		}
		for _, l := range c.Clashes {
			assertShown(t, name+" clash", l)
		}
		// resolve.go: the candidate list names every organisation.
		c.Organisations = map[string]Organisation{"FORGED" + r: {}}
		assertShown(t, name+" candidates", strings.ReplaceAll(c.candidates(), "\n", " "))

		// credentials.go: a host and an origin, in a conflict and a move.
		k := keyConflict{
			first: claimant{key: "k", source: "s", host: "h.invalid", doc: d1},
			extra: claimant{key: "k", source: "t", host: "FORGED" + r, doc: d2},
		}
		assertShown(t, name+" key conflict", k.String())
		assertShown(t, name+" host move", HostMove{Source: "s" + r, Key: "k" + r, From: "a" + r, To: "FORGED" + r}.String())

		// marker.go: a marker path and a parse error naming its directory.
		dir := filepath.Join(t.TempDir(), "FORGED"+r)
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		assertShown(t, name+" no marker", (&NoMarkerError{Dir: dir}).Error())
		if err := os.WriteFile(filepath.Join(dir, MarkerName), []byte(`{`), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err = ReadMarkerAt(dir)
		if err == nil {
			t.Fatalf("%s: a broken marker read", name)
		}
		assertShown(t, name+" marker parse", err.Error())
	}
}

// TestASettingsKeyRepeatedInAnotherCaseIsRefused: a command that decodes a
// section into a struct reads "a" and "A" as one field, through
// encoding/json's folding.
func TestASettingsKeyRepeatedInAnotherCaseIsRefused(t *testing.T) {
	for _, tc := range []struct{ settings, want string }{
		{`{"jira":{"a":1,"A":2}}`, `settings.jira.A: repeats "a" in another case`},
		{`{"jira":{"x":{"hoſt":1,"host2":0,"HoſT":2}}}`, `settings.jira.x.Ho`},
		{`{"jira":{},"JIRA":{}}`, `settings.JIRA: repeats "jira" in another case`},
	} {
		_, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"settings":`+tc.settings)), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.settings, err)
		}
	}
	// Distinct keys, and a profile's settings, are left alone.
	if _, err := ParseProjectConfig([]byte(project(`"3.1"`, `,"settings":{"jira":{"a":1,"ab":2}}`)), "f", LocationRepository); err != nil {
		t.Errorf("distinct keys refused: %v", err)
	}
	if _, err := parseDocument([]byte(`{"schema":"3.1","name":"p","projects":{"x":{"organisation":"o","settings":{"jira":{"a":1,"A":2}}}}}`), "test"); err != nil {
		t.Errorf("a profile's settings were judged: %v", err)
	}
}

// Fix round 3: the four sites a probe still found, each with a newline and a
// U+2028.
func TestTheRemainingEchoesAreShown(t *testing.T) {
	for name, r := range breakers {
		// catalog.go: an overlay no profile gives roles names its origins.
		c := BuildCatalog([]*Document{{Name: "a", Origin: "/a/FORGED" + r,
			Organisations: map[string]Organisation{"o": {Name: "o", Defaults: []byte(`{"jira":{}}`)}}}})
		var hit bool
		for _, l := range c.Clashes {
			if strings.Contains(l, "overlaid by") {
				hit = true
				assertShown(t, name+" orphan overlay", l)
			}
		}
		if !hit {
			t.Fatalf("%s: no orphan-overlay clash in %q", name, c.Clashes)
		}

		// discover.go: a pack's profiles/ entry that is not a regular file,
		// and one whose name cannot print, are skipped with a shown line.
		dir := t.TempDir()
		if err := os.Symlink("/nonexistent", filepath.Join(dir, "l"+r+"FORGED.json")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "f"+r+"FORGED.json"), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
		files, skipped, err := packProfileFiles(dir, "p")
		if err != nil || len(files) != 0 || len(skipped) != 2 {
			t.Fatalf("%s: files %q skipped %q err %v", name, files, skipped, err)
		}
		for _, l := range skipped {
			assertShown(t, name+" pack skip", l)
		}

		// marker.go: both warnings name the marker's path.
		m := &Marker{Path: "/c/FORGED" + r + "/.antler.json", For: "a", Project: "b"}
		w := MarkerWarnings(m, func(string) bool { return true }, TraceNone)
		if len(w) != 2 {
			t.Fatalf("%s: warnings %q", name, w)
		}
		for _, l := range w {
			assertShown(t, name+" marker warning", l)
		}

		// resolve.go: a name that is both a project and an organisation.
		both := "FORGED" + r
		cat := &Catalog{Projects: map[string]Project{both: {}}, Organisations: map[string]Organisation{both: {}}}
		_, err = cat.byName(both, "test", nil)
		if err == nil {
			t.Fatalf("%s: resolved an ambiguous name", name)
		}
		assertShown(t, name+" both", err.Error())
	}
}

// TestShowingAndRefusingAgreeOnEveryRune: one predicate decides both, so a
// rune that showValue would quote is one a primary or a root may not hold.
func TestShowingAndRefusingAgreeOnEveryRune(t *testing.T) {
	for _, r := range []string{"\u00a0", "\u2028", "\u202e", "\x7f", "\u200b"} {
		if showValue("a"+r) == "a"+r {
			t.Errorf("%q: showValue leaves it raw", r)
		}
		_, err := ParseProjectConfig([]byte(`{"schema":"3.1","name":"x","organisations":{"primary":"o`+r+`"}}`), "f", LocationRepository)
		if err == nil {
			t.Errorf("%q: a primary holding it loaded", r)
		}
		_, err = ParseProjectConfig([]byte(`{"schema":"3.1","name":"x","organisations":{"primary":"o"},"roots":["/a`+r+`"]}`), "f", LocationRepository)
		if err == nil {
			t.Errorf("%q: a root holding it loaded", r)
		}
	}
}

// unprintableNames plants a breaker in each name a profile declares: the
// profile's own, a source's, an organisation's, a role's source, a project's
// and the organisation a project names -- and in each of a source's printed
// values: its host, kind, credentialKey and contract. Each is JSON-escaped, so the
// document is one line and the rune arrives only through the decoder.
func unprintableNames(e string) map[string]string {
	src := `"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}`
	return map[string]string{
		"profile name": `{"schema":"3.1","name":"p` + e + `FORGED"}`,
		"source name":  `{"schema":"3.1","name":"p","sources":{"s` + e + `FORGED":{"kind":"jira","host":"h.invalid","credentialKey":"k"}}}`,
		"organisation name": `{"schema":"3.1","name":"p","sources":{` + src + `},
			"organisations":{"o` + e + `FORGED":{"roles":{"issues":"s"}}}}`,
		"role's source": `{"schema":"3.1","name":"p","sources":{` + src + `},
			"organisations":{"o":{"roles":{"issues":"s` + e + `FORGED"}}}}`,
		"project name": `{"schema":"3.1","name":"p","sources":{` + src + `},
			"organisations":{"o":{"roles":{"issues":"s"}}},"projects":{"x` + e + `FORGED":{"organisation":"o"}}}`,
		"project's organisation": `{"schema":"3.1","name":"p","sources":{` + src + `},
			"organisations":{"o":{"roles":{"issues":"s"}}},"projects":{"x":{"organisation":"o` + e + `FORGED"}}}`,
		// A source's values, not only its name: each is printed on a role row.
		"source host":          `{"schema":"3.1","name":"p","sources":{"s":{"kind":"jira","host":"h` + e + `FORGED","credentialKey":"k"}}}`,
		"source kind":          `{"schema":"3.1","name":"p","sources":{"s":{"kind":"jira` + e + `FORGED","host":"h.invalid","credentialKey":"k"}}}`,
		"source credentialKey": `{"schema":"3.1","name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k` + e + `FORGED"}}}`,
		"source contract":      `{"schema":"3.1","name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k","contract":"jira-dc-11` + e + `FORGED"}}}`,
	}
}

// Phase 3 Task 2, fix round 4: a name a document declares reaches every
// listing and message that names it, so one that cannot print is refused at
// parse -- the source of the echo, not each printer -- and the refusal shows
// it escaped.
func TestADeclaredNameThatCannotPrintIsRefused(t *testing.T) {
	for name, r := range breakers {
		for what, doc := range unprintableNames(jsonEscape(r)) {
			_, err := parseDocument([]byte(doc), "test")
			if err == nil || !strings.Contains(err.Error(), "not printable") {
				t.Errorf("%s %s: %v", name, what, err)
				continue
			}
			assertShown(t, name+" "+what, err.Error())
		}
		// A project config's other declared names: also, read at a higher
		// minor where it is otherwise only warned about and cleared.
		_, err := ParseProjectConfig([]byte(`{"schema":"`+higherMinor()+`","name":"x","organisations":{"primary":"o","also":["b`+jsonEscape(r)+`FORGED"]}}`), "f", LocationRepository)
		if err == nil || !strings.Contains(err.Error(), "not printable") {
			t.Errorf("%s also: %v", name, err)
		} else {
			assertShown(t, name+" also", err.Error())
		}
	}
	// Ordinary names, accented ones included, still load.
	ok := `{"schema":"3.1","name":"p","sources":{"jíra-1":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
		"organisations":{"Acme Ltd.":{"roles":{"issues":"jíra-1"}}},"projects":{"x":{"organisation":"Acme Ltd."}}}`
	if _, err := parseDocument([]byte(ok), "test"); err != nil {
		t.Errorf("ordinary names were refused: %v", err)
	}
}

// A marker's selection is the clone's own text, and it is printed in the
// pinned-clones listing and in the resolution's reason; one that cannot print
// is refused when the marker is read, shown escaped.
func TestAMarkerSelectionThatCannotPrintIsRefused(t *testing.T) {
	for name, r := range breakers {
		for _, key := range []string{"for", "project"} {
			dir := t.TempDir()
			body := `{"` + key + `":"acme` + jsonEscape(r) + `FORGED"}`
			if err := os.WriteFile(filepath.Join(dir, MarkerName), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			sub := filepath.Join(dir, "sub")
			if err := os.Mkdir(sub, 0o755); err != nil {
				t.Fatal(err)
			}
			for via, read := range map[string]func() (*Marker, error){
				"ReadMarkerAt": func() (*Marker, error) { return ReadMarkerAt(dir) },
				"FindMarker":   func() (*Marker, error) { return FindMarker(sub) },
			} {
				m, err := read()
				if err == nil || m != nil || !strings.Contains(err.Error(), "not printable") || !strings.Contains(err.Error(), `"`+key+`"`) {
					t.Errorf("%s %s via %s: %v, %v", name, key, via, m, err)
					continue
				}
				assertShown(t, name+" marker "+key, err.Error())
			}
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, MarkerName), []byte(`{"for":"acme"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if m, err := ReadMarkerAt(dir); err != nil || m == nil || m.Name() != "acme" {
		t.Errorf("an ordinary marker: %v, %v", m, err)
	}
}

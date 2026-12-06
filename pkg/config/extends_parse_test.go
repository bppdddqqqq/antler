package config

import (
	"strings"
	"testing"
)

const extendsSources = `"sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}}`

func doc32(orgs string) []byte {
	return []byte(`{"schema":"3.2","name":"p",` + extendsSources + `,"organisations":{` + orgs + `}}`)
}

func TestExtendsIsReadAtThreeTwo(t *testing.T) {
	d, err := parseDocument(doc32(`"company":{"roles":{"issues":"s"}},"backend":{"extends":"company"}`), "t")
	if err != nil {
		t.Fatal(err)
	}
	b := d.Organisations["backend"]
	if b.Extends != "company" || !b.Declares() {
		t.Fatalf("backend = %+v; want extends company and a declaration, not an overlay", b)
	}
}

// Review Focus 3.
func TestExtendsIsReadOnlyFromItsExactKeyAtThreeTwo(t *testing.T) {
	for _, tc := range []struct{ doc, want string }{
		{`{"schema":"3.1","name":"p",` + extendsSources + `,"organisations":{"o":{"roles":{"issues":"s"},"extends":"x"}}}`,
			"organisations.o.extends"}, // unknown at a minor this antler knows
		{string(doc32(`"o":{"roles":{"issues":"s"},"Extends":"x"}`)), `"extends"`},             // case variant
		{string(doc32(`"o":{"roles":{"issues":"s"},"extends":"x","extends":"y"}`)), "extends"}, // duplicate
		{`{"schema":"` + higherMinor() + `","name":"p",` + extendsSources +
			`,"organisations":{"o":{"roles":{"issues":"s"},"EXTENDS":"x"}}}`, `"extends"`}, // no leniency for a variant
	} {
		if _, err := parseDocument([]byte(tc.doc), "t"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to name %s", tc.doc, err, tc.want)
		}
	}
	// An integer profile is lenient: ignored with the Phase 1 warning, so it inherits nothing.
	d, err := parseDocument([]byte(`{"schema":3,"name":"p",`+extendsSources+
		`,"organisations":{"o":{"roles":{"issues":"s"},"extends":"x"}}}`), "t")
	if err != nil {
		t.Fatal(err)
	}
	if d.Organisations["o"].Extends != "" || len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "organisations.o.extends") {
		t.Errorf("legacy: extends %q, warnings %q", d.Organisations["o"].Extends, d.Warnings)
	}
}

func TestTheValueOfExtendsIsChecked(t *testing.T) {
	for _, tc := range []struct{ value, want string }{
		{`3`, "not a string"},
		{`""`, "names no organisation"},
		{`"o"`, "extends itself"},
		{`"org:company"`, "names an organisation; write \"company\""},
		{`"project:x"`, "names an organisation"},
		{`"a\nb"`, "not printable"},
		// No organisation can be called this (final review 11), so
		// extending one is refused where the name itself would be.
		{`"a|b"`, `holds a "|"`},
		// A bare qualifier names nothing: the empty-value refusal, never
		// `write ""` (final review 9).
		{`"org:"`, "names no organisation; remove it or name the organisation"},
		{`"project:"`, "names no organisation; remove it or name the organisation"},
	} {
		_, err := parseDocument(doc32(`"o":{"roles":{"issues":"s"},"extends":`+tc.value+`}`), "t")
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.value, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), `"o"`)):
			t.Errorf("%s: err = %v, want it to name organisation \"o\" and say %q", tc.value, err, tc.want)
		}
	}
}

// Ruling 2: extends alone declares; neither roles, extends nor defaults is still refused.
func TestAnExtendsOnlyEntryIsADeclarationAndAnEmptyEntryIsRefused(t *testing.T) {
	if _, err := parseDocument(doc32(`"o":{"extends":"company"}`), "t"); err != nil {
		t.Fatal(err)
	}
	_, err := parseDocument(doc32(`"o":{}`), "t")
	if err == nil || !strings.Contains(err.Error(), "declares neither roles, extends nor defaults") {
		t.Fatalf("%v", err)
	}
}

// An extends-only declaration may carry trace; an overlay still may not.
func TestAnExtendsOnlyDeclarationMayDeclareTrace(t *testing.T) {
	d, err := parseDocument(doc32(`"o":{"extends":"company","trace":"tracked"}`), "t")
	if err != nil || d.Organisations["o"].Trace != TraceTracked {
		t.Fatalf("%v %+v", err, d)
	}
}

// Final review 11: an organisation's name reaches install.sh's and
// doctor.sh's |-separated lines as the pid field (org-<name>@<market>), so a
// "|" in it would forge a field there. Refused at parse, wherever the name
// is declared or named as an organisation.
func TestAnOrganisationNameHoldingAPipeIsRefused(t *testing.T) {
	for _, tc := range []struct{ doc, want string }{
		{string(doc32(`"a|b":{"roles":{"issues":"s"}}`)), `organisation "a|b" holds a "|"`},
		{`{"schema":"3.2","name":"p",` + extendsSources + `,"organisations":{"o":{"roles":{"issues":"s"}}},` +
			`"projects":{"x":{"organisation":"o|p"}}}`, `project "x" names organisation "o|p", which holds a "|"`},
	} {
		if _, err := parseDocument([]byte(tc.doc), "t"); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.doc, err, tc.want)
		}
	}
	// A source's or a project's own name is not printed into those lines,
	// and stays as legal as it was.
	if _, err := parseDocument([]byte(`{"schema":"3.2","name":"p","sources":{"s|t":{"kind":"jira","host":"h.invalid"}},`+
		`"organisations":{"o":{"roles":{"issues":"s|t"}}}}`), "t"); err != nil {
		t.Errorf("a source name holding a | is refused: %v", err)
	}
}

// Final review 10: an integer-schema profile ignores extends (Phase 1's
// warning), so an entry carrying only extends is judged without it -- and
// the refusal says that is why, rather than claiming it declares no
// extends at all.
func TestAnExtendsOnlyEntryAtAnIntegerSchemaSaysExtendsIsIgnored(t *testing.T) {
	for _, schema := range []string{`3`, `2`} {
		_, err := parseDocument([]byte(`{"schema":`+schema+`,"name":"p",`+extendsSources+
			`,"organisations":{"o":{"extends":"company"}}}`), "t")
		want := `organisation "o" declares neither roles nor defaults, and its extends is ignored at schema ` + schema +
			`, which predates it; declare "schema": "3.2" to use extends`
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("schema %s: err = %v, want %q", schema, err, want)
		}
	}
	// Nothing at all is still the old refusal.
	_, err := parseDocument([]byte(`{"schema":3,"name":"p",`+extendsSources+`,"organisations":{"o":{}}}`), "t")
	if err == nil || !strings.Contains(err.Error(), "declares neither roles, extends nor defaults") {
		t.Errorf("empty entry: %v", err)
	}
}

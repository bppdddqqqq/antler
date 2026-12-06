package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTraceIsReadFromAThreeOneProfile(t *testing.T) {
	d, err := parseDocument([]byte(`{"schema":"3.1","name":"p",
	  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
	  "organisations":{"o":{"roles":{"issues":"s"},"trace":"tracked"}}}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Organisations["o"].Trace; got != TraceTracked {
		t.Errorf("trace = %q", got)
	}
}

func TestTraceAtThreeZeroIsAnUnknownKey(t *testing.T) {
	_, err := parseDocument([]byte(`{"schema":"3.0","name":"p",
	  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
	  "organisations":{"o":{"roles":{"issues":"s"},"trace":"tracked"}}}`), "test")
	if err == nil || !strings.Contains(err.Error(), "organisations.o.trace") {
		t.Fatalf("%v", err)
	}
}

// A legacy integer profile is lenient (Phase 1 ruling 1): the key is
// ignored with a warning, which reads as none -- failing safe.
func TestAnIntegerProfilesTraceIsIgnoredAndReadsAsNone(t *testing.T) {
	d, err := parseDocument([]byte(`{"schema":3,"name":"p",
	  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
	  "organisations":{"o":{"roles":{"issues":"s"},"trace":"tracked"}}}`), "test")
	if err != nil {
		t.Fatalf("a legacy profile carrying trace was refused: %v", err)
	}
	if len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "organisations.o.trace") {
		t.Fatalf("warnings = %q, want one naming organisations.o.trace", d.Warnings)
	}
	c := BuildCatalog([]*Document{d})
	if got := c.TraceOf([]string{"o"}); got != TraceNone {
		t.Errorf("TraceOf = %q, want %q: an ignored key must not opt in", got, TraceNone)
	}
}

func TestTraceTakesOnlyNoneOrTracked(t *testing.T) {
	doc := func(trace string) string {
		return `{"schema":"3.1","name":"p",
		  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
		  "organisations":{"o":{"roles":{"issues":"s"},"trace":"` + trace + `"}}}`
	}
	for _, ok := range []string{"", TraceNone, TraceTracked} {
		if _, err := parseDocument([]byte(doc(ok)), "test"); err != nil {
			t.Errorf("trace %q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"public", "TRACKED"} {
		_, err := parseDocument([]byte(doc(bad)), "test")
		if err == nil {
			t.Errorf("trace %q loaded", bad)
			continue
		}
		for _, want := range []string{`organisation "o"`, `"none"`, `"tracked"`, `"` + bad + `"`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("refusal of %q does not name %s: %v", bad, want, err)
			}
		}
	}
}

// Review Focus addendum: a fields overlay is what `antler fields import`
// distributes; if it could carry trace, a fragment would opt an
// organisation in.
func TestAnOverlayMayNotDeclareTrace(t *testing.T) {
	_, err := parseDocument([]byte(`{"schema":"3.1","name":"p",
	  "organisations":{"o":{"defaults":{},"trace":"tracked"}}}`), "test")
	want := `organisation "o": trace is declared where its roles are; an overlay may not set it`
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want it to contain %q", err, want)
	}
}

func TestTheStrictestBoundOrganisationWins(t *testing.T) {
	c := catalogFrom(t, `{"schema":"3.1","name":"p",
	  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
	  "organisations":{
	    "a":{"roles":{"issues":"s"},"trace":"tracked"},
	    "b":{"roles":{"issues":"s"},"trace":"none"},
	    "c":{"roles":{"issues":"s"}}}}`)
	for _, tc := range []struct {
		orgs []string
		want string
	}{
		{[]string{"a"}, TraceTracked},
		{[]string{"a", "b"}, TraceNone},
		{[]string{"a", "c"}, TraceNone},
		{[]string{"a", "missing"}, TraceNone},
		{[]string{}, TraceNone},
		{nil, TraceNone},
	} {
		if got := c.TraceOf(tc.orgs); got != tc.want {
			t.Errorf("TraceOf(%q) = %q, want %q", tc.orgs, got, tc.want)
		}
	}
}

func TestALaterFullDeclarationDecidesTrace(t *testing.T) {
	c := catalogFrom(t,
		`{"schema":"3.1","name":"one",
		  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
		  "organisations":{"o":{"roles":{"issues":"s"},"trace":"tracked"}}}`,
		`{"schema":"3.1","name":"two",
		  "organisations":{"o":{"roles":{"issues":"s"}}}}`)
	if got := c.TraceOf([]string{"o"}); got != TraceNone {
		t.Errorf("TraceOf = %q, want %q: a later declaration wins whole", got, TraceNone)
	}
}

func TestTraceForReadsAProjectsOrganisationOrTheOrganisation(t *testing.T) {
	c := catalogFrom(t, `{"schema":"3.1","name":"p",
	  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
	  "organisations":{
	    "a":{"roles":{"issues":"s"},"trace":"tracked"},
	    "b":{"roles":{"issues":"s"}}},
	  "projects":{"pa":{"organisation":"a"},"pb":{"organisation":"b"}}}`)
	for _, tc := range []struct{ project, org, want string }{
		{"pa", "", TraceTracked},
		{"pb", "", TraceNone},
		// A project decides: the organisation argument is not consulted.
		{"pb", "a", TraceNone},
		{"", "a", TraceTracked},
		{"", "b", TraceNone},
		{"", "", TraceNone},
		{"missing", "", TraceNone},
	} {
		if got := c.TraceFor(tc.project, tc.org); got != tc.want {
			t.Errorf("TraceFor(%q, %q) = %q, want %q", tc.project, tc.org, got, tc.want)
		}
	}
}

// Go's decoder folds case, so a case variant the key walk only WARNS about
// would still be decoded: at a higher minor, "Trace" was "ignored" and read
// as tracked, even over an explicit "trace": "none". Refused, never tracked.
func TestACaseVariantOfTraceIsRefusedAtAHigherMinor(t *testing.T) {
	for _, doc := range []string{
		`{"schema":"` + higherMinor() + `","name":"p",
		  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
		  "organisations":{"o":{"roles":{"issues":"s"},"Trace":"tracked"}}}`,
		`{"schema":"` + higherMinor() + `","name":"p",
		  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
		  "organisations":{"o":{"roles":{"issues":"s"},"trace":"none","TRACE":"tracked"}}}`,
	} {
		d, err := parseDocument([]byte(doc), "test")
		if err == nil {
			t.Errorf("loaded with trace %q:\n%s", d.Organisations["o"].Trace, doc)
			continue
		}
		for _, want := range []string{"organisations.o.", "case-sensitive", `"trace"`} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("refusal does not name %s: %v", want, err)
			}
		}
	}
}

// The second line behind the key walk's case refusal: the decoder itself
// never fills Trace, whatever the spelling, so only readOrgStrings can.
func TestTheDecoderNeverFillsTrace(t *testing.T) {
	var o Organisation
	if err := json.Unmarshal([]byte(`{"trace":"tracked","Trace":"tracked"}`), &o); err != nil {
		t.Fatal(err)
	}
	if o.Trace != "" {
		t.Errorf("the decoder filled Trace = %q; only the exact raw key may", o.Trace)
	}
}

func TestATraceThatIsNotAStringIsRefused(t *testing.T) {
	_, err := parseDocument([]byte(`{"schema":"3.1","name":"p",
	  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
	  "organisations":{"o":{"roles":{"issues":"s"},"trace":true}}}`), "test")
	if err == nil || !strings.Contains(err.Error(), `organisation "o": trace true is not a string`) {
		t.Fatalf("err = %v", err)
	}
}

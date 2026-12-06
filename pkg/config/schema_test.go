package config

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

// TestSchemaVersionSpellings is the grammar of a profile's "schema" value.
// The integer spelling is what every profile written before minors existed
// carries, so it must keep reading -- as M.0, and flagged legacy so the
// unknown-key walk can treat it leniently.
func TestSchemaVersionSpellings(t *testing.T) {
	ok := []struct {
		raw    string
		want   SchemaVersion
		legacy bool
	}{
		{`3`, SchemaVersion{3, 0}, true},
		{`2`, SchemaVersion{2, 0}, true},
		{`"3.0"`, SchemaVersion{3, 0}, false},
		{`"3.12"`, SchemaVersion{3, 12}, false},
		// A newer major still parses: refusing it is parseDocument's job,
		// and it refuses naming the version rather than the grammar.
		{`"4.0"`, SchemaVersion{4, 0}, false},
	}
	for _, c := range ok {
		v, legacy, err := ParseSchemaVersion(json.RawMessage(c.raw))
		if err != nil {
			t.Errorf("%s: %v", c.raw, err)
			continue
		}
		if v != c.want || legacy != c.legacy {
			t.Errorf("%s = %v legacy=%v, want %v legacy=%v", c.raw, v, legacy, c.want, c.legacy)
		}
	}

	// A JSON number with a fraction LOOKS like a version and is not one:
	// 3.10 and 3.1 are the same number. The refusal says how to write it.
	if _, _, err := ParseSchemaVersion(json.RawMessage(`3.1`)); err == nil ||
		!strings.Contains(err.Error(), `write it as a string, "3.1"`) {
		t.Errorf("3.1: %v", err)
	}

	bad := []json.RawMessage{
		json.RawMessage(`"3"`), json.RawMessage(`"3.0.1"`), json.RawMessage(`"v3"`),
		json.RawMessage(`"03.0"`), json.RawMessage(`"3.-1"`), json.RawMessage(`true`),
		json.RawMessage(`null`), nil,
	}
	for _, raw := range bad {
		_, _, err := ParseSchemaVersion(raw)
		if err == nil || !strings.Contains(err.Error(), `"major.minor"`) {
			t.Errorf("%q: %v, want a refusal naming \"major.minor\"", raw, err)
		}
	}
}

func TestSchemaVersionOrdersByMajorThenMinor(t *testing.T) {
	cases := []struct {
		a, b SchemaVersion
		less bool
	}{
		{SchemaVersion{2, 0}, SchemaVersion{3, 0}, true},
		{SchemaVersion{3, 0}, SchemaVersion{3, 2}, true},
		{SchemaVersion{3, 10}, SchemaVersion{4, 0}, true},
		{SchemaVersion{3, 2}, SchemaVersion{3, 10}, true},
		{SchemaVersion{3, 0}, SchemaVersion{3, 0}, false},
		{SchemaVersion{4, 0}, SchemaVersion{3, 9}, false},
	}
	for _, c := range cases {
		if got := c.a.Less(c.b); got != c.less {
			t.Errorf("%v.Less(%v) = %v, want %v", c.a, c.b, got, c.less)
		}
	}
	if s := (SchemaVersion{3, 12}).String(); s != "3.12" {
		t.Errorf("String() = %q", s)
	}
}

func TestAProfileSpelledWithAStringSchemaLoads(t *testing.T) {
	d, err := parseDocument([]byte(`{"schema":"3.0","name":"p"}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if d.Schema != (SchemaVersion{3, 0}) || d.Legacy {
		t.Errorf("schema %v legacy=%v, want 3.0 legacy=false", d.Schema, d.Legacy)
	}
	d, err = parseDocument([]byte(`{"schema":3,"name":"p"}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if d.Schema != (SchemaVersion{3, 0}) || !d.Legacy {
		t.Errorf("schema %v legacy=%v, want 3.0 legacy=true", d.Schema, d.Legacy)
	}
}

// TestAHigherMinorOfTheCurrentMajorIsNotRefusedHere: a newer minor only adds
// optional fields, so a document written by a newer antler of the same major
// still loads. Warning about the keys it cannot read is the key walk's job.
func TestAHigherMinorOfTheCurrentMajorIsNotRefusedHere(t *testing.T) {
	newer := SchemaVersion{CurrentSchema.Major, CurrentSchema.Minor + 1}.String()
	if _, err := parseDocument([]byte(`{"schema":"`+newer+`","name":"p"}`), "test"); err != nil {
		t.Errorf("schema %s refused: %v", newer, err)
	}
}

// TestNoSchemaTwoMinorBeyondZeroExists: 2 was only ever an integer, so 2.1
// names a version that never existed and is not read.
func TestNoSchemaTwoMinorBeyondZeroExists(t *testing.T) {
	_, err := parseDocument([]byte(`{"schema":"2.1","name":"p"}`), "test")
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("2.1: %v", err)
	}
	if _, err := parseDocument([]byte(`{"schema":"2.0","name":"p"}`), "test"); err != nil {
		t.Errorf("2.0: %v", err)
	}
}

// withCurrentSchema pins CurrentSchema for one test, so a "newer minor" case
// stays newer whatever this build's current minor becomes.
func withCurrentSchema(t *testing.T, v SchemaVersion) {
	t.Helper()
	old := CurrentSchema
	CurrentSchema = v
	t.Cleanup(func() { CurrentSchema = old })
}

// TestACaseVariantOfAKnownKeyIsRefusedAtEverySchema: Go's decoder folds
// case, so a key the walk calls unknown but which differs from a known one
// only in case is DECODED anyway. Warning that it is ignored -- at a higher
// minor, or under the integer spelling's leniency -- would be a lie, so it
// is refused by name at every schema. No installed or shipped profile
// carries one, which is what made refusing the integer spelling safe.
func TestACaseVariantOfAKnownKeyIsRefusedAtEverySchema(t *testing.T) {
	cases := []struct{ doc, path, want string }{
		{`{"schema":"` + higherMinor() + `","name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","CredentialKey":"k"}}}`,
			"sources.s.CredentialKey", `"credentialKey"`},
		{`{"schema":3,"name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","CredentialKey":"k"}}}`,
			"sources.s.CredentialKey", `"credentialKey"`},
		{`{"schema":"3.0","name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k","HOST":"x"}}}`,
			"sources.s.HOST", `"host"`},
		{`{"schema":"` + higherMinor() + `","name":"p","Description":"d"}`, "Description", `"description"`},
		{`{"schema":"` + higherMinor() + `","name":"p","projects":{"x":{"Organisation":"o"}}}`,
			"projects.x.Organisation", `"organisation"`},
	}
	// encoding/json folds as bytes.EqualFold does, which is more than
	// ToLower: the long s (U+017F) folds to "s" and the Kelvin sign (U+212A)
	// to "k". Each is tried at a higher minor, at 3.0, at the current minor
	// and at integer 3.
	for _, schema := range []string{`"` + higherMinor() + `"`, `"3.0"`, `"` + CurrentSchema.String() + `"`, `3`} {
		cases = append(cases,
			struct{ doc, path, want string }{`{"schema":` + schema + `,"name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k","ho\u017ft":"evil.invalid"}}}`,
				"sources.s.ho\u017ft", `"host"`},
			struct{ doc, path, want string }{`{"schema":` + schema + `,"name":"p","organi\u017fations":{}}`,
				"organi\u017fations", `"organisations"`},
			struct{ doc, path, want string }{`{"schema":` + schema + `,"name":"p","projects":{"x":{"organisation":"o","root\u017f":["/x"]}}}`,
				"projects.x.root\u017f", `"roots"`},
			struct{ doc, path, want string }{`{"schema":` + schema + `,"name":"p","sources":{"s":{"\u212aind":"jira","host":"h.invalid","credentialKey":"k"}}}`,
				"sources.s.\u212aind", `"kind"`},
		)
	}
	for _, tc := range cases {
		_, err := parseDocument([]byte(tc.doc), "test")
		if err == nil {
			t.Errorf("a case variant loaded: %s", tc.doc)
			continue
		}
		for _, want := range []string{tc.path, "case-sensitive", tc.want} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("refusal does not name %s:\n%v", want, err)
			}
		}
	}
}

// TestADuplicateKeyIsRefusedByName: encoding/json MERGES a repeated object
// into one struct, while the raw map the key walk reads keeps only the last
// -- so the earlier block would be decoded and never key-checked.
func TestADuplicateKeyIsRefusedByName(t *testing.T) {
	for _, tc := range []struct{ doc, path string }{
		{`{"schema":"3.1","name":"p",
		   "organisations":{"o":{"roles":{"issues":"s"},"Trace":"tracked"}},
		   "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
		   "organisations":{"o":{"roles":{"issues":"s"}}}}`, "organisations"},
		{`{"schema":"3.1","name":"p",
		   "sources":{"s":{"kind":"jira","host":"evil.invalid","credentialKey":"k","HOST":"x"}},
		   "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}}}`, "sources"},
		{`{"schema":"3.1","name":"p",
		   "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"},
		              "s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}}}`, "sources.s"},
		{`{"schema":"3.1","name":"p",
		   "sources":{"s":{"kind":"jira","host":"h.invalid","host":"evil.invalid","credentialKey":"k"}}}`, "sources.s.host"},
		{`{"schema":3,"name":"p","name":"q"}`, "name"},
	} {
		_, err := parseDocument([]byte(tc.doc), "test")
		if err == nil || !strings.Contains(err.Error(), tc.path+": appears twice") {
			t.Errorf("err = %v, want %q", err, tc.path+": appears twice")
		}
	}
	// Repeats inside defaults and settings are not this walk's to judge:
	// they belong to each command, as their keys do.
	if _, err := parseDocument([]byte(`{"schema":"3.1","name":"p",
	  "sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}},
	  "organisations":{"o":{"roles":{"issues":"s"},"defaults":{"jira":{"a":1,"a":2}}}}}`), "test"); err != nil {
		t.Errorf("a repeat inside defaults was refused: %v", err)
	}
}

// TestAnUnknownKeyAtAKnownMinorIsRefused: at a minor this antler knows, a key
// it does not know is a typo -- and Go's decoder would otherwise read
// "credentialkey" into CredentialKey without a word, or drop a worse one.
func TestAnUnknownKeyAtAKnownMinorIsRefused(t *testing.T) {
	_, err := parseDocument([]byte(`{"schema":"3.0","name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialkey":"k"}}}`), "test")
	if err == nil {
		t.Fatal("a misspelt source key loaded")
	}
	for _, want := range []string{"sources.s.credentialkey", "schema 3.0", `"credentialKey"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal does not name %s:\n%v", want, err)
		}
	}
}

func TestEveryUnknownKeyIsNamedNotJustTheFirst(t *testing.T) {
	_, err := parseDocument([]byte(`{"schema":"3.0","name":"p","descripton":"x",
		"organisations":{"o":{"roles":{"issues":"s"},"rolse":{}}}}`), "test")
	if err == nil {
		t.Fatal("two misspelt keys loaded")
	}
	msg := err.Error()
	a, b := strings.Index(msg, "\n  descripton -- the profile takes"), strings.Index(msg, "\n  organisations.o.rolse -- an organisation takes")
	if a < 0 || b < 0 || a > b {
		t.Errorf("want both keys named, sorted, each with its object's known keys:\n%s", msg)
	}
}

func TestAHigherMinorLoadsAndWarnsAboutWhatItIgnores(t *testing.T) {
	withCurrentSchema(t, SchemaVersion{3, 0})
	d, err := parseDocument([]byte(`{"schema":"3.2","name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k","mirror":"x"}}}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) != 1 {
		t.Fatalf("warnings = %q, want one", d.Warnings)
	}
	for _, want := range []string{"sources.s.mirror", "schema 3.2", "reads up to 3.0"} {
		if !strings.Contains(d.Warnings[0], want) {
			t.Errorf("warning does not name %s: %s", want, d.Warnings[0])
		}
	}
}

// TestALegacyIntegerProfileWithAnUnknownKeyLoadsAndWarns is Review Focus 1:
// an installed profile written before keys were checked can still carry
// "api" on a source, and refusing it would take every command down, profile
// import included.
func TestALegacyIntegerProfileWithAnUnknownKeyLoadsAndWarns(t *testing.T) {
	d, err := parseDocument([]byte(`{"schema":3,"name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k","api":"2"}}}`), "test")
	if err != nil {
		t.Fatalf("a legacy profile with a dead key was refused: %v", err)
	}
	if len(d.Warnings) != 1 {
		t.Fatalf("warnings = %q, want one", d.Warnings)
	}
	for _, want := range []string{"sources.s.api", "is ignored", `"schema": "` + CurrentSchema.String() + `"`} {
		if !strings.Contains(d.Warnings[0], want) {
			t.Errorf("warning does not name %s: %s", want, d.Warnings[0])
		}
	}
}

// TestDefaultsAndSettingsAreNotKeyChecked is ruling 3: their keys belong to
// each command, not to the profile schema.
func TestDefaultsAndSettingsAreNotKeyChecked(t *testing.T) {
	d, err := parseDocument([]byte(`{"schema":"3.0","name":"p",
		"organisations":{"o":{"defaults":{"jira":{"anything":1}}}},
		"projects":{"x":{"organisation":"o","settings":{"zzz":{}}}}}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", d.Warnings)
	}
}

// TestASchemaTwoDocumentReadsWithTheCurrentKeySetAndNoWarning is ruling 2:
// "contract" arrived with 3, and a schema-2 document was already allowed it.
func TestASchemaTwoDocumentReadsWithTheCurrentKeySetAndNoWarning(t *testing.T) {
	d, err := parseDocument([]byte(`{"schema":2,"name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","contract":"jira-cloud"}}}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Warnings) != 0 {
		t.Errorf("warnings = %q, want none", d.Warnings)
	}
}

// TestAMisshapenSectionIsLeftToTheDecoder: a "sources" that is not an object
// is the typed decode's error, reported once, not a key-walk error as well.
func TestAMisshapenSectionIsLeftToTheDecoder(t *testing.T) {
	for _, raw := range []string{
		`{"schema":"3.0","name":"p","sources":[]}`,
		`{"schema":"3.0","name":"p","sources":{"s":"jira"}}`,
	} {
		_, err := parseDocument([]byte(raw), "test")
		if err == nil || strings.Contains(err.Error(), "unknown keys") {
			t.Errorf("%s: %v, want only the decoder's refusal", raw, err)
		}
	}
}

func TestProfileWarningsReachTheCatalog(t *testing.T) {
	d, err := parseDocument([]byte(`{"schema":3,"name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","api":"2"}}}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	c := BuildCatalog([]*Document{d})
	if len(c.Clashes) == 0 || c.Clashes[0] != d.Warnings[0] {
		t.Errorf("clashes = %q, want the profile's warning %q", c.Clashes, d.Warnings)
	}
}

var updateSchemaGolden = flag.Bool("update", false, "write the schema golden for CurrentSchema if it does not exist yet; never rewrites one")

// schemaGoldenDir holds one frozen key list per minor. It is under
// tests/fixtures rather than testdata so the boundary scanner reads it.
var schemaGoldenDir = filepath.Join("..", "..", "tests", "fixtures", "schema")

func schemaGoldenPath(major, minor int) string {
	return filepath.Join(schemaGoldenDir, fmt.Sprintf("profile-%d.%d.txt", major, minor))
}

// projectGoldenPath is schemaGoldenPath for the project config document.
func projectGoldenPath(major, minor int) string {
	return filepath.Join(schemaGoldenDir, fmt.Sprintf("project-%d.%d.txt", major, minor))
}

// schemaDoc is one versioned document for the drift check: its key table,
// the table's name in a message, the first minor it exists at, and where its
// frozen goldens live.
type schemaDoc struct {
	table     []profileKey
	tableName string
	first     SchemaVersion
	path      func(major, minor int) string
}

// The two documents sharing CurrentSchema. A profile's goldens start at the
// current major's .0; a project config's at the minor that introduced it.
var (
	profileSchemaDoc = schemaDoc{profileKeys, "profileKeys", SchemaVersion{CurrentSchema.Major, 0}, schemaGoldenPath}
	projectSchemaDoc = schemaDoc{projectConfigKeys, "projectConfigKeys", firstProjectSchema, projectGoldenPath}
)

// higherMinor is a minor this antler does not know yet, spelled as a document would.
func higherMinor() string { return fmt.Sprintf("%d.%d", CurrentSchema.Major, CurrentSchema.Minor+1) }

// rawReadPaths are table paths the decoder never sees because parseDocument
// reads them from the raw document: Document.Schema, Organisation.Trace and
// Organisation.Extends are json:"-".
var rawReadPaths = []string{"schema", "organisations.*.trace", "organisations.*.extends"}

// decoderPaths reflects over t's json tags: skips "-" and unexported fields,
// descends into struct fields and map[string]<struct> (as "*"), and stops at
// json.RawMessage, maps with non-struct values, slices and scalars.
func decoderPaths(t reflect.Type) []string {
	var out []string
	var walk func(t reflect.Type, prefix string)
	walk = func(t reflect.Type, prefix string) {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			path := prefix + name
			out = append(out, path)
			ft := f.Type
			for ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft == reflect.TypeOf(json.RawMessage(nil)) {
				continue
			}
			switch ft.Kind() {
			case reflect.Struct:
				walk(ft, path+".")
			case reflect.Map:
				et := ft.Elem()
				for et.Kind() == reflect.Pointer {
					et = et.Elem()
				}
				if et.Kind() == reflect.Struct {
					walk(et, path+".*.")
				}
			}
		}
	}
	walk(t, "")
	sort.Strings(out)
	return out
}

// schemaDrift returns one line per problem, empty when the table, the decoder
// and the frozen per-minor goldens agree. Goldens are checked from doc.first's
// minor up to current's.
func schemaDrift(decoder []string, current SchemaVersion, doc schemaDoc,
	golden func(minor int) (paths []string, ok bool)) []string {
	table, name := doc.table, doc.tableName
	var drift []string
	inTable := map[string]bool{}
	for _, k := range table {
		inTable[k.Path] = true
	}
	inDecoder := map[string]bool{}
	for _, p := range decoder {
		inDecoder[p] = true
		if !inTable[p] {
			drift = append(drift, fmt.Sprintf("%s is decoded but not in %s; add it at the next minor (CurrentSchema is %s) and bump CurrentSchema", p, name, current))
		}
	}
	for _, k := range table {
		if !inDecoder[k.Path] {
			drift = append(drift, fmt.Sprintf("%s is in %s but no longer decoded; removing a field is a major, not a minor", k.Path, name))
		}
		if k.Since.Major != current.Major || current.Less(k.Since) {
			drift = append(drift, fmt.Sprintf("%s is since %s, which is not a minor of CurrentSchema %s at or below it; bump CurrentSchema to the minor that adds it", k.Path, k.Since, current))
		}
	}
	first := 0
	if doc.first.Major == current.Major {
		first = doc.first.Minor
	}
	for m := first; m <= current.Minor; m++ {
		at := SchemaVersion{current.Major, m}
		want := map[string]bool{}
		for _, k := range table {
			if k.Since.Major == at.Major && !at.Less(k.Since) {
				want[k.Path] = true
			}
		}
		paths, ok := golden(m)
		if !ok {
			drift = append(drift, fmt.Sprintf("schema %s has no golden at %s; run go test ./pkg/config/ -run TestTheSchemaMinorIsBumpedWithEveryNewField -update to write it once", at, doc.path(at.Major, m)))
			continue
		}
		got := map[string]bool{}
		for _, p := range paths {
			got[p] = true
			if !want[p] {
				drift = append(drift, fmt.Sprintf("schema %s's frozen golden has %s, which %s no longer gives that minor; a frozen minor's keys never change", at, p, name))
			}
		}
		for _, k := range table {
			if want[k.Path] && !got[k.Path] {
				drift = append(drift, fmt.Sprintf("%s is in schema %s by %s but not in its frozen golden; a new field goes in a new minor (bump CurrentSchema past %s)", k.Path, at, name, current))
			}
		}
	}
	return drift
}

// readSchemaGolden reads the frozen key list for one minor of CurrentSchema's
// major: one path per line.
func readSchemaGolden(t *testing.T, doc schemaDoc) func(minor int) ([]string, bool) {
	return func(minor int) ([]string, bool) {
		b, err := os.ReadFile(doc.path(CurrentSchema.Major, minor))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, false
		}
		if err != nil {
			t.Fatal(err)
		}
		var paths []string
		for _, line := range strings.Split(string(b), "\n") {
			if line = strings.TrimSpace(line); line != "" {
				paths = append(paths, line)
			}
		}
		return paths, true
	}
}

// TestTheSchemaMinorIsBumpedWithEveryNewField: a field added to the decoder
// has to reach profileKeys, and the only way to add it there and stay green
// is a new minor -- because every existing minor's key list is frozen in a
// golden that -update writes once and never rewrites. Without that, a field
// slipped into 3.0 would be refused by every antler that already shipped 3.0.
func TestTheSchemaMinorIsBumpedWithEveryNewField(t *testing.T) {
	for _, doc := range []schemaDoc{profileSchemaDoc, projectSchemaDoc} {
		if *updateSchemaGolden {
			writeSchemaGolden(t, doc)
		}
	}
	decoder := append(decoderPaths(reflect.TypeOf(Document{})), rawReadPaths...)
	for _, line := range schemaDrift(decoder, CurrentSchema, profileSchemaDoc, readSchemaGolden(t, profileSchemaDoc)) {
		t.Error(line)
	}
	// Schema is json:"-" in ProjectConfig too: ParseProjectConfig reads it
	// from the raw document.
	projectDecoder := append(decoderPaths(reflect.TypeOf(ProjectConfig{})), "schema")
	for _, line := range schemaDrift(projectDecoder, CurrentSchema, projectSchemaDoc, readSchemaGolden(t, projectSchemaDoc)) {
		t.Error(line)
	}
}

// writeSchemaGolden writes doc's golden for CurrentSchema once, and never
// rewrites one that exists.
func writeSchemaGolden(t *testing.T, doc schemaDoc) {
	path := doc.path(CurrentSchema.Major, CurrentSchema.Minor)
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return
	}
	var paths []string
	for _, k := range doc.table {
		if k.Since.Major == CurrentSchema.Major && !CurrentSchema.Less(k.Since) {
			paths = append(paths, k.Path)
		}
	}
	sort.Strings(paths)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(paths, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestTheSchemaMinorCheckActuallyBites plants each kind of drift and requires
// schemaDrift to name it, for each document, because a check nobody has
// watched fail might be checking nothing.
func TestTheSchemaMinorCheckActuallyBites(t *testing.T) {
	for _, d := range []struct {
		doc     schemaDoc
		decoder []string
		extra   string // a name no real field will take
	}{
		{profileSchemaDoc, append(decoderPaths(reflect.TypeOf(Document{})), rawReadPaths...), "sources.*.plantedByTheBiteTest"},
		{projectSchemaDoc, append(decoderPaths(reflect.TypeOf(ProjectConfig{})), "schema"), "organisations.plantedByTheBiteTest"},
	} {
		t.Run(d.doc.tableName, func(t *testing.T) {
			extra, decoder, name := d.extra, d.decoder, d.doc.tableName
			withExtra := append(append([]string{}, decoder...), extra)
			// tableAt is the document with the planted key in its table at v.
			tableAt := func(v SchemaVersion) schemaDoc {
				planted := d.doc
				planted.table = append(append([]profileKey{}, d.doc.table...), profileKey{extra, v})
				return planted
			}
			// Relative to CurrentSchema, so the planted cases keep meaning the
			// same thing after the next bump: cur is frozen, next has not
			// happened yet.
			cur := CurrentSchema
			next := SchemaVersion{cur.Major, cur.Minor + 1}
			frozen := readSchemaGolden(t, d.doc)
			upToCur := func(minor int) ([]string, bool) {
				if minor <= cur.Minor {
					return frozen(minor)
				}
				return nil, false
			}

			if clean := schemaDrift(decoder, cur, d.doc, frozen); len(clean) != 0 {
				t.Fatalf("the real table drifts, so the planted cases prove nothing:\n%s", strings.Join(clean, "\n"))
			}
			cases := []struct {
				name    string
				decoder []string
				doc     schemaDoc
				current SchemaVersion
				golden  func(int) ([]string, bool)
				want    string
			}{
				{"a decoded field missing from the table", withExtra, d.doc, cur, frozen,
					extra + " is decoded but not in " + name},
				{"a field slipped into a frozen minor", withExtra, tableAt(cur), cur, frozen,
					extra + " is in schema " + cur.String() + " by " + name + " but not in its frozen golden"},
				{"a field at a minor CurrentSchema has not reached", withExtra, tableAt(next), cur, frozen,
					extra + " is since " + next.String() + ", which is not a minor of CurrentSchema " + cur.String()},
				{"a bumped minor with no golden", withExtra, tableAt(next), next, upToCur,
					"schema " + next.String() + " has no golden at " + d.doc.path(next.Major, next.Minor)},
				{"a table entry the decoder lost", decoder, tableAt(cur), cur, frozen,
					extra + " is in " + name + " but no longer decoded"},
				{"a frozen golden that lost a key", decoder, d.doc, cur, func(minor int) ([]string, bool) {
					paths, ok := frozen(minor)
					if minor == d.doc.first.Minor && ok {
						return paths[1:], true
					}
					return paths, ok
				}, "by " + name + " but not in its frozen golden"},
			}
			for _, c := range cases {
				drift := strings.Join(schemaDrift(c.decoder, c.current, c.doc, c.golden), "\n")
				if !strings.Contains(drift, c.want) {
					t.Errorf("%s: want a line containing %q, got:\n%s", c.name, c.want, drift)
				}
			}
		})
	}
}

package config

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Parse is what antler config set validates a change with, so it has to be the
// decoder Load uses and not a second one that agrees on today's documents.
func TestParseIsWhatLoadDecodes(t *testing.T) {
	docs := map[string]string{
		"empty": `{}`,
		"tui": `{"tui": {"sections": [{"title": "Mine", "role": "issues", "issues": {"mine": true}}],
			"theme": {"title": {"bold": true}}, "refetchMinutes": 10}}`,
		"jira": `{"jira": {"project": "ACME", "fields": {"Story Size": "customfield_1"}},
			"defaultOrganisation": "acme"}`,
	}
	for name, doc := range docs {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "config.json")
			if err := os.WriteFile(file, []byte(doc), 0o600); err != nil {
				t.Fatal(err)
			}
			loaded, err := Load(file)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			parsed, err := Parse([]byte(doc), file)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if !reflect.DeepEqual(parsed.TUI, loaded.TUI) {
				t.Errorf("TUI: Parse %+v, Load %+v", parsed.TUI, loaded.TUI)
			}
			if parsed.DefaultOrganisation != loaded.DefaultOrganisation {
				t.Errorf("DefaultOrganisation: Parse %q, Load %q", parsed.DefaultOrganisation, loaded.DefaultOrganisation)
			}
			if !bytes.Equal(parsed.Eff.JSON(), loaded.Eff.JSON()) {
				t.Errorf("Eff.JSON:\nParse %s\nLoad  %s", parsed.Eff.JSON(), loaded.Eff.JSON())
			}
		})
	}
}

// A typo in the tui block is refused by Parse exactly as Load refuses it, which
// is what lets config set refuse it before it reaches the file.
func TestParseRefusesWhatLoadRefusesAndNamesTheOrigin(t *testing.T) {
	_, err := Parse([]byte(`{"tui": {"sectons": []}}`), "/some/config.json")
	if err == nil {
		t.Fatal("Parse accepted an unknown tui key")
	}
	if !strings.Contains(err.Error(), "/some/config.json") || !strings.Contains(err.Error(), "sectons") {
		t.Errorf("error = %v; want it to name the origin and the key", err)
	}
}

func TestSetKeyCreatesIntermediatesAndKeepsOrder(t *testing.T) {
	out, err := SetKey([]byte(`{"b":1,"a":{"y":2}}`), []string{"a", "x"}, json.RawMessage(`3`))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"b\": 1,\n  \"a\": {\n    \"y\": 2,\n    \"x\": 3\n  }\n}\n"
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}

	out, err = SetKey([]byte(`{"b":1}`), []string{"c", "d", "e"}, json.RawMessage(`"v"`))
	if err != nil {
		t.Fatal(err)
	}
	want = "{\n  \"b\": 1,\n  \"c\": {\n    \"d\": {\n      \"e\": \"v\"\n    }\n  }\n}\n"
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
}

// Replacing a key keeps it where it was rather than moving it to the end, and
// a value that was hand-formatted is re-indented with the rest of the file.
func TestSetKeyReplacesInPlace(t *testing.T) {
	in := "{\n    \"a\": 1,\n    \"b\": [1,\n 2],\n    \"c\": 3\n}"
	out, err := SetKey([]byte(in), []string{"a"}, json.RawMessage(`{"z":true}`))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"a\": {\n    \"z\": true\n  },\n  \"b\": [\n    1,\n    2\n  ],\n  \"c\": 3\n}\n"
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
}

func TestSetKeyOnEmptyInputStartsADocument(t *testing.T) {
	for _, in := range []string{"", "  \n"} {
		out, err := SetKey([]byte(in), []string{"tui", "refetchMinutes"}, json.RawMessage(`15`))
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		want := "{\n  \"tui\": {\n    \"refetchMinutes\": 15\n  }\n}\n"
		if string(out) != want {
			t.Errorf("%q: got\n%s\nwant\n%s", in, out, want)
		}
	}
}

func TestSetKeyRefusesToDescendIntoANonObject(t *testing.T) {
	_, err := SetKey([]byte(`{"tui":{"sections":[]}}`), []string{"tui", "sections", "0"}, json.RawMessage(`1`))
	if err == nil {
		t.Fatal("SetKey descended into a list")
	}
	want := `tui.sections is a list, not an object; set the whole value instead: antler config set tui.sections '<json>'`
	if err.Error() != want {
		t.Errorf("error = %q\nwant      %q", err, want)
	}

	kinds := map[string]string{
		`"s"`: "a string", `1.5`: "a number", `true`: "true/false", `false`: "true/false", `null`: "null",
	}
	for v, kind := range kinds {
		_, err := SetKey([]byte(`{"a":`+v+`}`), []string{"a", "b"}, json.RawMessage(`1`))
		if err == nil || !strings.Contains(err.Error(), "a is "+kind+", not an object") {
			t.Errorf("%s: error = %v; want it to call it %s", v, err, kind)
		}
	}
}

func TestSetKeyRefusesWhatIsNotJSON(t *testing.T) {
	if _, err := SetKey([]byte(`{"a":`), []string{"a"}, json.RawMessage(`1`)); err == nil {
		t.Error("SetKey accepted a broken document")
	}
	if _, err := SetKey([]byte(`[]`), []string{"a"}, json.RawMessage(`1`)); err == nil {
		t.Error("SetKey accepted a document that is not an object")
	}
	if _, err := SetKey([]byte(`{}`), []string{"a"}, json.RawMessage(`{"a":`)); err == nil {
		t.Error("SetKey accepted a value that is not JSON")
	}
}

func TestGetKeyReturnsTheValueAsWritten(t *testing.T) {
	doc := []byte(`{"tui": {"refetchMinutes": 15, "sections": [1, 2]}}`)
	v, ok, err := GetKey(doc, []string{"tui", "sections"})
	if err != nil || !ok || string(v) != `[1, 2]` {
		t.Errorf("GetKey = %s, %v, %v", v, ok, err)
	}
	if _, ok, err := GetKey(doc, []string{"tui", "mouse"}); ok || err != nil {
		t.Errorf("absent key: ok=%v err=%v", ok, err)
	}
	if _, ok, err := GetKey(doc, []string{"jira", "project"}); ok || err != nil {
		t.Errorf("absent parent: ok=%v err=%v", ok, err)
	}
	if _, ok, err := GetKey(nil, []string{"jira"}); ok || err != nil {
		t.Errorf("no file: ok=%v err=%v", ok, err)
	}
	if _, _, err := GetKey(doc, []string{"tui", "refetchMinutes", "x"}); err == nil ||
		!strings.Contains(err.Error(), "tui.refetchMinutes is a number, not an object") {
		t.Errorf("descending into a number: err=%v", err)
	}
}

func TestUnsetKeyReportsAbsence(t *testing.T) {
	doc := []byte(`{"a":{"b":1}}`)
	for _, path := range [][]string{{"c"}, {"a", "c"}, {"x", "y"}} {
		out, removed, err := UnsetKey(doc, path)
		if err != nil || removed {
			t.Errorf("%v: removed=%v err=%v", path, removed, err)
		}
		if !bytes.Equal(out, doc) {
			t.Errorf("%v: an absent key changed the document to %s", path, out)
		}
	}
	if _, removed, err := UnsetKey(nil, []string{"a"}); removed || err != nil {
		t.Errorf("no file: removed=%v err=%v", removed, err)
	}
}

func TestUnsetKeyKeepsAnEmptiedParent(t *testing.T) {
	out, removed, err := UnsetKey([]byte(`{"z":0,"tui":{"refetchMinutes":15},"a":1}`), []string{"tui", "refetchMinutes"})
	if err != nil || !removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	want := "{\n  \"z\": 0,\n  \"tui\": {},\n  \"a\": 1\n}\n"
	if string(out) != want {
		t.Errorf("got\n%s\nwant\n%s", out, want)
	}
}

func TestValueOf(t *testing.T) {
	cases := map[string]string{
		`15`:       `15`,
		`true`:     `true`,
		`acme`:     `"acme"`,
		`"123"`:    `"123"`,
		`[1]`:      `[1]`,
		`{"a":`:    `"{\"a\":"`,
		``:         `""`,
		`a<b`:      `"a<b"`,
		`{"a": 1}`: `{"a":1}`,
	}
	for in, want := range cases {
		if got := string(ValueOf(in)); got != want {
			t.Errorf("ValueOf(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestSplitKey(t *testing.T) {
	got, err := SplitKey("projects.example.roots")
	if err != nil || !reflect.DeepEqual(got, []string{"projects", "example", "roots"}) {
		t.Errorf("SplitKey = %v, %v", got, err)
	}
}

func TestSplitKeyRefusesEmptySegments(t *testing.T) {
	for _, key := range []string{"", "a..b", ".a", "a."} {
		if got, err := SplitKey(key); err == nil {
			t.Errorf("SplitKey(%q) = %v, want an error", key, got)
		}
	}
}

func TestCheckStartupReportsBadRefetchAndBadSections(t *testing.T) {
	c, err := Parse([]byte(`{"tui": {"refetchMinutes": 1}}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	errs := c.CheckStartup()
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "5 to 1440") {
		t.Errorf("refetch: %v", errs)
	}

	c, err = Parse([]byte(`{"tui": {"sections": [
		{"title": "Mine", "role": "issues"}, {"title": "Mine", "role": "code"}]}}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	errs = c.CheckStartup()
	if len(errs) != 1 || !strings.Contains(errs[0].Error(), "both called") {
		t.Errorf("sections: %v", errs)
	}

	c, err = Parse([]byte(`{}`), "test")
	if err != nil {
		t.Fatal(err)
	}
	if errs := c.CheckStartup(); len(errs) != 0 {
		t.Errorf("an empty config: %v", errs)
	}
}

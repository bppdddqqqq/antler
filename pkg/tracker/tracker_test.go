package tracker

import (
	"encoding/json"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/markup"
)

func TestCapabilitiesAnswerByName(t *testing.T) {
	c := Capabilities{Features: []string{FeatureRawQuery, FeatureAssigneeByLogin}}
	if !c.Can(FeatureRawQuery) {
		t.Error("raw query should be supported")
	}
	if c.Can(FeatureIssueLinks) {
		t.Error("issue links were not declared and must not be claimed")
	}
}

// A Doc flattens to the text half of its own rows. There is deliberately no
// second flattener: what counts as a heading must not differ between a pane
// and a pipe, which is markup.WikiToText's own reasoning.
func TestDocTextIsItsRowsJoined(t *testing.T) {
	d := Doc{Rows: []markup.Row{
		{Text: "Background", Style: "heading"},
		{Text: "It broke."},
	}}
	if got, want := d.Text(), "Background\nIt broke."; got != want {
		t.Fatalf("Text() = %q, want %q", got, want)
	}
}

// A Doc marshals to its flattened text, as a plain JSON string -- not its
// Rows, and not an omitted field. An agent reading --json needs the ticket's
// actual words in one shape that holds across both kinds of Jira, whose wire
// formats (wiki markup, an ADF tree) agree about nothing; the row/style split
// is a rendering decision for a pane, not something --json should have to
// know about. This is what would have caught Description/Body reverting to
// `json:"-"`, which silently dropped every ticket's text from --json output.
func TestDocMarshalsToItsFlattenedTextNotItsRows(t *testing.T) {
	d := Doc{Rows: []markup.Row{
		{Text: "Background", Style: "heading"},
		{Text: "It broke."},
	}}
	got, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"Background\nIt broke."`; string(got) != want {
		t.Fatalf("json.Marshal(Doc) = %s, want %s", got, want)
	}

	// Embedded in a struct, the field must appear under its own name with the
	// same flattened value -- not vanish the way `json:"-"` made it vanish.
	type holder struct {
		Description Doc `json:"description"`
	}
	got, err = json.Marshal(holder{Description: d})
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"description":"Background\nIt broke."}`; string(got) != want {
		t.Fatalf("json.Marshal(holder) = %s, want %s", got, want)
	}
}

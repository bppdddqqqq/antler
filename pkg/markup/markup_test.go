package markup

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
)

type tables struct {
	WikiToLines []struct {
		In  string  `json:"in"`
		Out [][]any `json:"out"`
	} `json:"wiki_to_lines"`
	WikiToText []struct {
		In  string `json:"in"`
		Out string `json:"out"`
	} `json:"wiki_to_text"`
}

func load(t *testing.T) tables {
	t.Helper()
	raw, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var tb tables
	if err := json.Unmarshal(raw, &tb); err != nil {
		t.Fatal(err)
	}
	return tb
}

const fixture = "../../tests/fixtures/render/render-cases.json"

// The wiki cases carry CRLF, fences, headings, bullets past the depth clamp and
// image macros on purpose -- those are the branches a reimplementation gets
// wrong quietly, and real Jira is CRLF throughout.
func TestWikiToLinesMatchesPython(t *testing.T) {
	for _, c := range load(t).WikiToLines {
		got := WikiToLines(c.In)
		want := make([]Row, 0, len(c.Out))
		for _, pair := range c.Out {
			style := ""
			if s, ok := pair[1].(string); ok {
				style = s
			}
			want = append(want, Row{Text: pair[0].(string), Style: style})
		}
		if len(got) == 0 && len(want) == 0 {
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("WikiToLines(%q)\n got  %#v\n want %#v", c.In, got, want)
		}
	}
}

func TestWikiToTextMatchesPython(t *testing.T) {
	for _, c := range load(t).WikiToText {
		if got := WikiToText(c.In); got != c.Out {
			t.Errorf("WikiToText(%q)\n got  %q\n want %q", c.In, got, c.Out)
		}
	}
}

// A table that failed to unmarshal would leave every loop above iterating zero
// times and every test passing vacuously.
func TestTablesAreActuallyPopulated(t *testing.T) {
	tb := load(t)
	for name, n := range map[string]int{
		"wiki_to_lines": len(tb.WikiToLines), "wiki_to_text": len(tb.WikiToText),
	} {
		if n < 5 {
			t.Errorf("%s table has only %d cases", name, n)
		}
	}
}

// Confluence's storage format, rendered the way the Python HTMLParser does it.
func TestHTMLToTextMatchesPython(t *testing.T) {
	raw, err := os.ReadFile("../../tests/fixtures/render/html-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		In   string `json:"in"`
		Want string `json:"want"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 15 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		if got := HTMLToText(c.In); got != c.Want {
			t.Errorf("HTMLToText(%q)\n got  %q\n want %q", c.In, got, c.Want)
		}
	}
}

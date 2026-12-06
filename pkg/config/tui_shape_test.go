package config

import (
	"encoding/json"
	"strings"
	"testing"
)

// Follow-up 7: the person's own tui block refuses a value of the wrong type
// in a sentence about their file, as a project's does -- never encoding/json's,
// which names config.tuiBlock and a Go field.
func TestTheGlobalTuiBlockRefusesAWrongTypeInPlainWords(t *testing.T) {
	const takes = `your tui is an object taking "sections" (a list of sections), "theme" (an object), "refetchMinutes" (a number), "hide" (a list of tab titles) and "mouse" (true or false)`
	for _, tc := range []struct{ raw, want string }{
		{`"x"`, `tui: it is a string; ` + takes},
		{`{"refetchMinutes":"10"}`, `tui: "refetchMinutes" is a string; ` + takes},
		{`{"refetchMinutes":1.5}`, `tui: "refetchMinutes" is 1.5; it takes a whole number of minutes`},
		{`{"mouse":"no"}`, `tui: "mouse" is a string; ` + takes},
		{`{"sections":{}}`, `tui: "sections" is an object; ` + takes},
		{`{"sections":["a"]}`, `tui: "sections" holds a string at position 1; each section is an object`},
		{`{"theme":[]}`, `tui: "theme" is an array; ` + takes},
	} {
		var tb TUI
		err := json.Unmarshal([]byte(tc.raw), &tb)
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: got %v\nwant %s", tc.raw, err, tc.want)
		}
		if err != nil && (strings.Contains(err.Error(), "Go ") || strings.Contains(err.Error(), "config.")) {
			t.Errorf("%s: the refusal names a Go type: %v", tc.raw, err)
		}
	}
	var ok TUI
	if err := json.Unmarshal([]byte(`{"sections":null,"refetchMinutes":5,"mouse":false}`), &ok); err != nil {
		t.Fatalf("a well-shaped block was refused: %v", err)
	}
}

func TestAHideThatIsNotAListOfTitlesIsRefusedByName(t *testing.T) {
	const gTakes = `your tui is an object taking "sections" (a list of sections), "theme" (an object), "refetchMinutes" (a number), "hide" (a list of tab titles) and "mouse" (true or false)`
	const pTakes = `a project's tui is an object taking "sections" (a list of sections), "refetchMinutes" (a number) and "hide" (a list of tab titles)`
	for _, tc := range []struct{ raw, want string }{
		{`{"hide":"Mine"}`, `"hide" is a string; `},
		{`{"hide":[3]}`, `"hide" holds a number at position 1; each entry is a tab's title`},
		{`{"hide":["  "]}`, `"hide" holds an empty title at position 1; each entry is a tab's title`},
	} {
		var g TUI
		err := json.Unmarshal([]byte(tc.raw), &g)
		want := `tui: ` + tc.want
		if strings.HasSuffix(tc.want, "; ") {
			want += gTakes
		}
		if err == nil || err.Error() != want {
			t.Errorf("global %s: got %v\nwant %s", tc.raw, err, want)
		}
		var p ProjectTUI
		err = json.Unmarshal([]byte(tc.raw), &p)
		want = `tui: ` + tc.want
		if strings.HasSuffix(tc.want, "; ") {
			want += pTakes
		}
		if err == nil || err.Error() != want {
			t.Errorf("project %s: got %v\nwant %s", tc.raw, err, want)
		}
	}
	var ok TUI
	if err := json.Unmarshal([]byte(`{"hide":["Mine","x"]}`), &ok); err != nil || len(ok.Hide) != 2 {
		t.Fatalf("a list of titles: %v %v", ok.Hide, err)
	}
}

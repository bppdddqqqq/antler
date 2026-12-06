package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestJSONModeReportsWhichFlavourWasAsked(t *testing.T) {
	for _, tc := range []struct {
		name            string
		json, jsonRaw   bool
		wantOn, wantRaw bool
	}{
		{"neither", false, false, false, false},
		{"--json alone", true, false, true, false},
		{"--json-raw alone implies json output", false, true, true, true},
		{"both together mean raw", true, true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := &Env{Opts: &Options{JSON: tc.json, JSONRaw: tc.jsonRaw}}
			on, raw := e.jsonMode()
			if on != tc.wantOn || raw != tc.wantRaw {
				t.Fatalf("jsonMode() = (%v, %v), want (%v, %v)", on, raw, tc.wantOn, tc.wantRaw)
			}
		})
	}
}

// jsonMode() alone does not prove the wiring: most commands in P1 never call
// it and read opts.JSON straight through render.Emit / render.EmitRaw
// instead, because config, spaces, cql, issue, mine, page and jql are never
// migrated to the forge model. This drives a real parse through Execute and
// reads opts.JSON back via the hidden flagprobe command (the same harness
// TestJSONFlagBeforeSubcommand and TestJSONFlagAfterSubcommand use in
// root_test.go), so it catches a regression where --json-raw parses but
// nothing sets opts.JSON from it.
func TestJSONRawAloneSetsJSONThroughARealParse(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Execute([]string{"--json-raw", "flagprobe"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, errOut.String())
	}
	if strings.TrimSpace(out.String()) != "json=true maxchars=6000" {
		t.Fatalf("got %q", out.String())
	}
}

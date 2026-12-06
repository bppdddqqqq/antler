package tui

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Follow-up 7: a refusal names an organisation the way planBoard's does --
// through config.ShowValue, quoted and escaped when it carries a character
// that could disguise the line -- never raw.
func TestANoOptionsRefusalShowsTheOrganisationAsPlanBoardDoes(t *testing.T) {
	const odd = "pub‮lic"
	root := Options{Sections: []config.Section{{Title: "Pub", Role: config.RoleIssues, From: odd}}}
	msg := sectionLoad(newCache(time.Now), root, 0)()()
	lm, ok := msg.(loadedMsg)
	want := fmt.Sprintf(noOrgSection, "Pub", strconv.Quote(odd), strconv.Quote(odd))
	if !ok || lm.err == nil || lm.err.Error() != want {
		t.Fatalf("got %#v\nwant err %s", msg, want)
	}
}

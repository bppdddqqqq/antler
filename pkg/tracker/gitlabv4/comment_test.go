package gitlabv4

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// The activity stream as GET /issues/:iid/notes really returns it: two
// bookkeeping entries, two human ones, and one of the humans confidential.
const notesStream = `[
  {"id": 1, "body": "This reproduces on the grid only.",
   "author": {"id": 3, "username": "r.reporter", "name": "R Reporter"},
   "system": false, "internal": false,
   "created_at": "2026-09-02T09:00:00.000Z", "updated_at": "2026-09-02T09:00:00.000Z"},
  {"id": 2, "body": "changed the description",
   "author": {"id": 3, "username": "r.reporter", "name": "R Reporter"},
   "system": true, "internal": false,
   "created_at": "2026-09-02T09:01:00.000Z", "updated_at": "2026-09-02T09:01:00.000Z"},
  {"id": 3, "body": "added ~bug label",
   "author": {"id": 4, "username": "a.assignee", "name": "A Assignee"},
   "system": true, "internal": false,
   "created_at": "2026-09-02T09:02:00.000Z", "updated_at": "2026-09-02T09:02:00.000Z"},
  {"id": 4, "body": "Customer reference is in the ticket.",
   "author": {"id": 4, "username": "a.assignee", "name": "A Assignee"},
   "system": false, "internal": true,
   "created_at": "2026-09-03T10:00:00.000Z", "updated_at": "2026-09-03T10:00:00.000Z"}
]`

// Spec D5, and the second of the two findings this phase was measured to
// catch. GET .../notes is the ACTIVITY STREAM, so a listing that showed it
// whole would bury the conversation under "changed the description".
func TestCommentsAreTheHumanNotesAndSystemNotesAreNot(t *testing.T) {
	a, _ := body(t, []string{oneProject}, notesStream)
	cs, total, err := a.Comments(context.Background(), "acme/widgets#42", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2 {
		t.Fatalf("got %d comments, want the 2 human ones out of 4 notes: %+v", len(cs), cs)
	}
	for _, c := range cs {
		if strings.HasPrefix(c.Body.Text(), "changed ") || strings.HasPrefix(c.Body.Text(), "added ") {
			t.Errorf("a system note reached the listing: %q", c.Body.Text())
		}
	}
	// The total is the FILTERED count. X-Total counts the stream, and
	// reporting it here would say "2 of 4" where 2 of the 4 are bookkeeping.
	if total != 2 {
		t.Errorf("total is %d, want the filtered count", total)
	}
	if cs[0].ID != "1" || cs[0].Author.ID != "r.reporter" {
		t.Errorf("first comment is %+v", cs[0])
	}
}

// A confidential note is KEPT. The credential was allowed to read it, and
// hiding what the server was willing to show is a different decision from
// filtering bookkeeping -- and not this adapter's to make.
func TestAConfidentialNoteIsKept(t *testing.T) {
	a, _ := body(t, []string{oneProject}, notesStream)
	cs, _, err := a.Comments(context.Background(), "acme/widgets#42", 0)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, c := range cs {
		if c.ID == "4" {
			found = true
		}
	}
	if !found {
		t.Errorf("the internal:true note was filtered out; only system:true is bookkeeping")
	}
}

func TestCommentsAskInTheOrderAListingPrints(t *testing.T) {
	a, asked := body(t, []string{oneProject}, `[]`)
	if _, _, err := a.Comments(context.Background(), "acme/widgets#42", 25); err != nil {
		t.Fatal(err)
	}
	got := (*asked)[0]
	if !strings.HasPrefix(got, "/api/v4/projects/acme%2Fwidgets/issues/42/notes?") {
		t.Errorf("asked %q", got)
	}
	for _, want := range []string{"sort=asc", "order_by=created_at", "per_page=25"} {
		if !strings.Contains(got, want) {
			t.Errorf("asked %q, want it to carry %q", got, want)
		}
	}
}

func TestCommentsTranslateA403TheSameWay(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	_, _, err := a.Comments(context.Background(), "acme/widgets#42", 0)
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("got %v, want the disabled-feature refusal", err)
	}
}

// The newest are asked for, and answered oldest first like every listing. A
// full page may hide more, so its total is not known.
func TestTheNewestCommentsAreAskedForAndTurnedRound(t *testing.T) {
	a, asked := body(t, []string{oneProject}, notesStream)
	for limit, want := range map[int]int{4: -1, 50: 2} {
		cs, total, err := a.NewestComments(context.Background(), "acme/widgets#42", limit)
		if err != nil || len(cs) != 2 || cs[0].ID != "4" || cs[1].ID != "1" || total != want {
			t.Errorf("limit %d: %+v, total %d, %v", limit, cs, total, err)
		}
	}
	if !strings.Contains(strings.Join(*asked, " "), "sort=desc") {
		t.Errorf("asked %v", *asked)
	}
}

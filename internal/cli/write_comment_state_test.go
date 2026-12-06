package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// #212: unresolve sent {"state":"OPEN","version":n}, which -- measured on the
// Python implementation -- answered "already OPEN" while replies kept failing
// with "Reply cannot be made to resolved thread". A comment's state and its
// thread's are two fields; the PUT now sets both. UNMEASURED on the Go binary
// (#78): this pins the request, not Bitbucket's answer to it.
func TestResolveAndUnresolveSetTheThreadAsWellAsTheComment(t *testing.T) {
	for verb, want := range map[string]bool{"resolve": true, "unresolve": false} {
		t.Run(verb, func(t *testing.T) {
			// The comment starts in the opposite state, so there is something to do.
			state, thread := "RESOLVED", true
			if want {
				state, thread = "OPEN", false
			}
			comment := func(st string, tr bool) []byte {
				b, _ := json.Marshal(map[string]any{"id": 77, "version": 4, "text": "x", "state": st,
					"threadResolved": tr, "author": map[string]any{"name": "someone"}})
				return b
			}
			path := "/rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854/comments/77"
			h := newWriteHarness(t, map[string]http.HandlerFunc{
				"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854": func(w http.ResponseWriter, r *http.Request) {
					w.Write(prBody(t, eightReviewers, map[string]any{"version": 3}))
				},
				"GET " + path: func(w http.ResponseWriter, r *http.Request) { w.Write(comment(state, thread)) },
				"PUT " + path: func(w http.ResponseWriter, r *http.Request) {
					st := "OPEN"
					if want {
						st = "RESOLVED"
					}
					w.Write(comment(st, want))
				},
			})
			reg := commentStateRegistration(verb, "", verb == "resolve")
			if err := h.run(t, reg, verb, "854", "77", "--yes"); err != nil {
				t.Fatalf("%s: %v\n%s", verb, err, h.stderr)
			}
			var body map[string]any
			if err := json.Unmarshal(h.one(t, "PUT").Body, &body); err != nil {
				t.Fatal(err)
			}
			if body["threadResolved"] != want || body["version"] != float64(4) {
				t.Fatalf("%s sent %v; want threadResolved=%v beside the version it read", verb, body, want)
			}
		})
	}
}

// A reply into a resolved thread is refused with a 400 that names no way out;
// the command adds one, keeping the server's own text first.
func TestAReplyRefusedOnAResolvedThreadSaysHowToReopenIt(t *testing.T) {
	err := explainResolvedThreadReply(&transport.StatusError{Code: 400, Host: "code.example", Body: "Reply cannot be made to resolved thread"}, "854", 77)
	if err == nil || !strings.HasPrefix(err.Error(), "HTTP 400") || !strings.Contains(err.Error(), "antler comment unresolve 854 77") {
		t.Fatalf("err = %v", err)
	}
	other := &transport.StatusError{Code: 400, Host: "code.example", Body: "something else"}
	if got := explainResolvedThreadReply(other, "854", 77); got != error(other) {
		t.Fatalf("an unrelated 400 was rewritten: %v", got)
	}
	if got := explainResolvedThreadReply(&transport.StatusError{Code: 400, Host: "code.example", Body: "Reply cannot be made to resolved thread"}, "854", 0); strings.Contains(got.Error(), "unresolve") {
		t.Fatal("a top-level comment is not a reply")
	}
}

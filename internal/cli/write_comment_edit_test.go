package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func commentEditHarness(t *testing.T, author string) *writeHarness {
	t.Helper()
	routes := map[string]http.HandlerFunc{}
	h := newWriteHarness(t, routes)
	if author == "" {
		author = h.me
	}
	path := "/rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854/comments/77"
	comment := func(text, sev string) []byte {
		b, _ := json.Marshal(map[string]any{"id": 77, "version": 6, "text": text, "severity": sev,
			"state": "OPEN", "author": map[string]any{"name": author, "displayName": "Some Author"}})
		return b
	}
	routes["GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854"] = func(w http.ResponseWriter, r *http.Request) {
		w.Write(prBody(t, eightReviewers, map[string]any{"version": 3}))
	}
	routes["GET /rest/api/1.0/projects"] = func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"values":[]}`)) }
	routes["GET "+path] = func(w http.ResponseWriter, r *http.Request) { w.Write(comment("teh typo", "NORMAL")) }
	routes["PUT "+path] = func(w http.ResponseWriter, r *http.Request) { w.Write(comment("the typo", "BLOCKER")) }
	return h
}

// #211: an edit carries the new text, the severity asked for, and the version
// it read -- the lock every Bitbucket mutation takes. UNMEASURED against a
// real server (#78); this pins the request.
func TestCommentEditSendsTheTextSeverityAndVersion(t *testing.T) {
	h := commentEditHarness(t, "")
	if err := h.run(t, commentEditRegistration(), "edit", "854", "77", "-m", "the typo", "--blocker", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, h.stderr)
	}
	var body map[string]any
	if err := json.Unmarshal(h.one(t, "PUT").Body, &body); err != nil {
		t.Fatal(err)
	}
	if body["text"] != "the typo" || body["severity"] != "BLOCKER" || body["version"] != float64(6) {
		t.Fatalf("PUT body = %v", body)
	}
	if !strings.Contains(h.stdout.String(), "edited comment #77") {
		t.Fatalf("stdout:\n%s", h.stdout)
	}
}

// Only a severity: the text goes back as it was read, because the PUT
// replaces it rather than patching it.
func TestCommentEditOfSeverityAloneKeepsTheText(t *testing.T) {
	h := commentEditHarness(t, "")
	if err := h.run(t, commentEditRegistration(), "edit", "854", "77", "--blocker", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, h.stderr)
	}
	var body map[string]any
	_ = json.Unmarshal(h.one(t, "PUT").Body, &body)
	if body["text"] != "teh typo" {
		t.Fatalf("the text was not carried over: %v", body)
	}
}

// Somebody else's comment is refused before the question, and nothing is sent.
func TestCommentEditRefusesSomebodyElsesComment(t *testing.T) {
	h := commentEditHarness(t, "somebody.else")
	err := h.run(t, commentEditRegistration(), "edit", "854", "77", "-m", "x", "--yes")
	if err == nil || !strings.Contains(err.Error(), "only its author can edit it") {
		t.Fatalf("err = %v", err)
	}
	for _, r := range h.requests {
		if r.Method == "PUT" {
			t.Fatal("an edit of somebody else's comment was sent")
		}
	}
}

func TestCommentEditRefusesNothingAndBothSeverities(t *testing.T) {
	h := commentEditHarness(t, "")
	if err := h.run(t, commentEditRegistration(), "edit", "854", "77", "--yes"); err == nil ||
		!strings.Contains(err.Error(), "nothing to change") {
		t.Fatalf("err = %v", err)
	}
	if err := h.run(t, commentEditRegistration(), "edit", "854", "77", "--blocker", "--normal", "--yes"); err == nil ||
		!strings.Contains(err.Error(), "opposites") {
		t.Fatalf("err = %v", err)
	}
}

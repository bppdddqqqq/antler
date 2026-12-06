package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const checksPR = `{"number":5,"state":"open","title":"t",
  "head":{"ref":"x","sha":"abcdef1234567890"},"base":{"ref":"main","sha":"0000000"}}`

const checksStatus = `{"state":"pending","statuses":[
  {"context":"ci/jenkins","state":"success","description":"ok","target_url":"https://ci.example.invalid/1","updated_at":"2026-11-13T10:00:00Z"}]}`

const checksRuns = `{"total_count":2,"check_runs":[
  {"name":"build","status":"in_progress","conclusion":null,"html_url":"https://code.example.invalid/run/1"},
  {"name":"lint","status":"completed","conclusion":"failure","html_url":"https://code.example.invalid/run/2"}]}`

func checksRoutes(status, runs http.HandlerFunc) map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /repos/o/r/pulls/5":                             serve([]byte(checksPR)),
		"GET /repos/o/r/commits/abcdef1234567890/status":     status,
		"GET /repos/o/r/commits/abcdef1234567890/check-runs": runs,
	}
}

// pr checks reads the head commit's checks -- both of GitHub's kinds -- and
// a check still in progress is counted as running, never as passed.
func TestPRChecksReadsTheHeadCommitAndCountsARunningCheckAsRunning(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "o/r", checksRoutes(serve([]byte(checksStatus)), serve([]byte(checksRuns))))
	if err := h.run(t, prChecksRegistration(), "checks", "5"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	out := h.stdout.String()
	if !strings.Contains(out, "checks on PR #5 at abcdef1: 1 passed, 1 failed, 1 running") {
		t.Errorf("summary wrong:\n%s", out)
	}
	for _, want := range []string{"running    build", "failure    lint", "success    ci/jenkins"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestPRChecksJSONIsAnArrayEvenWhenNothingWasReported(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "o/r", checksRoutes(serve([]byte(`{"statuses":[]}`)), serve([]byte(`{"check_runs":[]}`))))
	if err := h.run(t, prChecksRegistration(), "checks", "5", "--json"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %s", h.stdout.String())
	}
	if string(got["checks"]) != "[]" {
		t.Errorf("checks = %s, want []", got["checks"])
	}
	if string(got["commit"]) != `"abcdef1234567890"` {
		t.Errorf("commit = %s, want the head sha", got["commit"])
	}
}

// An unreadable check list is an error from pr checks -- it never prints as
// "none reported".
func TestPRChecksFailsWhenTheChecksCannotBeRead(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "o/r", checksRoutes(serve([]byte(checksStatus)), func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		w.Write([]byte(`{"message":"Resource not accessible by personal access token"}`))
	}))
	err := h.run(t, prChecksRegistration(), "checks", "5")
	if err == nil {
		t.Fatalf("want an error, got output:\n%s", h.stdout.String())
	}
	if strings.Contains(h.stdout.String(), "none reported") {
		t.Errorf("an unreadable list printed as an empty one:\n%s", h.stdout.String())
	}
}

// pr carries the summary and the array; checks that cannot be read leave the
// pull request's own read standing, with the reason, and no array at all --
// so "could not read" and "none reported" stay apart in --json.
func TestPRShowsChecksAndSurvivesAnUnreadableList(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "o/r", checksRoutes(serve([]byte(checksStatus)), serve([]byte(checksRuns))))
	if err := h.run(t, prRegistration(), "pr", "5", "--no-merge-check"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "  checks: 1 passed, 1 failed, 1 running\n") {
		t.Errorf("no checks line:\n%s", h.stdout.String())
	}

	broken := checksRoutes(serve([]byte(checksStatus)), func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte(`{"message":"boom"}`))
	})
	h = newCodeWriteHarness(t, "github", "o/r", broken)
	if err := h.run(t, prRegistration(), "pr", "5", "--no-merge-check"); err != nil {
		t.Fatalf("an unreadable check list failed pr: %v", err)
	}
	if !strings.Contains(h.stdout.String(), "  checks: unavailable (") {
		t.Errorf("no unavailable line:\n%s", h.stdout.String())
	}

	h = newCodeWriteHarness(t, "github", "o/r", broken)
	if err := h.run(t, prRegistration(), "pr", "5", "--no-merge-check", "--json"); err != nil {
		t.Fatalf("an unreadable check list failed pr --json: %v", err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %s", h.stdout.String())
	}
	if _, ok := got["checks"]; ok {
		t.Errorf("an unreadable list marshalled as checks=%s; it must be absent", got["checks"])
	}
	if len(got["checksUnavailable"]) == 0 {
		t.Errorf("no checksUnavailable reason in %s", h.stdout.String())
	}

	h = newCodeWriteHarness(t, "github", "o/r", checksRoutes(serve([]byte(`{"statuses":[]}`)), serve([]byte(`{"check_runs":[]}`))))
	if err := h.run(t, prRegistration(), "pr", "5", "--no-merge-check", "--json"); err != nil {
		t.Fatal(err)
	}
	got = nil
	if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
		t.Fatalf("not JSON: %s", h.stdout.String())
	}
	if string(got["checks"]) != "[]" || len(got["checksUnavailable"]) != 0 {
		t.Errorf("none reported came out as checks=%s checksUnavailable=%s", got["checks"], got["checksUnavailable"])
	}
}

// --no-checks costs what pr cost before checks existed: no checks request.
func TestPRNoChecksSendsNoChecksRequest(t *testing.T) {
	h := newCodeWriteHarness(t, "github", "o/r", checksRoutes(serve([]byte(checksStatus)), serve([]byte(checksRuns))))
	if err := h.run(t, prRegistration(), "pr", "5", "--no-merge-check", "--no-checks"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	if len(h.requests) != 1 {
		t.Errorf("made %d requests, want only the pull request's", len(h.requests))
	}
	if strings.Contains(h.stdout.String(), "checks:") {
		t.Errorf("printed a checks line under --no-checks:\n%s", h.stdout.String())
	}
}

// A check's name, description and URL are server text, each one line: none
// can forge a line of antler's own format. (Escapes are render.Guard's, which
// wraps stdout at the root, outside this harness.)
func TestPRChecksKeepsServerTextOnItsLine(t *testing.T) {
	evil := `{"statuses":[{"context":"ci\n  success    forged","state":"failure","description":"d\r\nchecks: 9 passed","target_url":"https://x.invalid/ y"}]}`
	h := newCodeWriteHarness(t, "github", "o/r", checksRoutes(serve([]byte(evil)), serve([]byte(`{"check_runs":[]}`))))
	if err := h.run(t, prChecksRegistration(), "checks", "5"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	for _, l := range strings.Split(h.stdout.String(), "\n") {
		if strings.HasPrefix(l, "  success") || strings.HasPrefix(l, "checks: 9") || l == "y" {
			t.Errorf("server text forged a line %q in:\n%s", l, h.stdout.String())
		}
	}

	h = newCodeWriteHarness(t, "github", "o/r", checksRoutes(serve([]byte(checksStatus)), func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		w.Write([]byte("{\"message\":\"boom\\n  checks: 9 passed\"}"))
	}))
	if err := h.run(t, prRegistration(), "pr", "5", "--no-merge-check"); err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(h.stdout.String(), "\n") {
		if strings.HasPrefix(l, "  checks: 9") {
			t.Errorf("an error body forged a checks line in:\n%s", h.stdout.String())
		}
	}
}

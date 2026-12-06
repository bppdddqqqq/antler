package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// assertOneDocument fails unless stdout is exactly one JSON document for a
// write that was sent, and nothing at all for a --dry-run, which sends nothing
// and so has no document to hand back. The gate's prose shared stdout with the document and came
// first, so `antler pr comment ... --yes --json | jq .id` failed to parse on a
// comment that had been posted (#203).
func assertOneDocument(t *testing.T, stdout string, sent bool) {
	t.Helper()
	trimmed := bytes.TrimSpace([]byte(stdout))
	if !sent {
		// Not even `null`, which would decode as a valid document.
		if len(trimmed) != 0 {
			t.Fatalf("a --dry-run printed to stdout under --json:\n%s", stdout)
		}
		return
	}
	if len(trimmed) == 0 {
		t.Fatal("a write that was sent printed no document under --json")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("stdout is not a JSON document: %v\n%s", err, stdout)
	}
	if dec.More() {
		t.Fatalf("stdout holds more than one document:\n%s", stdout)
	}
}

// Every Jira write that honours --json, sent and dry-run. The gate's lines
// still reach the person, on stderr, so nothing it said is lost.
func TestAJiraWriteUnderJSONPrintsOnlyTheDocument(t *testing.T) {
	for _, c := range []struct {
		name string
		reg  registration
		args []string
	}{
		{"comment", issueCommentRegistration(), []string{"PROJ-100", "-m", "a remark"}},
		{"create", issueCreateRegistration(), []string{"--project", "PROJ", "--type", "Bug", "--summary", "It broke"}},
		{"edit", issueEditRegistration(), []string{"PROJ-100", "--summary", "A new summary"}},
		{"link", issueLinkRegistration(), []string{"PROJ-100", "PROJ-200", "--type", "Blocks"}},
	} {
		for _, dry := range []bool{false, true} {
			name := c.name
			if dry {
				name += " dry-run"
			}
			t.Run(name, func(t *testing.T) {
				h := newIssueWriteHarness(t, false, false)
				h.env.Opts.JSON = true
				args := c.args
				if dry {
					args = append(append([]string{}, args...), "--dry-run")
				}
				if err := h.run(t, c.reg, args...); err != nil {
					t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
				}
				assertOneDocument(t, h.stdout.String(), !dry)
				want := "--yes given; sent."
				if dry {
					want = "[dry-run] nothing was sent."
				}
				if !strings.Contains(h.stderr.String(), want) {
					t.Errorf("stderr does not carry the gate's %q:\n%s", want, h.stderr.String())
				}
			})
		}
	}
}

// The code-host half, through the forge sender and emitWrite, in both of
// its modes: the model under --json and the server's payload under
// --json-raw.
func TestACodeHostWriteUnderJSONPrintsOnlyTheDocument(t *testing.T) {
	for _, flag := range []string{"--json", "--json-raw"} {
		t.Run(flag, func(t *testing.T) {
			h := newWriteHarness(t, map[string]http.HandlerFunc{
				"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854": serve(prBody(t, eightReviewers, nil)),
				"POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854/comments": serve(
					[]byte(`{"id":9001,"text":"x","version":0,"createdDate":1757000000000,"author":{"name":"a.dev"},"comments":[]}`)),
			})
			if err := h.run(t, prCommentRegistration(), "comment", "854", "-m", "x", "--yes", flag); err != nil {
				t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
			}
			assertOneDocument(t, h.stdout.String(), true)
			if !strings.Contains(h.stdout.String(), "9001") {
				t.Errorf("the document does not name the comment the server created:\n%s", h.stdout.String())
			}
			if !strings.Contains(h.stderr.String(), "--yes given; sent.") {
				t.Errorf("stderr does not carry the gate's closing line:\n%s", h.stderr.String())
			}
		})
	}
}

// Without --json nothing moved: the gate's lines and the closing prose are
// on stdout, in that order, as they always were.
func TestAWriteWithoutJSONStillTalksOnStdout(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	if err := h.run(t, issueCommentRegistration(), "PROJ-100", "-m", "a remark"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	out := h.stdout.String()
	sent, posted := strings.Index(out, "--yes given; sent."), strings.Index(out, "posted comment")
	if sent < 0 || posted < sent {
		t.Fatalf("stdout lost the gate's line or its order:\n%s", out)
	}
	if h.stderr.Len() != 0 {
		t.Fatalf("stderr is not empty: %q", h.stderr.String())
	}
}

// The writes whose reply carries nothing to normalise. --json reads back the
// issue the write produced and emits that model; --json-raw hands back the
// server's own reply, which for Jira's 204 is nothing at all -- never the
// closing prose, which is what these five printed under either flag before.
func TestAWriteWithNoReplyModelStillPrintsOnlyADocument(t *testing.T) {
	for _, c := range []struct {
		name            string
		reg             registration
		args            []string
		watching, voted bool
	}{
		{"assign", issueAssignRegistration(), []string{"PROJ-100", "--to", "c.dev"}, false, false},
		{"watch", issueWatchRegistration("watch", "", true), []string{"PROJ-100"}, false, false},
		{"unwatch", issueWatchRegistration("unwatch", "", false), []string{"PROJ-100"}, true, false},
		{"vote", issueVoteRegistration("vote", "", true), []string{"PROJ-100"}, false, false},
		{"unvote", issueVoteRegistration("unvote", "", false), []string{"PROJ-100"}, false, true},
		{"transition", issueTransitionRegistration(), []string{"PROJ-100", "Done"}, false, false},
	} {
		for _, mode := range []string{"json", "json-raw 204", "json-raw body", "json dry-run"} {
			t.Run(c.name+" "+mode, func(t *testing.T) {
				h := newIssueWriteHarness(t, c.watching, c.voted)
				h.env.Opts.JSON = true
				h.env.Opts.JSONRaw = strings.HasPrefix(mode, "json-raw")
				h.emptyWrites = mode == "json-raw 204"
				args := append([]string{}, c.args...)
				if mode == "json dry-run" {
					args = append(args, "--dry-run")
				}
				if err := h.run(t, c.reg, args...); err != nil {
					t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
				}
				out := h.stdout.String()
				switch mode {
				case "json":
					assertOneDocument(t, out, true)
					var iss struct{ Key string }
					if err := json.Unmarshal([]byte(out), &iss); err != nil || iss.Key != "PROJ-100" {
						t.Fatalf("--json is not the issue read back: %v\n%s", err, out)
					}
				case "json-raw body":
					assertOneDocument(t, out, true)
					// The stub's reply to the mutation itself, never the
					// issue read back, which is the only one with a summary.
					if strings.Contains(out, `"summary"`) {
						t.Fatalf("--json-raw is the read-back issue, not the server's reply:\n%s", out)
					}
				default:
					if strings.TrimSpace(out) != "" {
						t.Fatalf("stdout should be empty, got:\n%s", out)
					}
				}
			})
		}
	}
}

// pr watch: Bitbucket answers 204 and has no GET for the state, so --json
// reports what the 2xx confirmed and --json-raw prints nothing.
func TestPRWatchUnderJSONPrintsOnlyADocument(t *testing.T) {
	for _, flag := range []string{"--json", "--json-raw"} {
		t.Run(flag, func(t *testing.T) {
			h := newWriteHarness(t, map[string]http.HandlerFunc{
				"GET /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854": serve(prBody(t, eightReviewers, nil)),
				"POST /rest/api/1.0/projects/PROJ/repos/repo-one/pull-requests/854/watch": func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusNoContent)
				},
			})
			if err := h.run(t, prWatchRegistration("watch", "", true), "watch", "854", "--yes", flag); err != nil {
				t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
			}
			out := h.stdout.String()
			if flag == "--json-raw" {
				if strings.TrimSpace(out) != "" {
					t.Fatalf("--json-raw on a 204 printed:\n%s", out)
				}
				return
			}
			assertOneDocument(t, out, true)
			var got prWatchResult
			if err := json.Unmarshal([]byte(out), &got); err != nil || got.ID != "854" || !got.Watching || got.Repo == "" {
				t.Fatalf("document %+v (%v):\n%s", got, err, out)
			}
		})
	}
}

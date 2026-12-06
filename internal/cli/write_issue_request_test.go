package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The characterisation of every Jira issue WRITE, as a request.
//
// This file exists to be run twice: once against the ten commands as they
// build their own requests inline in internal/cli, and again after they move
// behind tracker.IssueWriter. An assertion that had to be edited between
// those two runs is a behaviour change, not a refactor, and has to be said
// out loud (plan 2026-09-21-gitlab-issue-writes.md, task 1).
//
// It asserts the REQUEST -- method, path, query, body -- and not the printed
// output, because the printed output is what the existing tests already
// cover and is not what a move can silently break. `--dry-run` cannot stand
// in for this: CLAUDE.md says in as many words that it grades the body a
// command built and not the request, so a changed method, path or query
// string is invisible to it. Every one of these ten is a mutation against a
// shared server that no Go binary has ever executed for real, so these
// assertions are the whole of the evidence that they build what they always
// built.

// issueWriteHarness runs one issue-write command against a local server and
// keeps every request it saw.
type issueWriteHarness struct {
	env      *Env
	stdout   *bytes.Buffer
	stderr   *bytes.Buffer
	requests []recordedRequest
	// headers is parallel to requests. recordedRequest has none because no
	// write before the attachment upload sent a header of its own.
	headers []http.Header
	// emptyWrites answers every mutation 204 with no body, which is what Jira
	// says to an assign, a watch, a vote and a transition.
	emptyWrites bool
	// failPath answers a mutation on this path 400, for the writes that are
	// several requests and must say what happened when a later one fails.
	failPath string
	// failBody is what a failPath mutation answers; empty gives a generic
	// errorMessages body.
	failBody string
	// transitions replaces the issue's transitions read, for a test that
	// needs a field on the screen.
	transitions string
}

// jiraWriteReply answers each read a write makes on its way to mutating, so
// the command reaches its own write.Call rather than failing earlier.
//
// watching and voted are parameters because four of the ten commands refuse
// BEFORE they write when the issue is already in the state asked for --
// "you are already watching PROJ-100" -- and a fixture that hardcoded one
// answer would leave two of those four unable to reach their own request at
// all. That refusal is real behaviour and has its own tests; this file needs
// the other branch.
func jiraWriteReply(path, method string, watching, voted bool) string {
	switch {
	case strings.HasSuffix(path, "/watchers"):
		return fmt.Sprintf(`{"watchCount":3,"isWatching":%t}`, watching)
	case strings.HasSuffix(path, "/votes"):
		return fmt.Sprintf(`{"votes":2,"hasVoted":%t}`, voted)
	case strings.HasSuffix(path, "/transitions"):
		return `{"transitions":[{"id":"31","name":"Done","to":{"name":"Done"},"fields":{}}]}`
	case strings.HasSuffix(path, "/issueLinkType"):
		return `{"issueLinkTypes":[{"id":"10000","name":"Blocks","inward":"is blocked by","outward":"blocks"}]}`
	// The edit screen. Jira answers a {"fields": {...}} map keyed by field
	// id, which is a different envelope from the create screen's
	// {"values": [...]} list -- the two are easy to conflate and the
	// difference is why `issue edit` and `issue create` read different
	// endpoints.
	case strings.HasSuffix(path, "/editmeta"):
		return `{"fields":{
		  "summary":{"name":"Summary","required":true,"schema":{"type":"string"},"operations":["set"]},
		  "labels":{"name":"Labels","required":false,"schema":{"type":"array","items":"string"},
		    "operations":["set","add","remove"]}}}`
	case strings.HasSuffix(path, "/myself"):
		return `{"name":"a.user","displayName":"A User"}`
	case strings.HasSuffix(path, "/field"):
		return `[]`
	// The create screen is two reads: the project's issue types, then the one
	// type's own fields. Both answer under /createmeta/, and both are a
	// {"values": [...]} envelope.
	case strings.Contains(path, "/createmeta/") && strings.Contains(path, "/issuetypes/"):
		return `{"values":[{"fieldId":"summary","name":"Summary","required":true,
		  "schema":{"type":"string"},"operations":["set"]}]}`
	case strings.Contains(path, "/createmeta/"):
		return `{"values":[{"id":"10001","name":"Bug","subtask":false}]}`
	// An upload answers with the array of attachments it created, not with
	// one object, and the command's closing lines are read out of it.
	case method == "POST" && strings.HasSuffix(path, "/attachments"):
		return `[{"id":"10001","filename":"tm.log","size":18},{"id":"10002","filename":"b.zip","size":3}]`
	case method == "POST" || method == "PUT" || method == "DELETE":
		return `{"id":"90001","key":"PROJ-100"}`
	}
	// A plain issue read: the summary line every confirmation prints, plus
	// the watch and vote state.
	//
	// `watches` and `votes` are here because the commands stopped reading
	// /watchers and /votes for THEIR OWN state and read the issue instead --
	// which is what let them work against a tracker that has no such
	// sub-resource. The assertions did not change for that; the fixture did,
	// because the same fact is now asked for somewhere else.
	return fmt.Sprintf(`{"key":"PROJ-100","fields":{"summary":"A summary","status":{"name":"Open"},
	  "assignee":{"name":"b.other","displayName":"B Other"},"issuetype":{"name":"Bug"},
	  "watches":{"watchCount":3,"isWatching":%t},"votes":{"votes":2,"hasVoted":%t}}}`, watching, voted)
}

func newIssueWriteHarness(t *testing.T, watching, voted bool) *issueWriteHarness {
	t.Helper()
	h := &issueWriteHarness{stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := []byte{}
		if r.Body != nil {
			body, _ = io.ReadAll(r.Body)
		}
		h.requests = append(h.requests, recordedRequest{r.Method, r.URL.Path, r.URL.Query(), body})
		h.headers = append(h.headers, r.Header.Clone())
		if h.failPath != "" && r.Method != "GET" && r.URL.Path == h.failPath {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			body := h.failBody
			if body == "" {
				body = `{"errorMessages":["No issue link type named 'Blocks'."],"errors":{}}`
			}
			_, _ = w.Write([]byte(body))
			return
		}
		if h.transitions != "" && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/transitions") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(h.transitions))
			return
		}
		if h.emptyWrites && r.Method != "GET" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(jiraWriteReply(r.URL.Path, r.Method, watching, voted)))
	}))
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")

	// Through config.Load and config.Assemble, not a hand-built target list,
	// so the command reaches its source the way a real run does -- the same
	// reasoning newPREditHarness gives.
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"jira": {"project": "PROJ"},
	  "targets": [{"name": "jira", "host": "`+host+`", "credentialKey": "svc", "kind": "jira"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", path)
	t.Setenv("ANTLER_STATE", t.TempDir())
	cfg, err := config.Assemble(config.ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := cfg.Resolution.Source(config.RoleIssues); ok {
		s.Host, s.CredentialKey, s.Kind = host, "svc", "jira"
		cfg.Resolution.Roles[config.RoleIssues] = s
	}
	h.env = &Env{
		Cfg: cfg, Opts: &Options{MaxChars: 6000},
		Stdout: h.stdout, Stderr: h.stderr,
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"},
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}
	return h
}

func (h *issueWriteHarness) run(t *testing.T, reg registration, args ...string) error {
	t.Helper()
	cmd := reg.build(h.env, reg.spec)
	// --yes on every one: write.Gate refuses outright when stdin is not a
	// terminal, which it is not here. That refusal is rail 9 and is exercised
	// by its own tests; this file is about what the request looks like once
	// the gate has let it through.
	cmd.SetArgs(append(args, "--yes"))
	cmd.SetOut(h.stdout)
	cmd.SetErr(h.stderr)
	return cmd.Execute()
}

// mutation returns the one mutating request, failing if there was not exactly
// one. Reads on the way there are ignored: which of them a command makes is
// its own business and is allowed to change.
func (h *issueWriteHarness) mutation(t *testing.T) recordedRequest {
	t.Helper()
	var found []recordedRequest
	for _, r := range h.requests {
		if r.Method != "GET" {
			found = append(found, r)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d mutating requests, want exactly 1: %+v", len(found), found)
	}
	return found[0]
}

func (r recordedRequest) jsonBody(t *testing.T) any {
	t.Helper()
	if len(bytes.TrimSpace(r.Body)) == 0 {
		return nil
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(r.Body))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("body is not JSON: %s", r.Body)
	}
	return v
}

// The ten, each as the one request it makes.
func TestEveryJiraIssueWriteBuildsTheRequestItAlwaysBuilt(t *testing.T) {
	for _, c := range []struct {
		name string
		reg  registration
		args []string
		// watching / voted are the state the issue is IN before the command
		// runs, because four of the ten refuse when it already matches what
		// was asked for.
		watching bool
		voted    bool
		method   string
		path     string
		query    url.Values
		body     string // JSON, compared as a value; "" means no body
	}{
		{
			name: "comment", reg: issueCommentRegistration(),
			args:   []string{"PROJ-100", "-m", "a remark"},
			method: "POST", path: "/rest/api/2/issue/PROJ-100/comment",
			body: `{"body":"a remark"}`,
		},
		{
			name: "assign to a login", reg: issueAssignRegistration(),
			args:   []string{"PROJ-100", "--to", "c.dev"},
			method: "PUT", path: "/rest/api/2/issue/PROJ-100/assignee",
			body: `{"name":"c.dev"}`,
		},
		{
			// --none sends a null name, which is how Data Center clears an
			// assignee. An omitted field would leave it alone instead.
			name: "assign to nobody", reg: issueAssignRegistration(),
			args:   []string{"PROJ-100", "--none"},
			method: "PUT", path: "/rest/api/2/issue/PROJ-100/assignee",
			body: `{"name":null}`,
		},
		{
			// A bare JSON string, not an object: the one write in the tool
			// whose body is a scalar, and the kind of thing a move silently
			// wraps.
			name: "watch", reg: issueWatchRegistration("watch", "", true),
			args: []string{"PROJ-100"}, watching: false,
			method: "POST", path: "/rest/api/2/issue/PROJ-100/watchers",
			body: `"a.user"`,
		},
		{
			// The login travels in the QUERY, not the body, and the body is
			// empty. Both halves are easy to get wrong in a move.
			name: "unwatch", reg: issueWatchRegistration("unwatch", "", false),
			args: []string{"PROJ-100"}, watching: true,
			method: "DELETE", path: "/rest/api/2/issue/PROJ-100/watchers",
			query: url.Values{"username": {"a.user"}},
		},
		{
			name: "vote", reg: issueVoteRegistration("vote", "", true),
			args: []string{"PROJ-100"}, voted: false,
			method: "POST", path: "/rest/api/2/issue/PROJ-100/votes",
		},
		{
			name: "unvote", reg: issueVoteRegistration("unvote", "", false),
			args: []string{"PROJ-100"}, voted: true,
			method: "DELETE", path: "/rest/api/2/issue/PROJ-100/votes",
		},
		{
			name: "edit", reg: issueEditRegistration(),
			args:   []string{"PROJ-100", "--summary", "A new summary"},
			method: "PUT", path: "/rest/api/2/issue/PROJ-100",
			body: `{"fields":{"summary":"A new summary"}}`,
		},
		{
			name: "transition", reg: issueTransitionRegistration(),
			args:   []string{"PROJ-100", "Done"},
			method: "POST", path: "/rest/api/2/issue/PROJ-100/transitions",
			body: `{"transition":{"id":"31"}}`,
		},
		{
			// The dedicated endpoint, NOT a PUT of `update.issuelinks` on
			// PROJ-100. That PUT goes through PROJ-100's edit screen, and a
			// closed issue's edit screen has no issuelinks field, so linking
			// from a Done issue was refused with "Field 'issuelinks' cannot
			// be set". The link record names its two ends the way an issue
			// read shows them: PROJ-100 is the side whose view lists
			// PROJ-200 as its outwardIssue, so "PROJ-100 blocks PROJ-200".
			name: "link", reg: issueLinkRegistration(),
			args:   []string{"PROJ-100", "PROJ-200", "--type", "Blocks"},
			method: "POST", path: "/rest/api/2/issueLink",
			body: `{"type":{"name":"Blocks"},"inwardIssue":{"key":"PROJ-100"},"outwardIssue":{"key":"PROJ-200"}}`,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newIssueWriteHarness(t, c.watching, c.voted)
			if err := h.run(t, c.reg, c.args...); err != nil {
				t.Fatalf("%v: %v\nstderr: %s", c.args, err, h.stderr.String())
			}
			got := h.mutation(t)
			if got.Method != c.method {
				t.Errorf("method %s, want %s", got.Method, c.method)
			}
			if got.Path != c.path {
				t.Errorf("path %s, want %s", got.Path, c.path)
			}
			if c.query == nil {
				c.query = url.Values{}
			}
			if got.Query.Encode() != c.query.Encode() {
				t.Errorf("query %q, want %q", got.Query.Encode(), c.query.Encode())
			}
			if c.body == "" {
				if b := got.jsonBody(t); b != nil {
					t.Errorf("body %s, want none", got.Body)
				}
				return
			}
			var want any
			if err := json.Unmarshal([]byte(c.body), &want); err != nil {
				t.Fatal(err)
			}
			// Decoded and compared as values. The body's key ORDER is
			// asserted separately, by TestTheWriteBodiesKeepTheirKeyOrder --
			// this comment used to claim the --dry-run goldens graded it,
			// and they do not: the parity corpus is gone and nothing that
			// survived it captures a dry-run body. An ungraded thing that
			// looks graded is this repo's own recurring defect, so the claim
			// is corrected rather than quietly dropped.
			if !jsonEqual(got.jsonBody(t), want) {
				t.Errorf("body\n  got  %s\n  want %s", got.Body, c.body)
			}
		})
	}
}

// issue create is separate: it is the one write whose request is built from a
// create screen it has to read first, so the fixture and the flags are its
// own.
func TestIssueCreateBuildsTheRequestItAlwaysBuilt(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	if err := h.run(t, issueCreateRegistration(),
		"--project", "PROJ", "--type", "Bug", "--summary", "It broke"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	got := h.mutation(t)
	if got.Method != "POST" || got.Path != "/rest/api/2/issue" {
		t.Fatalf("%s %s, want POST /rest/api/2/issue", got.Method, got.Path)
	}
	body, _ := got.jsonBody(t).(map[string]any)
	fields, _ := body["fields"].(map[string]any)
	if fields == nil {
		t.Fatalf("body has no fields: %s", got.Body)
	}
	if s, _ := fields["summary"].(string); s != "It broke" {
		t.Errorf("summary is %v", fields["summary"])
	}
	proj, _ := fields["project"].(map[string]any)
	if proj == nil || proj["key"] != "PROJ" {
		t.Errorf("project is %v, want {key: PROJ}", fields["project"])
	}
	it, _ := fields["issuetype"].(map[string]any)
	if it == nil || it["id"] != "10001" {
		t.Errorf("issuetype is %v, want the id read off the create screen", fields["issuetype"])
	}
}

// jsonEqual compares two decoded JSON values. json.Number and string both
// compare by their text, which is what UseNumber leaves them as.
func jsonEqual(a, b any) bool {
	ab, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ab) == string(bb)
}

// keyOrder is the sequence of keys in a JSON object, at the top level and
// under one named child.
//
// It reads the token stream rather than decoding into a map, because a map is
// exactly what loses the answer.
func keyOrder(t *testing.T, raw []byte, under string) []string {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var walk func(depth int, want int) []string
	walk = func(depth, want int) []string {
		var keys []string
		for {
			tok, err := dec.Token()
			if err != nil {
				return keys
			}
			if d, ok := tok.(json.Delim); ok {
				switch d {
				case '{', '[':
					depth++
				case '}', ']':
					depth--
					if depth < want {
						return keys
					}
				}
				continue
			}
			if depth == want {
				if k, ok := tok.(string); ok {
					keys = append(keys, k)
					// Skip this key's value wholesale.
					var v any
					_ = dec.Decode(&v)
				}
			}
		}
	}
	keys := walk(0, 1)
	if under == "" {
		return keys
	}
	// Second pass for the child, which is simpler than threading state.
	var outer map[string]json.RawMessage
	if err := json.Unmarshal(raw, &outer); err != nil {
		t.Fatalf("body is not an object: %s", raw)
	}
	child, ok := outer[under]
	if !ok {
		t.Fatalf("body has no %q: %s", under, raw)
	}
	return keyOrder(t, child, "")
}

// The bodies with more than one key keep the order they are built in.
//
// Nothing else grades this. The order is deliberate -- `newOrdered` exists
// for it -- and it is what somebody reads out of `--dry-run` before agreeing
// to a write, so a reordering is a real change to the thing a person
// approves. It is pinned here because these bodies are about to be rebuilt
// somewhere else, and a rebuild is exactly how an order gets lost.
func TestTheWriteBodiesKeepTheirKeyOrder(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		h := newIssueWriteHarness(t, false, false)
		if err := h.run(t, issueCreateRegistration(), "--project", "PROJ", "--type", "Bug",
			"--summary", "It broke", "--description", "details", "--assignee", "c.dev",
			"--labels", "one,two"); err != nil {
			t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
		}
		got := keyOrder(t, h.mutation(t).Body, "fields")
		want := []string{"project", "issuetype", "summary", "description", "assignee", "labels"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("fields order %v, want %v", got, want)
		}
	})

	t.Run("transition with a comment", func(t *testing.T) {
		h := newIssueWriteHarness(t, false, false)
		if err := h.run(t, issueTransitionRegistration(), "PROJ-100", "Done",
			"--comment", "moving on"); err != nil {
			t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
		}
		got := keyOrder(t, h.mutation(t).Body, "")
		want := []string{"transition", "update"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("top-level order %v, want %v", got, want)
		}
	})

	t.Run("edit with fields and a label op", func(t *testing.T) {
		h := newIssueWriteHarness(t, false, false)
		if err := h.run(t, issueEditRegistration(), "PROJ-100",
			"--summary", "New", "--add-label", "extra"); err != nil {
			t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
		}
		got := keyOrder(t, h.mutation(t).Body, "")
		want := []string{"fields", "update"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("top-level order %v, want %v", got, want)
		}
	})
}

// Jira takes at most one operation on `issuelinks` in a create, and answered
// two --related-to with 400 "Too many operations (2) provided for field
// 'issuelinks'". The first link rides in the create; each further one is its
// own POST /rest/api/2/issueLink once the new key exists, in the direction the
// inline one takes: "<new key> <type's outward description> <other>".
func TestIssueCreateAddsEachLinkPastTheFirstAfterTheCreate(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	if err := h.run(t, issueCreateRegistration(),
		"--project", "PROJ", "--type", "Bug", "--summary", "It broke",
		"--link-type", "Blocks", "--related-to", "PROJ-200", "--related-to", "PROJ-300",
		"--related-to", "PROJ-400"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	var muts []recordedRequest
	for _, r := range h.requests {
		if r.Method != "GET" {
			muts = append(muts, r)
		}
	}
	if len(muts) != 3 {
		t.Fatalf("%d mutating requests, want the create and two links: %+v", len(muts), muts)
	}
	if muts[0].Path != "/rest/api/2/issue" {
		t.Fatalf("first mutation %s %s, want the create", muts[0].Method, muts[0].Path)
	}
	var create struct {
		Update struct {
			IssueLinks []any `json:"issuelinks"`
		} `json:"update"`
	}
	if err := json.Unmarshal(muts[0].Body, &create); err != nil {
		t.Fatal(err)
	}
	if len(create.Update.IssueLinks) != 1 {
		t.Errorf("the create carries %d issuelinks operations, want 1: %s",
			len(create.Update.IssueLinks), muts[0].Body)
	}
	for i, other := range []string{"PROJ-300", "PROJ-400"} {
		got := muts[i+1]
		if got.Method != "POST" || got.Path != "/rest/api/2/issueLink" {
			t.Errorf("link %d is %s %s, want POST /rest/api/2/issueLink", i+1, got.Method, got.Path)
			continue
		}
		var want any
		_ = json.Unmarshal([]byte(`{"type":{"name":"Blocks"},"inwardIssue":{"key":"PROJ-100"},`+
			`"outwardIssue":{"key":"`+other+`"}}`), &want)
		if !jsonEqual(got.jsonBody(t), want) {
			t.Errorf("link %d body\n  got  %s\n  want %s", i+1, got.Body, compactJSON(t, want))
		}
	}
}

// --dry-run sends nothing, so the follow-up links have no key to start from,
// but their direction is the part worth checking before agreeing. Each one is
// printed with a placeholder where the new key will go.
func TestIssueCreateDryRunPrintsEachFollowUpLink(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	if err := h.run(t, issueCreateRegistration(),
		"--project", "PROJ", "--type", "Bug", "--summary", "It broke",
		"--link-type", "Blocks", "--related-to", "PROJ-200", "--related-to", "PROJ-300",
		"--related-to", "PROJ-400", "--dry-run"); err != nil {
		t.Fatalf("%v\nstderr: %s", err, h.stderr.String())
	}
	for _, r := range h.requests {
		if r.Method != "GET" {
			t.Fatalf("a dry run sent %s %s", r.Method, r.Path)
		}
	}
	out := h.stdout.String()
	if n := strings.Count(out, "[dry-run] POST "); n != 3 {
		t.Errorf("%d dry-run requests printed, want the create and two links:\n%s", n, out)
	}
	for _, other := range []string{"PROJ-300", "PROJ-400"} {
		want := `{"type": {"name": "Blocks"}, "inwardIssue": {"key": "<new key>"}, ` +
			`"outwardIssue": {"key": "` + other + `"}}`
		if !strings.Contains(out, want) {
			t.Errorf("dry run lacks the link to %s:\n  want %s\n%s", other, want, out)
		}
	}
}

// A link that fails after the issue exists must not hide the issue: the error
// names the key that was created and the command that adds what is missing.
func TestIssueCreateNamesTheNewKeyWhenALaterLinkFails(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	h.failPath = "/rest/api/2/issueLink"
	err := h.run(t, issueCreateRegistration(),
		"--project", "PROJ", "--type", "Bug", "--summary", "It broke",
		"--link-type", "Blocks", "--related-to", "PROJ-200", "--related-to", "PROJ-300")
	if err == nil {
		t.Fatal("a failed link reported success")
	}
	for _, want := range []string{"created PROJ-100", "PROJ-300", "antler issue link PROJ-100 PROJ-300 --type Blocks"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

func compactJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A workflow validator can demand a field the transition screen lists as
// optional, so nothing on this side can see it coming: "On Hold" listed no
// required fields, --dry-run sent only the transition id, and the real call
// answered 400 naming customfield_10500. The refusal is turned into the
// field's own name and the exact retry.
func TestTransitionNamesAFieldAWorkflowValidatorDemanded(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	h.transitions = `{"transitions":[{"id":"111","name":"On Hold","to":{"name":"On Hold"},"fields":{
	  "customfield_10500":{"name":"Hold Reason","required":false,"schema":{"type":"string"},"operations":["set"]}}}]}`
	h.failPath = "/rest/api/2/issue/PROJ-100/transitions"
	h.failBody = `{"errorMessages":[],"errors":{"customfield_10500":"Hold Reason is required."}}`
	err := h.run(t, issueTransitionRegistration(), "PROJ-100", "On Hold")
	if err == nil {
		t.Fatal("a refused transition reported success")
	}
	for _, want := range []string{
		"Hold Reason is required.", // the server's own words survive
		`antler issue transition PROJ-100 "On Hold" --field "Hold Reason=<value>"`,
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

// The retry repeats what the refused call was given. One that kept only the
// demanded field would drop the comment and the other values without a word.
func TestTransitionRetryKeepsTheFlagsAlreadyGiven(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	h.transitions = `{"transitions":[{"id":"111","name":"On Hold","to":{"name":"On Hold"},"fields":{
	  "customfield_10400":{"name":"Hold Until","required":false,"schema":{"type":"string"},"operations":["set"]},
	  "customfield_10500":{"name":"Hold Reason","required":false,"schema":{"type":"string"},"operations":["set"]}}}]}`
	h.failPath = "/rest/api/2/issue/PROJ-100/transitions"
	h.failBody = `{"errorMessages":[],"errors":{"customfield_10500":"Hold Reason is required."}}`
	err := h.run(t, issueTransitionRegistration(), "PROJ-100", "On Hold",
		"-c", "why", "--field", "Hold Until=Friday")
	if err == nil {
		t.Fatal("a refused transition reported success")
	}
	want := `antler issue transition PROJ-100 "On Hold" -c "why" --field "Hold Until=Friday" --field "Hold Reason=<value>"`
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error lacks %q:\n%v", want, err)
	}
}

// A value a shell would expand inside double quotes is single-quoted in the
// retry, so pasting the line sends what was typed, not what $HOME is.
func TestTransitionRetryQuotesAValueTheShellWouldExpand(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	h.transitions = `{"transitions":[{"id":"111","name":"On Hold","to":{"name":"On Hold"},"fields":{
	  "customfield_10500":{"name":"Hold Reason","required":false,"schema":{"type":"string"},"operations":["set"]}}}]}`
	h.failPath = "/rest/api/2/issue/PROJ-100/transitions"
	h.failBody = `{"errorMessages":[],"errors":{"customfield_10500":"Hold Reason is required."}}`
	err := h.run(t, issueTransitionRegistration(), "PROJ-100", "On Hold", "-c", "it's in $HOME")
	if err == nil {
		t.Fatal("a refused transition reported success")
	}
	want := `antler issue transition PROJ-100 "On Hold" -c 'it'\''s in $HOME' --field "Hold Reason=<value>"`
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error lacks %q:\n%v", want, err)
	}
}

// A field the screen does not carry has no name to give, and --field would
// refuse it anyway, so the hint says that rather than inventing a retry.
func TestTransitionSaysWhenTheDemandedFieldIsNotOnItsScreen(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	h.failPath = "/rest/api/2/issue/PROJ-100/transitions"
	h.failBody = `{"errorMessages":[],"errors":{"customfield_10500":"Hold Reason is required."}}`
	err := h.run(t, issueTransitionRegistration(), "PROJ-100", "Done")
	if err == nil {
		t.Fatal("a refused transition reported success")
	}
	if !strings.Contains(err.Error(), "customfield_10500 is not on this transition's screen") {
		t.Errorf("error does not say the field is off the screen:\n%v", err)
	}
	if strings.Contains(err.Error(), "retry with") {
		t.Errorf("error offers a --field retry that would be refused:\n%v", err)
	}
}

// The hint is text added to the server's refusal, not a replacement for it:
// the status underneath is still there for anything that asks.
func TestTransitionHintKeepsTheStatusInTheChain(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	h.failPath = "/rest/api/2/issue/PROJ-100/transitions"
	h.failBody = `{"errorMessages":[],"errors":{"customfield_10500":"Hold Reason is required."}}`
	err := h.run(t, issueTransitionRegistration(), "PROJ-100", "Done")
	if got := transport.StatusOf(err); got != 400 {
		t.Errorf("StatusOf the hinted error is %d, want 400: %v", got, err)
	}
}

// A field that was sent and is still named in the refusal had its VALUE
// refused; telling the person to pass it again would send them in a circle.
func TestTransitionDoesNotAskAgainForAFieldItSent(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	h.transitions = `{"transitions":[{"id":"111","name":"On Hold","to":{"name":"On Hold"},"fields":{
	  "customfield_10500":{"name":"Hold Reason","required":false,"schema":{"type":"string"},"operations":["set"]}}}]}`
	h.failPath = "/rest/api/2/issue/PROJ-100/transitions"
	h.failBody = `{"errorMessages":[],"errors":{"customfield_10500":"Hold Reason is too long."}}`
	err := h.run(t, issueTransitionRegistration(), "PROJ-100", "On Hold", "--field", "Hold Reason=x")
	if err == nil {
		t.Fatal("a refused transition reported success")
	}
	if !strings.Contains(err.Error(), "Jira refused the value given for Hold Reason.") {
		t.Errorf("error does not say the value was refused:\n%v", err)
	}
	if strings.Contains(err.Error(), "retry with") || strings.Contains(err.Error(), "did not mark required") {
		t.Errorf("error asks again for a field that was sent:\n%v", err)
	}
}

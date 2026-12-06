package gitlabv4

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// sent is one request the adapter made, captured whole.
//
// --dry-run cannot see a request and neither can a fixture replay, so where a
// write's correctness IS the request -- which fields a position carries, what a
// nil Reviewers means -- the only way to grade it is to assert what arrived.
// Rail 11's test does the same thing for Bitbucket.
type sent struct {
	method string
	path   string
	query  string
	body   map[string]any
}

type recorder struct{ calls []sent }

func (r *recorder) Send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, bool, error) {
	c := sent{method: method, path: path}
	if len(q) > 0 {
		c.query = strings.Join(q["resolved"], ",")
	}
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, false, err
		}
		_ = json.Unmarshal(raw, &c.body)
	}
	r.calls = append(r.calls, c)
	return []byte(`{"id": 7, "iid": 7, "title": "t", "state": "opened", "web_url": "u", "notes": [{"id": 9, "body": "b"}]}`), true, nil
}

func (r *recorder) last(t *testing.T) sent {
	t.Helper()
	if len(r.calls) == 0 {
		t.Fatal("the adapter sent nothing")
	}
	return r.calls[len(r.calls)-1]
}

// writeHarness serves reads and records every write.
//
// The two read shapes are routed apart because they genuinely differ: the merge
// request is an object carrying diff_refs, and /diffs is an ARRAY of one
// unified-diff string per file. Serving one body for both is what made the
// first version of this test fail with a decode error rather than an
// assertion.
func writeHarness(t *testing.T, mr string, diffs ...string) (*Adapter, *recorder) {
	t.Helper()
	files := "[]"
	if len(diffs) > 0 {
		files = diffs[0]
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/diffs") {
			_, _ = w.Write([]byte(files))
			return
		}
		_, _ = w.Write([]byte(mr))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{
		Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab",
	}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	rec := &recorder{}
	return NewWriter(c, "code.example.invalid", "test-code", rec), rec
}

// The measured contract: an added line carries new_line ALONE, a removed line
// old_line alone, and an unchanged line both. Sending the wrong pair is a 400
// from the server -- so this grades the one thing that decides whether the
// request is even legal.
//
// The numbers come from the diff model rather than from the caller, which is
// what makes a range's line_code right: that field is NOT validated by GitLab
// and is stored however it arrives.
func TestPrepareAnchorSendsOnlyTheFieldsTheLineKindAllows(t *testing.T) {
	const mr = `{
	  "iid": 43, "title": "t", "state": "opened",
	  "diff_refs": {"base_sha": "aaa", "start_sha": "aaa", "head_sha": "bbb"}
	}`
	const diffs = `[{
	  "old_path": "README.md", "new_path": "README.md",
	  "diff": "@@ -31,4 +29,5 @@\n context one\n context two\n+added line\n context three\n-gone\n"
	}]`
	for _, tc := range []struct {
		name              string
		line              int
		lineType          string
		wantKeys, unwant  []string
		wantOld, wantNew  int
		checkOld, checkNw bool
	}{
		{name: "added", line: 31, lineType: "added",
			wantKeys: []string{"new_line"}, unwant: []string{"old_line"},
			wantNew: 31, checkNw: true},
		{name: "context", line: 30, lineType: "context",
			wantKeys: []string{"old_line", "new_line"},
			wantOld:  32, wantNew: 30, checkOld: true, checkNw: true},
		{name: "removed", line: 34, lineType: "removed",
			wantKeys: []string{"old_line"}, unwant: []string{"new_line"},
			wantOld: 34, checkOld: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := writeHarness(t, mr, diffs)
			got, err := a.PrepareAnchor(context.Background(), forge.ParseRepoRef("g/p"), "43",
				forge.AnchorRequest{File: "README.md", Line: tc.line, LineType: tc.lineType})
			if err != nil {
				t.Fatalf("a %s line at %d was refused: %v", tc.lineType, tc.line, err)
			}
			raw, err := json.Marshal(got.Wire())
			if err != nil {
				t.Fatal(err)
			}
			var pos map[string]any
			if err := json.Unmarshal(raw, &pos); err != nil {
				t.Fatal(err)
			}
			for _, k := range tc.wantKeys {
				if _, ok := pos[k]; !ok {
					t.Errorf("a %s line's position must carry %s: %s", tc.lineType, k, raw)
				}
			}
			for _, k := range tc.unwant {
				if _, ok := pos[k]; ok {
					t.Errorf("a %s line's position must NOT carry %s (the server answers 400): %s",
						tc.lineType, k, raw)
				}
			}
			if tc.checkOld && int(pos["old_line"].(float64)) != tc.wantOld {
				t.Errorf("old_line = %v, want %d", pos["old_line"], tc.wantOld)
			}
			if tc.checkNw && int(pos["new_line"].(float64)) != tc.wantNew {
				t.Errorf("new_line = %v, want %d", pos["new_line"], tc.wantNew)
			}
			for _, k := range []string{"base_sha", "start_sha", "head_sha"} {
				if str(pos[k]) == "" {
					t.Errorf("%s is mandatory on every position: %s", k, raw)
				}
			}
		})
	}
}

// line_code is the one field GitLab does not check, so it is the one a test has
// to. SHA1 of the PLAIN new path, then source and destination -- and for an
// added line the source is the NEXT UNCONSUMED line, which is what five real
// notes written through the web UI carry.
func TestARangeCarriesTheLineCodeTheServerWillNotCheck(t *testing.T) {
	const mr = `{
	  "iid": 43, "title": "t", "state": "opened",
	  "diff_refs": {"base_sha": "aaa", "start_sha": "aaa", "head_sha": "bbb"}
	}`
	const diffs = `[{
	  "old_path": "README.md", "new_path": "README.md",
	  "diff": "@@ -31,4 +29,5 @@\n context one\n context two\n+added line\n context three\n"
	}]`
	a, _ := writeHarness(t, mr, diffs)
	got, err := a.PrepareAnchor(context.Background(), forge.ParseRepoRef("g/p"), "43",
		forge.AnchorRequest{
			File: "README.md", Line: 29, LineType: "context",
			LineTo: 31, LineToType: "added", Given: true,
		})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got.Wire())
	var pos map[string]any
	_ = json.Unmarshal(raw, &pos)
	lr, ok := pos["line_range"].(map[string]any)
	if !ok {
		t.Fatalf("a range must carry line_range: %s", raw)
	}
	end, _ := lr["end"].(map[string]any)
	// SHA1("README.md") = 8ec9a00b..., the added line is destination 31, and
	// the next unconsumed source at that point is 33.
	const want = "8ec9a00bfd09b3190ac6b22251dbb1aa95a0579d_33_31"
	if got := str(end["line_code"]); got != want {
		t.Errorf("range end line_code = %q, want %q -- a wrong one is accepted and the comment lands nowhere", got, want)
	}
	if str(end["type"]) != "new" {
		t.Errorf("an added line's range end is type %q, want \"new\"", end["type"])
	}
	if end["old_line"] != nil {
		t.Errorf("an added line's range end must carry a null old_line, got %v", end["old_line"])
	}
	// The position itself points at the range's END, the same way round as
	// Bitbucket's multilineMarker.
	if int(pos["new_line"].(float64)) != 31 {
		t.Errorf("the position should point at the range's end line 31, got %v", pos["new_line"])
	}
}

// GitLab's PUT is a patch: omitting reviewer_ids leaves the reviewers alone,
// and sending an empty array clears them. That is rail 11 arrived at from the
// other direction -- the Bitbucket adapter must re-send the list it read, and
// this one must not send the field at all.
func TestEditPRSendsNoReviewerFieldWhenNoneWereAskedFor(t *testing.T) {
	a, rec := writeHarness(t, `{"iid": 43, "title": "t", "state": "opened"}`)
	desc := "only the description"
	if _, err := a.EditPR(context.Background(), forge.ParseRepoRef("g/p"), "43",
		forge.EditIntent{Description: &desc}); err != nil {
		t.Fatal(err)
	}
	got := rec.last(t)
	if _, ok := got.body["reviewer_ids"]; ok {
		t.Errorf("a description-only edit sent reviewer_ids, which would replace the reviewers: %v", got.body)
	}
	if got.body["description"] != desc {
		t.Errorf("description = %v, want %q", got.body["description"], desc)
	}
}

// reviewer_ids REPLACES the set, so a list that went out with one login
// missing took that reviewer off: userID swallowed every failure and the
// survivors were sent. A login that does not resolve -- the lookup failing, or
// the directory not knowing it -- now refuses the whole edit by name, and
// nothing is sent.
func TestEditPRRefusesAReviewerListItCannotResolveWhole(t *testing.T) {
	for _, tc := range []struct{ name, bad string }{
		{"lookup fails", "b.dev"},
		{"unknown login", "ghost.dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Query().Get("username") {
				case "a.dev":
					_, _ = w.Write([]byte(`[{"id": 11, "username": "a.dev"}]`))
				case "b.dev":
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"message": "500 Internal Server Error"}`))
				default:
					_, _ = w.Write([]byte(`[]`))
				}
			}))
			t.Cleanup(srv.Close)
			c, err := transport.New(config.Target{
				Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab",
			}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
			if err != nil {
				t.Fatal(err)
			}
			c.SetSchemeForTest("http", srv.Client())
			rec := &recorder{}
			a := NewWriter(c, "code.example.invalid", "test-code", rec)
			_, err = a.EditPR(context.Background(), forge.ParseRepoRef("g/p"), "43",
				forge.EditIntent{Reviewers: []string{"a.dev", tc.bad}})
			if err == nil || !strings.Contains(err.Error(), tc.bad) {
				t.Fatalf("err = %v, want a refusal naming %s", err, tc.bad)
			}
			if len(rec.calls) != 0 {
				t.Fatalf("a reviewer list missing %s was sent: %v", tc.bad, rec.calls)
			}
		})
	}
}

// A create used to drop a reviewer login it could not resolve and open the
// merge request without them, saying nothing (P1-C): the person asked for a
// review that was never requested. It is refused by name now, before
// anything is sent, the rule EditPR keeps -- and a dry run, whose sender
// prints rather than sends, refuses the same way, since the refusal comes
// first.
func TestCreatePRRefusesAReviewerItCannotResolve(t *testing.T) {
	for _, tc := range []struct{ name, bad string }{
		{"lookup fails", "b.dev"},
		{"unknown login", "ghost.dev"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.URL.Query().Get("username") {
				case "a.dev":
					_, _ = w.Write([]byte(`[{"id": 11, "username": "a.dev"}]`))
				case "b.dev":
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"message": "500 Internal Server Error"}`))
				default:
					_, _ = w.Write([]byte(`[]`))
				}
			}))
			t.Cleanup(srv.Close)
			c, err := transport.New(config.Target{
				Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "gitlab",
			}, secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
			if err != nil {
				t.Fatal(err)
			}
			c.SetSchemeForTest("http", srv.Client())
			rec := &recorder{}
			a := NewWriter(c, "code.example.invalid", "test-code", rec)
			_, err = a.CreatePR(context.Background(), forge.ParseRepoRef("g/p"), forge.CreateIntent{
				Source: "refs/heads/feature/x", Target: "refs/heads/main", Title: "t",
				Reviewers: []string{"a.dev", tc.bad},
			})
			if err == nil || !strings.Contains(err.Error(), tc.bad) || !strings.Contains(err.Error(), "nothing was sent") {
				t.Fatalf("err = %v, want a refusal naming %s and saying nothing was sent", err, tc.bad)
			}
			if len(rec.calls) != 0 {
				t.Fatalf("a create missing reviewer %s was sent: %v", tc.bad, rec.calls)
			}
		})
	}
}

// A draft is a title prefix on GitLab, not a field, so flipping it has to carry
// the title -- and must not accumulate prefixes on a title that already has one.
func TestDraftIsATitlePrefixAndDoesNotStack(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Add the thing", "Draft: Add the thing"},
		{"Draft: Add the thing", "Draft: Add the thing"},
	} {
		a, rec := writeHarness(t, `{"iid": 43, "title": "t", "state": "opened"}`)
		draft := true
		title := tc.in
		if _, err := a.EditPR(context.Background(), forge.ParseRepoRef("g/p"), "43",
			forge.EditIntent{Title: &title, Draft: &draft}); err != nil {
			t.Fatal(err)
		}
		if got := rec.last(t).body["title"]; got != tc.want {
			t.Errorf("title %q with draft=true became %v, want %q", tc.in, got, tc.want)
		}
	}
	a, rec := writeHarness(t, `{"iid": 43, "title": "t", "state": "opened"}`)
	off, title := false, "Draft: Add the thing"
	if _, err := a.EditPR(context.Background(), forge.ParseRepoRef("g/p"), "43",
		forge.EditIntent{Title: &title, Draft: &off}); err != nil {
		t.Fatal(err)
	}
	if got := rec.last(t).body["title"]; got != "Add the thing" {
		t.Errorf("publishing a draft left the title as %v, want the prefix removed", got)
	}
}

// needs-work is refused rather than mapped onto unapprove: a reviewer who asked
// to block a merge and was recorded as merely not-approving has no way to tell.
func TestNeedsWorkIsRefusedByName(t *testing.T) {
	a, rec := writeHarness(t, `{}`)
	_, err := a.Review(context.Background(), forge.ParseRepoRef("g/p"), "43", "needs-work")
	if err == nil {
		t.Fatal("expected a refusal: GitLab has no needs-work verdict")
	}
	if !strings.Contains(err.Error(), "needs-work") {
		t.Errorf("refusal %q should name the verdict it cannot express", err)
	}
	if len(rec.calls) != 0 {
		t.Errorf("nothing may be sent for a verdict this forge cannot express, sent %d", len(rec.calls))
	}
}

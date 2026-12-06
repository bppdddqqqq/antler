package gitlabv4

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

type scriptedRequest struct {
	method, path string
	body         any
}

// script is a Sender for a write made of several requests: it keeps every
// one, answers each from replies in order, fails the one at failAt, and
// under dryRun answers sent=false the way the gate does for --dry-run.
type script struct {
	sent    []scriptedRequest
	replies []string
	failAt  int // 1-based; 0 never fails
	dryRun  bool
}

var errRefused = errors.New("413 request entity too large")

func (s *script) Send(_ context.Context, method, path string, _ url.Values, body any) ([]byte, bool, error) {
	s.sent = append(s.sent, scriptedRequest{method, path, body})
	n := len(s.sent)
	if n == s.failAt {
		return nil, false, errRefused
	}
	if s.dryRun {
		return nil, false, nil
	}
	return []byte(s.replies[n-1]), true, nil
}

// uploadReply is POST /projects/:id/uploads' reply as gitlab.com sent it on
// 2026-09-30 -- measured, and it matched the documented shape field for
// field, id included. The secret and project id here are invented: the real
// secret is what grants access to the uploaded file.
func uploadReply(id int, secret, name string) string {
	return fmt.Sprintf(`{"id":%d,"alt":%q,"url":"/uploads/%s/%s",`+
		`"full_path":"/-/project/77/uploads/%s/%s","markdown":"[%s](/uploads/%s/%s)"}`,
		id, name, secret, name, secret, name, name, secret, name)
}

func attacher(t *testing.T, s *script) *Adapter {
	t.Helper()
	a, _ := body(t, []string{oneProject}, `{}`)
	a.sender = s
	return a
}

var twoFiles = []tracker.Upload{
	{Name: "tm.log", Content: []byte("line one\n")},
	{Name: "b.zip", Content: []byte{0, 1, 2}},
}

// GitLab takes ONE file per upload and keeps it as a project file, which
// nothing on the issue shows until a note links it. So an attach is N
// uploads and then one note, in that order, and the note's body is the
// links GitLab itself returned -- one per line and nothing else, because a
// note is prose other people read and the tool has no business signing it.
func TestAttachUploadsEachFileThenPostsOneNoteLinkingThem(t *testing.T) {
	s := &script{replies: []string{
		uploadReply(5, "aaa", "tm.log"),
		uploadReply(6, "bbb", "b.zip"),
		`{"id":9001,"body":"..."}`,
	}}
	got, err := attacher(t, s).Attach(context.Background(), "acme/widgets#42", twoFiles)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.sent) != 3 {
		t.Fatalf("%d requests, want 3: %+v", len(s.sent), s.sent)
	}
	for i, want := range []string{
		"POST /api/v4/projects/acme%2Fwidgets/uploads",
		"POST /api/v4/projects/acme%2Fwidgets/uploads",
		"POST /api/v4/projects/acme%2Fwidgets/issues/42/notes",
	} {
		if g := s.sent[i].method + " " + s.sent[i].path; g != want {
			t.Errorf("request %d = %s, want %s", i+1, g, want)
		}
	}
	for i, f := range twoFiles {
		m, ok := s.sent[i].body.(transport.Multipart)
		if !ok {
			t.Fatalf("upload %d body is %T", i+1, s.sent[i].body)
		}
		if m.Field != "file" || len(m.Files) != 1 || m.Files[0].Name != f.Name ||
			string(m.Files[0].Content) != string(f.Content) {
			t.Errorf("upload %d = %+v, want one %q part", i+1, m, f.Name)
		}
		// X-Atlassian-Token is Jira's; GitLab's upload takes no extra header.
		if len(m.Header) != 0 {
			t.Errorf("upload %d carries headers %v", i+1, m.Header)
		}
	}
	raw, _ := transport.MarshalNoEscape(s.sent[2].body)
	if want := `{"body":"[tm.log](/uploads/aaa/tm.log)\n[b.zip](/uploads/bbb/b.zip)"}`; string(raw) != want {
		t.Fatalf("note body %s, want %s", raw, want)
	}

	if got == nil || got.Note != "9001" || len(got.Attachments) != 2 {
		t.Fatalf("result %+v", got)
	}
	a0 := got.Attachments[0]
	if a0.ID != "5" || a0.Filename != "tm.log" || a0.Size == nil || *a0.Size != 9 ||
		!strings.HasSuffix(a0.URL, "/-/project/77/uploads/aaa/tm.log") {
		t.Fatalf("first attachment %+v", a0)
	}
	var doc struct {
		Uploads []json.RawMessage `json:"uploads"`
		Note    json.RawMessage   `json:"note"`
	}
	if err := json.Unmarshal(got.Raw, &doc); err != nil || len(doc.Uploads) != 2 || string(doc.Note) != `{"id":9001,"body":"..."}` {
		t.Fatalf("raw %s (%v)", got.Raw, err)
	}
}

// Under --dry-run no upload answers, so there is no link to put in the note
// -- and the note is still printed, with a placeholder naming which upload's
// link goes where, because a dry run that hid the second request would be
// hiding half the write.
func TestAttachUnderADryRunPrintsEveryRequestWithPlaceholderLinks(t *testing.T) {
	s := &script{dryRun: true}
	got, err := attacher(t, s).Attach(context.Background(), "#42", twoFiles)
	if got != nil || err != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	if len(s.sent) != 3 {
		t.Fatalf("%d requests shown, want all 3", len(s.sent))
	}
	raw, _ := transport.MarshalNoEscape(s.sent[2].body)
	if want := `{"body":"[tm.log](<link from upload 1>)\n[b.zip](<link from upload 2>)"}`; string(raw) != want {
		t.Fatalf("note body %s, want %s", raw, want)
	}
}

// An upload that fails after another succeeded leaves a project file no note
// links, and GitLab's API gives a token no way to delete it. The error says
// which files that is, so nobody is left to discover it.
func TestAFailedUploadNamesTheFilesAlreadyUploaded(t *testing.T) {
	s := &script{failAt: 2, replies: []string{uploadReply(5, "aaa", "tm.log")}}
	_, err := attacher(t, s).Attach(context.Background(), "#42", twoFiles)
	if !errors.Is(err, errRefused) {
		t.Fatalf("err %v does not wrap the server's refusal", err)
	}
	for _, want := range []string{"b.zip", "tm.log", "no note links"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not mention %q:\n%v", want, err)
		}
	}
	if len(s.sent) != 2 {
		t.Fatalf("%d requests; nothing should follow a failed upload", len(s.sent))
	}
}

// Every upload landed and the note did not: the files exist and nothing shows
// them. The links are printed so they can be posted by hand.
func TestAFailedNotePrintsTheLinksItWouldHavePosted(t *testing.T) {
	s := &script{failAt: 3, replies: []string{
		uploadReply(5, "aaa", "tm.log"), uploadReply(6, "bbb", "b.zip"),
	}}
	_, err := attacher(t, s).Attach(context.Background(), "#42", twoFiles)
	if !errors.Is(err, errRefused) {
		t.Fatalf("err %v does not wrap the server's refusal", err)
	}
	for _, want := range []string{"[tm.log](/uploads/aaa/tm.log)", "[b.zip](/uploads/bbb/b.zip)"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error does not carry %q:\n%v", want, err)
		}
	}
}

// An upload GitLab answered without a link cannot be put in a note, and
// guessing one would post a link to nowhere.
func TestAnUploadReplyWithNoLinkIsRefusedRatherThanGuessed(t *testing.T) {
	s := &script{replies: []string{`{"id":5}`}}
	_, err := attacher(t, s).Attach(context.Background(), "#42", twoFiles[:1])
	if err == nil || !strings.Contains(err.Error(), "no link") {
		t.Fatalf("err %v", err)
	}
	if len(s.sent) != 1 {
		t.Fatalf("%d requests; the note must not be posted", len(s.sent))
	}
}

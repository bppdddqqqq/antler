package jirav2

import (
	"context"
	"net/url"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

type sentRequest struct {
	method, path string
	body         any
}

type captureSender struct{ sent []sentRequest }

func (s *captureSender) Send(_ context.Context, method, path string, _ url.Values, body any) ([]byte, bool, error) {
	s.sent = append(s.sent, sentRequest{method, path, body})
	return []byte(`[{"id":"10","filename":"tm.log","size":3,"content":"https://jira.example.invalid/secure/attachment/10/tm.log"}]`), true, nil
}

// Jira takes an attachment as a form, one "file" part per file, in ONE
// request -- and refuses it with 403 "XSRF check failed" unless the request
// carries X-Atlassian-Token: no-check. The header is the adapter's to name,
// being Jira's rule rather than HTTP's, which is why it rides on the body.
func TestAttachPostsEveryFileAsOneFormWithTheXSRFHeader(t *testing.T) {
	s := &captureSender{}
	a := NewWriter(adapterOn(t, "jira.example.invalid", "").c, "", s)
	var w tracker.IssueWriter = a
	at, ok := w.(tracker.IssueAttacher)
	if !ok {
		t.Fatal("the Jira adapter does not offer IssueAttacher")
	}
	got, err := at.Attach(context.Background(), "PROJ-1", []tracker.Upload{
		{Name: "tm.log", Content: []byte("abc")},
		{Name: "b.zip", Content: []byte{0}},
	})
	if err != nil || got == nil {
		t.Fatalf("got %+v, %v", got, err)
	}
	// The reply is decoded by the listing's own decoder, so an uploaded
	// attachment is the same model `antler issue attachments` would print.
	if len(got.Attachments) != 1 || got.Attachments[0].ID != "10" || got.Attachments[0].Filename != "tm.log" ||
		got.Attachments[0].ContentPath != "/secure/attachment/10/tm.log" || got.Note != "" || len(got.Raw) == 0 {
		t.Fatalf("result %+v", got)
	}
	if len(s.sent) != 1 {
		t.Fatalf("%d requests, want one", len(s.sent))
	}
	r := s.sent[0]
	if r.method != "POST" || r.path != "/rest/api/2/issue/PROJ-1/attachments" {
		t.Fatalf("sent %s %s", r.method, r.path)
	}
	m, ok := r.body.(transport.Multipart)
	if !ok {
		t.Fatalf("body is %T, want transport.Multipart", r.body)
	}
	if m.Field != "file" || m.Header["X-Atlassian-Token"] != "no-check" {
		t.Fatalf("field %q, header %v", m.Field, m.Header)
	}
	if len(m.Files) != 2 || m.Files[0].Name != "tm.log" || string(m.Files[0].Content) != "abc" ||
		m.Files[1].Name != "b.zip" || string(m.Files[1].Content) != "\x00" {
		t.Fatalf("files %+v", m.Files)
	}
}

// --dry-run is a Sender answering sent=false, and every Jira write reads that
// as "stop here, without complaint".
func TestAttachUnderADryRunReturnsNothing(t *testing.T) {
	a := NewWriter(adapterOn(t, "jira.example.invalid", "").c, "", dryRunSender{})
	got, err := a.Attach(context.Background(), "PROJ-1", []tracker.Upload{{Name: "a", Content: []byte("x")}})
	if got != nil || err != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
}

type dryRunSender struct{}

func (dryRunSender) Send(context.Context, string, string, url.Values, any) ([]byte, bool, error) {
	return nil, false, nil
}

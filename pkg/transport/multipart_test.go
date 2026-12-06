package transport

import (
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type receivedPart struct {
	field, filename, content string
}

// multipartServer records what a multipart Send put on the wire: the headers
// and every part, decoded by the standard library's own reader rather than by
// anything this package wrote -- a test that parsed with the writer's own
// assumptions would agree with any mistake the writer made.
func multipartServer(t *testing.T, header *http.Header, parts *[]receivedPart) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*header = r.Header.Clone()
		mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "multipart/form-data" {
			t.Errorf("Content-Type %q is not multipart/form-data (%v)", r.Header.Get("Content-Type"), err)
			w.WriteHeader(http.StatusUnsupportedMediaType)
			return
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		for {
			p, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Errorf("reading part: %v", err)
				break
			}
			b, _ := io.ReadAll(p)
			*parts = append(*parts, receivedPart{p.FormName(), p.FileName(), string(b)})
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`[{"id":"1"}]`))
	}))
}

// A Jira attachment upload is the first body that is not a JSON document,
// and it needs a header nothing else sends. Both are what the server checks:
// without X-Atlassian-Token Jira answers 403 "XSRF check failed", and a body
// labelled application/json is not read as files at all.
func TestSendPostsAMultipartBodyWithItsOwnHeaders(t *testing.T) {
	var header http.Header
	var parts []receivedPart
	srv := multipartServer(t, &header, &parts)
	defer srv.Close()

	body := Multipart{
		Field:  "file",
		Files:  []File{{Name: "tm.log", Content: []byte("line one\nline two\n")}, {Name: "b.zip", Content: []byte{0, 1, 2}}},
		Header: map[string]string{"X-Atlassian-Token": "no-check"},
	}
	raw, err := newTestClient(t, srv).Send(context.Background(), "POST", "/rest/api/2/issue/PROJ-1/attachments", nil, body)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != `[{"id":"1"}]` {
		t.Fatalf("reply %s", raw)
	}
	if got := header.Get("X-Atlassian-Token"); got != "no-check" {
		t.Fatalf("X-Atlassian-Token = %q, want no-check", got)
	}
	want := []receivedPart{
		{"file", "tm.log", "line one\nline two\n"},
		{"file", "b.zip", "\x00\x01\x02"},
	}
	if len(parts) != len(want) {
		t.Fatalf("got %d parts %+v, want %d", len(parts), parts, len(want))
	}
	for i := range want {
		if parts[i] != want[i] {
			t.Fatalf("part %d = %+v, want %+v", i, parts[i], want[i])
		}
	}
}

// The extra headers are the adapter's, and the credential is this package's.
// An adapter naming an auth header -- by mistake or otherwise -- must not be
// able to replace the one the source is configured for, or to decide what the
// body is labelled as.
func TestAMultipartHeaderCannotReplaceTheCredentialOrTheContentType(t *testing.T) {
	var header http.Header
	var parts []receivedPart
	srv := multipartServer(t, &header, &parts)
	defer srv.Close()

	body := Multipart{
		Field: "file",
		Files: []File{{Name: "a.txt", Content: []byte("x")}},
		Header: map[string]string{
			"Authorization": "Bearer someone-else",
			"PRIVATE-TOKEN": "someone-else",
			"Content-Type":  "application/json",
		},
	}
	if _, err := newTestClient(t, srv).Send(context.Background(), "POST", "/x", nil, body); err != nil {
		t.Fatal(err)
	}
	if got := header.Get("Authorization"); got != "Bearer "+fakeToken {
		t.Fatalf("Authorization = %q, want the configured credential", got)
	}
	if got := header.Get("PRIVATE-TOKEN"); got != "" {
		t.Fatalf("PRIVATE-TOKEN = %q reached the server", got)
	}
	if ct := header.Get("Content-Type"); !strings.HasPrefix(ct, "multipart/form-data; boundary=") {
		t.Fatalf("Content-Type = %q", ct)
	}
}

// A filename is the one piece of the body a person chose, so it is the one
// place a quote or a newline could forge a part header. mime/multipart escapes
// the quote; this pins that the name survives the round trip intact.
func TestAFilenameWithAQuoteSurvivesTheRoundTrip(t *testing.T) {
	var header http.Header
	var parts []receivedPart
	srv := multipartServer(t, &header, &parts)
	defer srv.Close()

	body := Multipart{Field: "file", Files: []File{{Name: `say "hi".txt`, Content: []byte("x")}}}
	if _, err := newTestClient(t, srv).Send(context.Background(), "POST", "/x", nil, body); err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 || parts[0].filename != `say "hi".txt` {
		t.Fatalf("parts %+v", parts)
	}
}

// An upload is the one body big enough to outlast the client's 30 seconds
// while it is still being WRITTEN, so it gets a limit scaled to its size --
// and when that is exceeded anyway, the server may already hold the file, so
// the refusal must not read as "the VPN is down" and invite a second copy.
func TestAnUploadGetsItsOwnLimitAndATimeoutSaysItMayHaveLanded(t *testing.T) {
	if d := uploadTimeout(100 << 20); d < 5*time.Minute {
		t.Fatalf("a 100 MB upload is allowed %s; at 256 KiB/s it needs over six minutes", d)
	}
	if d := uploadTimeout(0); d != 30*time.Second {
		t.Fatalf("an empty upload is allowed %s, want the ordinary 30s", d)
	}

	old := uploadTimeout
	uploadTimeout = func(int) time.Duration { return 50 * time.Millisecond }
	t.Cleanup(func() { uploadTimeout = old })
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body) // the server has every byte ...
		<-release          // ... and answers too late
	}))
	defer srv.Close()
	defer close(release)

	body := Multipart{Field: "file", Files: []File{{Name: "tm.log", Content: []byte("x")}}}
	_, err := newTestClient(t, srv).Send(context.Background(), "POST", "/rest/api/2/issue/PROJ-1/attachments", nil, body)
	if err == nil || !strings.Contains(err.Error(), "may have landed") {
		t.Fatalf("err %v, want it to say the upload may have landed", err)
	}
}

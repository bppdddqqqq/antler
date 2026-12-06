package write

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// CallReply stands behind the same gate as Call: the zero Approval is refused
// before anything leaves, and so is a write under the fixture seams.
func TestCallReplyRefusesTheZeroApprovalAndTheSeams(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("a request was sent without confirmation")
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	g := Gate{Yes: true, Stdout: io.Discard}
	if _, err := CallReply(context.Background(), c, g, Approval{}, "example.invalid", "POST", "/x", nil, nil); !errors.Is(err, ErrUnconfirmed) {
		t.Fatalf("got %v, want ErrUnconfirmed", err)
	}
	t.Setenv("ANTLER_HTTP_REPLAY", t.TempDir())
	if _, err := CallReply(context.Background(), c, g, approve(t, g), "h", "POST", "/x", nil, nil); err == nil ||
		!strings.Contains(err.Error(), "fixture seams cover reads only") {
		t.Fatalf("got %v", err)
	}
}

// A form's dry run prints the bytes that would go on the wire, and sends
// nothing: the client is nil, so reaching the network would panic.
func TestTheDryRunOfAFormPrintsItEncoded(t *testing.T) {
	g, out := gate(false, true, false, "")
	r, err := CallReply(context.Background(), nil, g, approve(t, g), "ci.example.invalid", "POST",
		"/job/x/buildWithParameters", nil, transport.Form(url.Values{"B": {"x y"}, "A": {"1"}}))
	if err != nil || r.Status != 0 {
		t.Fatalf("got %+v, %v", r, err)
	}
	for _, want := range []string{
		"  [dry-run] POST https://ci.example.invalid/job/x/buildWithParameters\n",
		"  [dry-run] body: application/x-www-form-urlencoded: A=1&B=x+y\n",
		"  [dry-run] nothing was sent.\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}

// CallReply hands back the status and headers, and says "sent." after them
// under --yes as Call does.
func TestCallReplyReturnsTheStatusAndHeaders(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "/queue/item/9/")
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	var out bytes.Buffer
	g := Gate{Yes: true, Stdout: &out}
	r, err := CallReply(context.Background(), c, g, approve(t, g), "example.invalid", "POST", "/job/x/build", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != http.StatusCreated || r.Header.Get("Location") != "/queue/item/9/" {
		t.Errorf("reply = %+v", r)
	}
	if !strings.Contains(out.String(), "  --yes given; sent.") {
		t.Errorf("no sent line:\n%s", out.String())
	}
}

package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// A Form body is sent form-encoded, not marshalled as JSON: Jenkins'
// buildWithParameters reads its parameters from a form and ignores a JSON
// document it was not asked for.
func TestSendReplyEncodesAFormBody(t *testing.T) {
	var ct, body, method string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, ct = r.Method, r.Header.Get("Content-Type")
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Location", "/queue/item/7/")
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	r, err := c.SendReply(context.Background(), "POST", "/job/x/buildWithParameters", nil,
		Form(url.Values{"A": {"1 2"}, "B": {"x&y"}}))
	if err != nil {
		t.Fatal(err)
	}
	if method != "POST" || ct != "application/x-www-form-urlencoded" {
		t.Errorf("sent %s with Content-Type %q", method, ct)
	}
	if body != "A=1+2&B=x%26y" {
		t.Errorf("body = %q", body)
	}
	if r.Status != http.StatusCreated || r.Header.Get("Location") != "/queue/item/7/" {
		t.Errorf("reply = %d %v", r.Status, r.Header)
	}
}

// SendReply hands a redirect back rather than following it. Jenkins answers a
// stop with 302 to the build's HTML page; following it turned a stop that
// landed into an "answered with HTML" failure, and followed a POST with a GET
// nobody asked for.
func TestSendReplyDoesNotFollowARedirect(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/job/x/1/stop" {
			http.Redirect(w, r, "/job/x/1/", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>build page</html>"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	r, err := c.SendReply(context.Background(), "POST", "/job/x/1/stop", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Errorf("%d requests reached the server, want 1", hits)
	}
	if r.Status != http.StatusFound || r.Header.Get("Location") != "/job/x/1/" {
		t.Errorf("reply = %d %v", r.Status, r.Header)
	}
}

// A refusal is still an error, carrying its status and body as Send's does, so
// a caller can read a 403's message.
func TestSendReplyReportsARefusalAsAStatusError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "No valid crumb was included in the request", http.StatusForbidden)
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	_, err := c.SendReply(context.Background(), "POST", "/job/x/build", nil, nil)
	if StatusOf(err) != http.StatusForbidden {
		t.Fatalf("err = %v", err)
	}
}

// The same redirect is two different answers. SendReply hands it back for its
// caller to judge, because a Jenkins stop answered 302 HAS landed; Send, whose
// callers read only a body, refuses it. Send used to follow it and return the
// next page's body as the write's answer (B3).
func TestSendRefusesTheRedirectSendReplyHandsBack(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
		if r.URL.Path == "/a" {
			http.Redirect(w, r, "/b", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()
	c := newTestClient(t, srv)
	if r, err := c.SendReply(context.Background(), "POST", "/a", nil, nil); err != nil || r.Status != http.StatusFound {
		t.Fatalf("SendReply: reply=%d err=%v", r.Status, err)
	}
	raw, err := c.Send(context.Background(), "POST", "/a", nil, nil)
	if !errors.Is(err, errWriteRedirected) {
		t.Fatalf("Send: raw=%s err=%v, want errWriteRedirected", raw, err)
	}
	if hits != 2 {
		t.Errorf("%d requests reached the server, want 2 -- one each, neither followed", hits)
	}
}

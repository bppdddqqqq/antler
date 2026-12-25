package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptrace"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// carrier answers in place of Go's own transport and keeps what it was sent.
type carrier struct {
	seen   []*http.Request
	answer func(*http.Request) (*http.Response, error)
}

func (c *carrier) RoundTrip(r *http.Request) (*http.Response, error) {
	c.seen = append(c.seen, r)
	return c.answer(r)
}

func answered(r *http.Request, status int, location string) *http.Response {
	h := http.Header{"Content-Type": {"application/json"}}
	if location != "" {
		h.Set("Location", location)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(strings.NewReader("{}")), Request: r}
}

func carriedClient(t *testing.T, c *carrier) *Client {
	t.Helper()
	client, err := New(config.Target{Name: "acme", Kind: "bitbucket", Host: "a.example.invalid", CredentialKey: "k"},
		stubStore{cred: Credential{Token: "tok", Host: "https://a.example.invalid"}}, Options{RoundTripper: c})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

type stubStore struct{ cred Credential }

func (s stubStore) Credential(string, string) (Credential, error) { return s.cred, nil }

// The rails sit above the connection: whoever carries a request, a redirect
// to another host still loses the credential, and a redirected write is still
// refused.
func TestACallersRoundTripperCarriesRequestsUnderTheSameRails(t *testing.T) {
	c := &carrier{answer: func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "a.example.invalid" {
			return answered(r, http.StatusFound, "https://b.example.invalid/landed"), nil
		}
		return answered(r, http.StatusOK, ""), nil
	}}
	client := carriedClient(t, c)
	resp, err := client.Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(c.seen) != 2 {
		t.Fatalf("%d requests carried, want the first and the redirect", len(c.seen))
	}
	if got := c.seen[0].Header.Get("Authorization"); got != "Bearer tok" {
		t.Errorf("the first request's Authorization = %q", got)
	}
	if got := c.seen[1].Header.Get("Authorization"); got != "" {
		t.Error("the credential followed a redirect to another host")
	}

	c.seen = nil
	if _, err := client.Send(context.Background(), "POST", "/x", nil, map[string]string{"a": "b"}); !errors.Is(err, errWriteRedirected) {
		t.Errorf("a redirected write: %v", err)
	}
	if len(c.seen) != 1 {
		t.Errorf("a redirected write was sent %d times", len(c.seen))
	}
}

func TestAnonymousUsesTheCallersRoundTripper(t *testing.T) {
	c := &carrier{answer: func(r *http.Request) (*http.Response, error) { return answered(r, http.StatusOK, ""), nil }}
	client := Anonymous(config.Target{Name: "acme", Host: "a.example.invalid"}, Options{RoundTripper: c})
	if _, err := client.Probe(context.Background(), "/x"); err != nil {
		t.Fatal(err)
	}
	if len(c.seen) != 1 {
		t.Errorf("%d requests carried", len(c.seen))
	}
}

// A caller that made the connection knows why it failed, and CauseOf hands
// that back without changing the sentence or what errors.Is answers.
func TestCauseOfIsTheCarriersOwnError(t *testing.T) {
	why := errors.New("the certificate is not trusted")
	c := &carrier{answer: func(*http.Request) (*http.Response, error) { return nil, why }}
	_, err := carriedClient(t, c).Do(context.Background(), "GET", "/x", nil, nil, "application/json")
	if !errors.Is(err, ErrUnreachable) {
		t.Fatalf("err = %v", err)
	}
	if !errors.Is(CauseOf(err), why) {
		t.Errorf("CauseOf = %v", CauseOf(err))
	}
	if errors.Is(err, why) || strings.Contains(err.Error(), why.Error()) {
		t.Error("the cause reached the chain or the sentence")
	}
	if CauseOf(ErrNotFound) != nil {
		t.Error("an answered request has a cause")
	}
}

// WroteHeaders is how a carrier says a write left, and it decides whether a
// lost answer may have landed.
func TestACarrierSaysWhetherAWriteLeft(t *testing.T) {
	for _, left := range []bool{false, true} {
		c := &carrier{answer: func(r *http.Request) (*http.Response, error) {
			if trace := httptrace.ContextClientTrace(r.Context()); left && trace != nil && trace.WroteHeaders != nil {
				trace.WroteHeaders()
			}
			return nil, errors.New("gone")
		}}
		_, err := carriedClient(t, c).Send(context.Background(), "POST", "/x", nil, map[string]string{"a": "b"})
		if got := errors.Is(err, ErrMayHaveLanded); got != left {
			t.Errorf("left=%v: %v", left, err)
		}
	}
}

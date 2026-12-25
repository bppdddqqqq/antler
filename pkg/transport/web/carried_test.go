//go:build antler_carried

package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// overGo carries this package's requests on net/http's connections.
type overGo struct{}

func (overGo) RoundTrip(r *Request) (*Response, error) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, r.URL.String(), r.Body)
	if err != nil {
		return nil, err
	}
	req.Header, req.ContentLength = http.Header(r.Header), r.ContentLength
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	return &Response{StatusCode: resp.StatusCode, Header: Header(resp.Header), Body: resp.Body, ContentLength: resp.ContentLength}, nil
}

// Every redirect is asked of net/http's client and of this one, and the
// servers must see the same requests, and the callers the same answer. The other
// host has another name, not only another port: to net/http that is one host.
func TestRedirectsAreFollowedAsNetHTTPFollowsThem(t *testing.T) {
	var seen []string
	note := func(where string, w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen = append(seen, fmt.Sprintf("%s %s %s body=%q auth=%q type=%q accept=%q referer=%q", where, r.Method, r.URL, b,
			r.Header.Get("Authorization"), r.Header.Get("Content-Type"), r.Header.Get("Accept"), r.Header.Get("Referer")))
	}
	var home, away *httptest.Server
	answer := func(where string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			note(where, w, r)
			q := r.URL.Query()
			if q.Get("to") == "" {
				fmt.Fprint(w, "the end")
				return
			}
			to := strings.NewReplacer("HOME", home.URL, "AWAY", strings.Replace(away.URL, "127.0.0.1", "localhost", 1)).Replace(q.Get("to"))
			if to != "nowhere" {
				w.Header().Set("Location", to)
			}
			var status int
			fmt.Sscan(q.Get("status"), &status)
			w.WriteHeader(status)
		}
	}
	home, away = httptest.NewServer(answer("home")), httptest.NewServer(answer("away"))
	defer home.Close()
	defer away.Close()

	for _, status := range []int{300, 301, 302, 303, 304, 307, 308} {
		for _, method := range []string{"GET", "HEAD", "POST", "PUT", "DELETE"} {
			for _, body := range []string{"none", "bytes", "once"} {
				for _, to := range []string{"/end", "end?x=1", "HOME/end", "AWAY/end", "nowhere", "%zz",
					"AWAY/?status=302&to=" + url.QueryEscape("HOME/end"), "/?status=307&to=/end"} {
					if body != "none" && (method == "GET" || method == "HEAD") {
						continue
					}
					name := fmt.Sprintf("%d %s %s to %s", status, method, body, to)
					address := home.URL + "/a/b?status=" + fmt.Sprint(status) + "&to=" + url.QueryEscape(to)
					payload := func() io.Reader {
						switch body {
						case "bytes":
							return bytes.NewReader([]byte(`{"a":1}`))
						case "once":
							return io.MultiReader(strings.NewReader("once"))
						}
						return nil
					}
					header := map[string]string{"Authorization": "Bearer t", "Content-Type": "application/json", "Accept": "x"}

					seen = nil
					theirs, err := http.NewRequest(method, address, payload())
					if err != nil {
						t.Fatal(err)
					}
					for k, v := range header {
						theirs.Header.Set(k, v)
					}
					r1, err1 := (&http.Client{}).Do(theirs)
					want, wantEnd := strings.Join(seen, "\n"), "failed"
					if err1 == nil {
						b, _ := io.ReadAll(r1.Body)
						r1.Body.Close()
						wantEnd = fmt.Sprint(r1.StatusCode, string(b))
					}

					seen = nil
					ours, err := NewRequest(context.Background(), method, address, payload())
					if err != nil {
						t.Fatal(err)
					}
					for k, v := range header {
						ours.Header.Set(k, v)
					}
					r2, err2 := (&Client{Transport: overGo{}}).Do(ours)
					got, gotEnd := strings.Join(seen, "\n"), "failed"
					if err2 == nil {
						b, _ := io.ReadAll(r2.Body)
						r2.Body.Close()
						gotEnd = fmt.Sprint(r2.StatusCode, string(b))
					}
					if got != want || gotEnd != wantEnd {
						t.Errorf("%s\n got %s\n%s\nwant %s\n%s", name, gotEnd, got, wantEnd, want)
					}
				}
			}
		}
	}
}

// CheckRedirect's three answers, and that the token stays away once it left.
func TestARedirectIsTheCallersToRefuse(t *testing.T) {
	hops := map[string]string{"https://a.example.invalid/": "https://b.example.invalid/", "https://b.example.invalid/": "https://a.example.invalid/back"}
	var sent []*Request
	carry := func(r *Request) (*Response, error) {
		sent = append(sent, r)
		resp := &Response{StatusCode: 200}
		if to := hops[r.URL.String()]; to != "" {
			resp.StatusCode, resp.Header = 302, Header{"Location": {to}}
		}
		return resp, nil
	}
	do := func(check func(*Request, []*Request) error) (*Response, error) {
		sent = nil
		r, _ := NewRequest(context.Background(), "GET", "https://a.example.invalid/", nil)
		r.Header.Set("PRIVATE-TOKEN", "t")
		r.SetBasicAuth("pat", "t")
		return (&Client{Transport: carrying(carry), CheckRedirect: check}).Do(r)
	}
	if resp, err := do(nil); err != nil || resp.StatusCode != 200 || len(sent) != 3 {
		t.Fatalf("%+v, %v, %d sent", resp, err, len(sent))
	}
	for i, r := range sent {
		if has := r.Header.Get("Authorization") != "" || r.Header.Get("PRIVATE-TOKEN") != ""; has != (i == 0) {
			t.Errorf("hop %d has a credential: %v", i, has)
		}
	}
	if resp, err := do(func(*Request, []*Request) error { return ErrUseLastResponse }); err != nil || resp.StatusCode != 302 || len(sent) != 1 {
		t.Errorf("%+v, %v", resp, err)
	}
	refusal := errors.New("no")
	if resp, err := do(func(*Request, []*Request) error { return refusal }); !errors.Is(err, refusal) || resp != nil || len(sent) != 1 {
		t.Errorf("%+v, %v", resp, err)
	}
	hops["https://a.example.invalid/back"] = "https://a.example.invalid/back"
	if _, err := do(nil); err == nil || len(sent) != 10 {
		t.Errorf("a ring of redirects: %v after %d", err, len(sent))
	}
}

type carrying func(*Request) (*Response, error)

func (f carrying) RoundTrip(r *Request) (*Response, error) { return f(r) }

func TestWithNothingToCarryItNothingIsSent(t *testing.T) {
	r, _ := NewRequest(context.Background(), "GET", "https://a.example.invalid/", nil)
	if _, err := (&Client{}).Do(r); err == nil {
		t.Error("sent")
	}
}

func TestTheSmallPartsMatchNetHTTP(t *testing.T) {
	for _, text := range []string{"Sun, 06 Nov 1994 08:49:37 GMT", "Sunday, 06-Nov-94 08:49:37 GMT", "Sun Nov  6 08:49:37 1994", "60", ""} {
		got, err := ParseTime(text)
		want, werr := http.ParseTime(text)
		if !got.Equal(want) || (err == nil) != (werr == nil) {
			t.Errorf("%q: %v, %v; want %v, %v", text, got, err, want, werr)
		}
	}
	called := false
	ctx := OnSent(context.Background(), func() { called = true })
	Sent(context.Background())
	if Sent(context.WithoutCancel(ctx)); !called {
		t.Error("Sent did not reach what OnSent asked for")
	}
}

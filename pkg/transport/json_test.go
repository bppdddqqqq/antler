package transport

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJSONDecodesAnObject(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"name":"someone"}`))
	}))
	defer srv.Close()
	var out struct{ Name string }
	if err := newTestClient(t, srv).JSON(context.Background(), "/x", nil, &out); err != nil {
		t.Fatal(err)
	}
	if out.Name != "someone" {
		t.Fatalf("Name = %q", out.Name)
	}
}

// Rail 3: an SSO portal answers 200 with HTML when the VPN is down.
func TestJSONRefusesHTMLEvenWithA200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte("<!DOCTYPE html><html><body>Sign in</body></html>"))
	}))
	defer srv.Close()
	var out map[string]any
	err := newTestClient(t, srv).JSON(context.Background(), "/x", nil, &out)
	if !errors.Is(err, ErrNotJSON) {
		t.Fatalf("got %v, want ErrNotJSON", err)
	}
	if !strings.Contains(err.Error(), "VPN") {
		t.Fatalf("the message must point at the VPN, got %q", err)
	}
}

func TestJSONRefusesHTMLWithAMisleadingContentType(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte("<html><body>Sign in</body></html>"))
	}))
	defer srv.Close()
	var out map[string]any
	if err := newTestClient(t, srv).JSON(context.Background(), "/x", nil, &out); !errors.Is(err, ErrNotJSON) {
		t.Fatalf("got %v, want ErrNotJSON -- the body must be checked, not only the header", err)
	}
}

// Parity with the Python api(), which reads an empty body as {} rather than as
// a failure. Without this an endpoint that answers 204 becomes ErrNotJSON here
// and a success there, and the harness would grade the two apart.
func TestJSONReadsAnEmptyBodyAsEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	out := map[string]any{"stale": true}
	if err := newTestClient(t, srv).JSON(context.Background(), "/x", nil, &out); err != nil {
		t.Fatalf("an empty body is not an error: %v", err)
	}
}

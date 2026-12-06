package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
)

// The JSON path dies on HTML because an SSO portal answering for the API with
// a 200 and a login page is otherwise a confusing empty result several layers
// away. A CI log read is plain text, and an HTML answer to it is the same
// portal: it must die the same way, not be printed as the log.
func TestOpenTextRefusesAnHTMLAnswer(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, body string
	}{
		{"labelled HTML", "text/html; charset=utf-8", "Sign in to continue"},
		{"unlabelled, but an HTML page", "", "<!DOCTYPE html><html><body>Sign in</body></html>"},
		{"labelled something else, but an HTML page", "application/octet-stream", "  <html><body>Sign in</body></html>"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Accept"); got != "text/plain" {
					t.Errorf("Accept = %q, want text/plain", got)
				}
				w.Header()["Content-Type"] = []string{tc.contentType}
				_, _ = w.Write([]byte(tc.body))
			})
			defer done()
			resp, err := c.OpenText(context.Background(), "/log", nil)
			if err == nil {
				resp.Body.Close()
				t.Fatal("an HTML answer was handed back as text")
			}
			if !errors.Is(err, ErrNotText) || !HostWide(err) {
				t.Fatalf("err = %v, want ErrNotText, which is about the host rather than the log", err)
			}
		})
	}
}

// What the server says is plain text is read as plain text, from its first
// byte, even when that byte opens a tag: a log is free text, and a tail read
// from the middle of one starts wherever the offset fell.
func TestOpenTextHandsBackPlainTextWhole(t *testing.T) {
	for _, tc := range []struct {
		name, contentType, body string
	}{
		{"labelled plain text that opens a tag", "text/plain;charset=UTF-8", "<html> printed by a build step\nline 2\n"},
		{"unlabelled text", "", "Started by user\nline 2\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header()["Content-Type"] = []string{tc.contentType}
				_, _ = w.Write([]byte(tc.body))
			})
			defer done()
			resp, err := c.OpenText(context.Background(), "/log", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			got, err := io.ReadAll(resp.Body)
			if err != nil || string(got) != tc.body {
				t.Fatalf("read %q, %v; want the body whole", got, err)
			}
		})
	}
}

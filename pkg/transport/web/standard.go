//go:build !antler_carried

package web

import (
	"context"
	"io"
	"net/http"
	"net/http/httptrace"
	"time"
)

type (
	Client       = http.Client
	Header       = http.Header
	Request      = http.Request
	Response     = http.Response
	RoundTripper = http.RoundTripper
)

// NoBody is a body with nothing in it.
var NoBody = http.NoBody

// ErrUseLastResponse, from CheckRedirect, hands the redirect back.
var ErrUseLastResponse = http.ErrUseLastResponse

// NewRequest is a request whose context is ctx.
func NewRequest(ctx context.Context, method, address string, body io.Reader) (*Request, error) {
	return http.NewRequestWithContext(ctx, method, address, body)
}

// ParseTime reads a date as HTTP writes one.
func ParseTime(text string) (time.Time, error) { return http.ParseTime(text) }

// OnSent asks that f be called once a request made with the context may have
// reached the server.
func OnSent(ctx context.Context, f func()) context.Context {
	return httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteHeaders: f})
}

// Sent calls what OnSent asked for. It is for a RoundTripper: Go's own does it
// by itself.
func Sent(ctx context.Context) {
	if t := httptrace.ContextClientTrace(ctx); t != nil && t.WroteHeaders != nil {
		t.WroteHeaders()
	}
}

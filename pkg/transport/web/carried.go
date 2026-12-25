//go:build antler_carried

package web

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/textproto"
	"net/url"
	"strings"
	"time"
)

// Header is a message's header fields, by their canonical names.
type Header map[string][]string

func (h Header) Get(name string) string { return textproto.MIMEHeader(h).Get(name) }
func (h Header) Set(name, value string) { textproto.MIMEHeader(h).Set(name, value) }
func (h Header) Add(name, value string) { textproto.MIMEHeader(h).Add(name, value) }
func (h Header) Del(name string)        { textproto.MIMEHeader(h).Del(name) }

// Request is what a RoundTripper sends.
type Request struct {
	Method string
	URL    *url.URL
	Header Header
	Body   io.ReadCloser
	// GetBody is another copy of Body, for a redirect that sends it again. nil
	// is a body that cannot be repeated.
	GetBody       func() (io.ReadCloser, error)
	ContentLength int64
	// Response is the redirect this request follows, nil on the first.
	Response *Response
	ctx      context.Context
}

func (r *Request) Context() context.Context { return r.ctx }

func (r *Request) SetBasicAuth(name, password string) {
	r.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(name+":"+password)))
}

// Response is what came back. Body is never nil in one a Client returns.
type Response struct {
	Status        string
	StatusCode    int
	Header        Header
	Body          io.ReadCloser
	ContentLength int64
	Request       *Request
}

// Location is where a redirect points, read against the request it answered.
func (r *Response) Location() (*url.URL, error) {
	to := r.Header.Get("Location")
	if to == "" {
		return nil, errors.New("no Location in the answer")
	}
	if r.Request != nil && r.Request.URL != nil {
		return r.Request.URL.Parse(to)
	}
	return url.Parse(to)
}

// RoundTripper sends one request and never follows a redirect.
type RoundTripper interface {
	RoundTrip(*Request) (*Response, error)
}

type noBody struct{}

func (noBody) Read([]byte) (int, error) { return 0, io.EOF }
func (noBody) Close() error             { return nil }

// NoBody is a body with nothing in it.
var NoBody = noBody{}

// ErrUseLastResponse, from CheckRedirect, hands the redirect back.
var ErrUseLastResponse = errors.New("use the last response")

// NewRequest is a request whose context is ctx.
func NewRequest(ctx context.Context, method, address string, body io.Reader) (*Request, error) {
	if method == "" || strings.ContainsFunc(method, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
		return nil, fmt.Errorf("invalid method %q", method)
	}
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	req := &Request{Method: method, URL: u, Header: Header{}, ctx: ctx}
	switch b := body.(type) {
	case nil:
	case *bytes.Reader:
		kept := *b
		req.ContentLength = int64(b.Len())
		req.GetBody = func() (io.ReadCloser, error) {
			again := kept
			return io.NopCloser(&again), nil
		}
		req.Body = io.NopCloser(b)
	default:
		req.ContentLength = -1
		req.Body = io.NopCloser(b)
	}
	return req, nil
}

// ParseTime reads a date as HTTP writes one.
func ParseTime(text string) (t time.Time, err error) {
	for _, layout := range []string{"Mon, 02 Jan 2006 15:04:05 GMT", time.RFC850, time.ANSIC} {
		if t, err = time.Parse(layout, text); err == nil {
			return t, nil
		}
	}
	return t, err
}

type onSent struct{}

// OnSent asks that f be called once a request made with the context may have
// reached the server.
func OnSent(ctx context.Context, f func()) context.Context {
	return context.WithValue(ctx, onSent{}, f)
}

// Sent calls what OnSent asked for. It is for a RoundTripper.
func Sent(ctx context.Context) {
	if f, ok := ctx.Value(onSent{}).(func()); ok {
		f()
	}
}

// Client sends a request and follows its redirects as net/http's does, except
// that a credential which left its host never comes back: that client sends one
// on to a subdomain or another port, and leaves PRIVATE-TOKEN to CheckRedirect.
type Client struct {
	Transport     RoundTripper
	CheckRedirect func(next *Request, via []*Request) error
}

var credentials = []string{"Authorization", "Private-Token", "Cookie", "Cookie2", "Www-Authenticate",
	"Proxy-Authorization", "Proxy-Authenticate"}

var aboutTheBody = []string{"Content-Encoding", "Content-Language", "Content-Location", "Content-Type"}

// Do sends first and follows where the answers point. An error is a
// *url.Error, and then there is no answer to read.
func (c *Client) Do(first *Request) (*Response, error) {
	fail := func(at *Request, err error) error {
		return &url.Error{Op: first.Method[:1] + strings.ToLower(first.Method[1:]), URL: at.URL.Redacted(), Err: err}
	}
	if c.Transport == nil {
		return nil, fail(first, errors.New("this build makes no connections of its own, and was given none"))
	}
	var via []*Request
	req, abroad, bodiless := first, false, false
	for {
		resp, err := c.Transport.RoundTrip(req)
		if err != nil {
			return nil, fail(req, err)
		}
		if resp == nil {
			return nil, fail(req, errors.New("no answer and no reason"))
		}
		if resp.Body == nil {
			resp.Body = NoBody
		}
		if resp.Header == nil {
			resp.Header = Header{}
		}
		resp.Request = req
		via = append(via, req)

		method := req.Method
		switch resp.StatusCode {
		case StatusMovedPermanently, StatusFound, StatusSeeOther:
			bodiless = true
			if method != MethodGet && method != MethodHead {
				method = MethodGet
			}
		case StatusTemporaryRedirect, StatusPermanentRedirect:
			if first.Body != nil && first.GetBody == nil {
				return resp, nil // it cannot be sent again
			}
		default:
			return resp, nil
		}
		if resp.Header.Get("Location") == "" {
			return resp, nil
		}
		to, err := resp.Location()
		if err != nil {
			resp.Body.Close()
			return nil, fail(req, errors.New("the answer points to an address that cannot be read"))
		}
		next := &Request{Method: method, URL: to, Header: Header{}, Response: resp, ctx: first.ctx}
		for name, values := range first.Header {
			next.Header[name] = append([]string(nil), values...)
		}
		if abroad = abroad || !strings.EqualFold(to.Host, first.URL.Host); abroad {
			for _, name := range credentials {
				next.Header.Del(name)
			}
		}
		if bodiless {
			for _, name := range aboutTheBody {
				next.Header.Del(name)
			}
		} else if first.GetBody != nil {
			if next.Body, err = first.GetBody(); err != nil {
				resp.Body.Close()
				return nil, fail(req, err)
			}
			next.GetBody, next.ContentLength = first.GetBody, first.ContentLength
		}
		if req.URL.Scheme != "https" || to.Scheme != "http" {
			from := *req.URL
			from.User = nil
			next.Header.Set("Referer", from.String())
		}
		if c.CheckRedirect != nil {
			err = c.CheckRedirect(next, via)
		} else if len(via) >= 10 {
			err = errors.New("stopped after 10 redirects")
		}
		if err == ErrUseLastResponse {
			return resp, nil
		}
		io.CopyN(io.Discard, resp.Body, 2<<10)
		resp.Body.Close()
		if err != nil {
			return nil, fail(next, err)
		}
		req = next
	}
}

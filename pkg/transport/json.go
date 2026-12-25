package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/transport/web"
)

var ErrNotJSON = errors.New("response was not JSON")

// JSON decodes a response body, and refuses HTML.
//
// This refusal is a feature. With the VPN down an SSO portal answers instead of
// the API, with HTTP 200 and a login page; a decoder that shrugged at that would
// turn a network problem into a confusing empty result several layers away.
//
// An empty body is the one thing that is not a failure, matching the Python
// api(): a 204 leaves `out` at its zero value and returns nil.
func (c *Client) JSON(ctx context.Context, path string, q url.Values, out any) error {
	_, err := c.JSONWithHeaders(ctx, path, q, out)
	return err
}

// JSONWithHeaders is JSON plus the response headers. Bitbucket answers "who is
// this PAT" only in X-AUSERNAME, so the header has to survive the decode; the
// two share one body so the HTML rail cannot be reachable from one and not the
// other.
func (c *Client) JSONWithHeaders(ctx context.Context, path string, q url.Values, out any) (web.Header, error) {
	_, hdr, err := c.JSONRaw(ctx, path, q, out)
	return hdr, err
}

// JSONRaw is JSONWithHeaders plus the undecoded body. --json output is the
// server's document re-rendered in its original key order, which a decoded Go
// map cannot give back.
func (c *Client) JSONRaw(ctx context.Context, path string, q url.Values, out any) ([]byte, web.Header, error) {
	// do rather than Do: a JSON answer is bounded by requestTimeout as a
	// whole, where Do's bytes are bounded only by silence.
	resp, err := c.do(ctx, "GET", path, q, nil, "application/json", jsonBody, true)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, nil, err
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return body, resp.Header, nil
	}
	if looksLikeHTML(body) {
		return nil, nil, fmt.Errorf("%w: %s answered with HTML, not the API. %s",
			ErrNotJSON, c.target.Host, c.NetworkHint())
	}
	if out != nil {
		dec := json.NewDecoder(bytes.NewReader(body))
		dec.UseNumber()
		if err := dec.Decode(out); err != nil {
			return nil, nil, fmt.Errorf("%w: %v", ErrNotJSON, err)
		}
	}
	return body, resp.Header, nil
}

func looksLikeHTML(b []byte) bool {
	t := bytes.TrimSpace(b)
	return bytes.HasPrefix(t, []byte("<!DOCTYPE")) ||
		bytes.HasPrefix(t, []byte("<!doctype")) ||
		bytes.HasPrefix(t, []byte("<html")) ||
		bytes.HasPrefix(t, []byte("<HTML"))
}

// PostJSON sends a JSON body and decodes a JSON reply, returning the raw
// response too. Jira's search is a POST, so a read is not always a GET.
func (c *Client) PostJSON(ctx context.Context, path string, body any, out any) ([]byte, error) {
	enc, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	resp, err := c.do(ctx, "POST", path, nil, bytes.NewReader(enc), "application/json", jsonBody, true)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw, nil
	}
	if looksLikeHTML(raw) {
		return nil, fmt.Errorf("%w: %s answered with HTML, not the API. %s",
			ErrNotJSON, c.target.Host, c.NetworkHint())
	}
	if out != nil {
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(out); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrNotJSON, err)
		}
	}
	return raw, nil
}

// canonicalJSON is the body form both implementations key on: sorted keys, no
// spaces, no HTML escaping. Deliberately not the bytes sent -- Python sends
// json.dumps' default spacing and this sends none, so hashing what went over
// the wire would give the two different keys for the same request.
func canonicalJSON(raw []byte) ([]byte, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// MarshalNoEscape is json.Marshal with HTML escaping off, which is what
// json.dumps(ensure_ascii=False) does. json.Marshal escapes <, > and & even in
// bytes a MarshalJSON already produced, because it re-compacts the result with
// escaping on -- so a description carrying "<" would go out as "\u003c" and
// print that way in --dry-run, where the Python implementation shows "<". Send and the dry-run
// line both go through here, which is what makes --dry-run show the bytes a
// real run would send.
func MarshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// Send makes a mutating request and returns the raw reply. It and SendReply
// are the only methods here that are not reads; internal/write is their only
// caller, which is what makes "can this tool write without the user
// confirming" answerable by reading one place.
//
// A Multipart body is the one that is not marshalled: it is encoded as a form
// and labelled with its own boundary and headers.
func (c *Client) Send(ctx context.Context, method, path string, q url.Values, body any) ([]byte, error) {
	r, lb, err := encodeBody(body)
	if err != nil {
		return nil, err
	}
	// do(..., false): a 429 on a mutation is surfaced, never retried. See
	// do's own comment for why the discriminator is this method and not the
	// verb -- PostJSON above is a POST and IS retried.
	resp, err := c.do(ctx, method, path, q, r, "application/json", lb, false)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, c.answerLost(resp.StatusCode, err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return raw, nil
	}
	if looksLikeHTML(raw) {
		return nil, fmt.Errorf("%w: %s answered with HTML, not the API. %s",
			ErrNotJSON, c.target.Host, c.NetworkHint())
	}
	return raw, nil
}

// answerLost is a write's answer failing to arrive after its status line --
// a deadline, a stall, a reset partway through the body. do has already
// turned every status of 400 and over into an error, and every unfollowed
// redirect a write may not take, so the status here said the server accepted
// it: the write landed, and only its answer was lost. Reported as the bare
// read error, that read as a write that failed, which is the invitation to a
// second copy ErrMayHaveLanded exists to withhold (C4).
func (c *Client) answerLost(status int, err error) error {
	return fmt.Errorf("%w: %s accepted it (HTTP %d); its answer did not finish arriving (%v). Do not send it again",
		ErrMayHaveLanded, c.target.Host, status, err)
}

// Form is a request body sent as application/x-www-form-urlencoded rather
// than marshalled as JSON. Jenkins' buildWithParameters reads its parameters
// from a form, and is the reason it exists.
type Form url.Values

// encodeBody is the one place a mutating body is turned into bytes and a
// label, shared by Send and SendReply so the two cannot encode one body two
// ways.
func encodeBody(body any) (io.Reader, labelling, error) {
	switch b := body.(type) {
	case nil:
		return nil, jsonBody, nil
	case Multipart:
		enc, ct, err := b.encode()
		if err != nil {
			return nil, labelling{}, err
		}
		return bytes.NewReader(enc), labelling{contentType: ct, header: b.Header, upload: uploadTimeout(len(enc))}, nil
	case Form:
		return strings.NewReader(url.Values(b).Encode()), labelling{contentType: "application/x-www-form-urlencoded"}, nil
	}
	enc, err := MarshalNoEscape(body)
	if err != nil {
		return nil, labelling{}, err
	}
	return bytes.NewReader(enc), jsonBody, nil
}

// Reply is a mutating response as the server gave it: the status, the
// headers and the body, with nothing interpreted.
type Reply struct {
	Status int
	Header web.Header
	Body   []byte
}

// SendReply is Send for a write whose answer lives in the status line and the
// headers rather than in a JSON body -- Jenkins answers a build request with
// 201 and the queue item in Location, and a stop with a 302.
//
// Two things differ from Send, deliberately. A redirect is handed back, not
// followed: following Jenkins' 302 after a stop would GET its HTML build page
// and report a stop that landed as a failure, and a POST answered by a
// redirect is the caller's to judge. And the body is not checked for HTML:
// the caller knows which status it expects and judges the reply by that. A
// 4xx or 5xx is still the error Send's would be, and a 429 is still never
// retried.
func (c *Client) SendReply(ctx context.Context, method, path string, q url.Values, body any) (Reply, error) {
	r, lb, err := encodeBody(body)
	if err != nil {
		return Reply{}, err
	}
	lb.noRedirect = true
	resp, err := c.do(ctx, method, path, q, r, "application/json", lb, false)
	if err != nil {
		return Reply{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return Reply{}, c.answerLost(resp.StatusCode, err)
	}
	return Reply{Status: resp.StatusCode, Header: resp.Header, Body: raw}, nil
}

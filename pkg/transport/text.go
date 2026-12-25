package transport

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/url"

	"github.com/bppdddqqqq/antler/pkg/transport/web"
)

// ErrNotText is a plain-text read -- a CI log -- that an HTML page answered.
var ErrNotText = errors.New("response was not plain text")

// htmlSniff is how much of an unlabelled body is looked at before it is
// believed to be text.
const htmlSniff = 512

// OpenText is Do for a GET whose answer is plain text, a CI log, with the JSON
// path's HTML rail on it: an SSO portal answering with a 200 and a login page
// is refused with ErrNotText rather than printed as the log. The caller reads
// and closes the body, which is bounded by silence as Do's is.
//
// An answer labelled HTML is refused. One labelled text/plain is believed and
// handed back from its first byte, unlike the JSON path, which refuses any body
// that starts like a page: JSON never starts with a tag, but a log is free
// text, and a tail read from the middle of one starts wherever the offset fell
// -- possibly at a page some build step printed. Anything else is refused when
// its first bytes look like a page, which is the JSON path's own test.
func (c *Client) OpenText(ctx context.Context, path string, q url.Values) (*web.Response, error) {
	resp, err := c.Do(ctx, "GET", path, q, nil, "text/plain")
	if err != nil {
		return nil, err
	}
	media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	html := media == "text/html" || media == "application/xhtml+xml"
	if !html && media != "text/plain" {
		br := bufio.NewReaderSize(resp.Body, htmlSniff)
		head, _ := br.Peek(htmlSniff)
		html = looksLikeHTML(head)
		resp.Body = sniffedBody{Reader: br, Closer: resp.Body}
	}
	if html {
		resp.Body.Close()
		return nil, fmt.Errorf("%w: %s answered with HTML, not the text asked for. %s",
			ErrNotText, c.target.Host, c.NetworkHint())
	}
	return resp, nil
}

// sniffedBody is a body some of which a bufio.Reader already holds.
type sniffedBody struct {
	io.Reader
	io.Closer
}

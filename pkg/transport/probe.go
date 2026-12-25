package transport

import (
	"context"
	"errors"
	"io"
	"net/url"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport/web"
)

// ProbeAnswer is what a host said to one anonymous GET, uninterpreted: the
// status, the content type, where a redirect pointed, and the start of the
// body. Deciding what it means is the caller's (pkg/setup's classifier);
// this package never turns a status into a sentence about a product.
type ProbeAnswer struct {
	Status      int
	ContentType string
	// Location is a 3xx's target as the server wrote it, and "" for any
	// other status.
	Location string
	// Body is at most probeBodyCap bytes: enough for every answer the
	// classifier reads, never a whole page.
	Body []byte
}

// probeBodyCap bounds what a probe reads of a body.
const probeBodyCap = 64 << 10

// Anonymous is a client that reads no credential and sends none -- no
// Authorization, PRIVATE-TOKEN, Basic or Cookie -- whatever t.Kind would pick
// as a scheme. It exists for `antler setup` (A5), which asks a host a person
// named which product and deployment answers there, before any credential for
// it exists, and must not send one that does.
//
// It is a constructor of its own rather than New with an empty store because
// New's whole job is the credential and its binding (#289); a client with
// neither is a different thing, and Probe checks for it by this mark.
func Anonymous(t config.Target, o Options) *Client {
	return &Client{
		target:    t,
		anonymous: true,
		scheme:    "https",
		http:      newHTTPClient(t.Host, o.RoundTripper),
		replay:    o.Replay,
		record:    o.Record,
		rateDir:   o.RateDir,
		userAgent: o.UserAgent,
	}
}

// Probe sends one GET of path (which may carry a query) with Accept:
// application/json, and reports what came back.
//
// It is not JSON, deliberately (A5). Data Center answers a path it does not
// serve with a same-host 302 to its login page, which the JSON path follows
// into HTML and reports as "Is the VPN up?"; and the JSON path turns a 404
// into an error with no body, where Bitbucket's 404 is an HTML page that
// tells "no such API" from a sign-in portal. So a redirect is handed back,
// never followed; a 4xx or 5xx is an answer, not an error; and a throttle is
// retried as every read is, paced by the host's limiter like every request.
// The error is for no answer at all.
//
// It runs only on a client Anonymous built, so nothing a person stored can
// reach a host they only named; and never under the replay or record seams,
// because a recorded answer is not the server's, and recording one would
// file an anonymous probe as though a source had answered it.
func (c *Client) Probe(ctx context.Context, path string) (ProbeAnswer, error) {
	if !c.anonymous {
		return ProbeAnswer{}, errors.New("Probe sends no credential, so it runs only on transport.Anonymous")
	}
	if c.replay != "" || c.record != "" {
		return ProbeAnswer{}, errors.New("a probe asks the live server; it does not run under ANTLER_HTTP_REPLAY or ANTLER_HTTP_RECORD")
	}
	p, rawQuery, _ := strings.Cut(path, "?")
	var q url.Values
	if rawQuery != "" {
		var err error
		if q, err = url.ParseQuery(rawQuery); err != nil {
			return ProbeAnswer{}, err
		}
	}
	resp, err := c.do(ctx, web.MethodGet, p, q, nil, "application/json",
		labelling{contentType: "application/json", noRedirect: true, probe: true}, true)
	if err != nil {
		// A throttle the retry gave up on is still the host answering: the
		// status is its answer, as any other 4xx is here.
		var se *StatusError
		if errors.As(err, &se) {
			return ProbeAnswer{Status: se.Code, Body: []byte(se.Body)}, nil
		}
		return ProbeAnswer{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, probeBodyCap))
	if err != nil {
		return ProbeAnswer{}, err
	}
	ans := ProbeAnswer{Status: resp.StatusCode, ContentType: resp.Header.Get("Content-Type"), Body: body}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		ans.Location = resp.Header.Get("Location")
	}
	return ans, nil
}

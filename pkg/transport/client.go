// Package transport is the only place this program makes an HTTP request.
//
// Everything downstream addresses a target by name, never a host. Failures are
// translated here once: a 401 means the token is wrong, and a transport error
// almost always means the network between here and the host -- for a
// company's own server, a VPN that is down -- which is the first thing to
// check and the last thing an unadorned Go error says (NetworkHint).
package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bppdddqqqq/antler/internal/version"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// NetworkHint is the first thing to check when a host does not answer, or
// answers with a web page where the API should be -- the sentence every such
// error ends with, decided here once.
//
// A company's own server is usually reached through a VPN, and a VPN that is
// down is then the likeliest cause by far, so a Data Center deployment keeps
// "Is the VPN up?". A service on the internet is not behind one: asking about
// a VPN sent a person with none looking for it (E5). Atlassian Cloud and
// github.com always are such a service; the gitlab contract serves gitlab.com
// and a company's own GitLab alike, so there the profile's "public"
// declaration decides, and a GitLab not marked public keeps the VPN question.
func NetworkHint(t config.Target) string {
	if BehindAVPN(t) {
		return "Is the VPN up?"
	}
	return "Check your network connection, or the host's status page."
}

// BehindAVPN is NetworkHint's decision, for a caller wording a sentence of
// its own around the same question.
func BehindAVPN(t config.Target) bool {
	switch t.Deployment {
	case "cloud":
		return false
	case "saas":
		// github-saas-v3 is github.com's alone; Enterprise Server would be
		// a contract of its own.
		return !t.Public && t.Kind != "github"
	}
	// "dc", and "" -- which is what an undeclared deployment means.
	return true
}

// NetworkHint is NetworkHint for this client's own target, for an adapter
// that words a failure of its own about a response this client fetched.
func (c *Client) NetworkHint() string { return NetworkHint(c.target) }

var (
	ErrBadToken    = errors.New("the token was rejected")
	ErrUnreachable = errors.New("host unreachable")
	ErrNotFound    = errors.New("404 not found")
	// ErrMayHaveLanded is a write whose answer was lost after the request
	// left: the server may have acted on it. Deliberately not ErrUnreachable,
	// which exits 3 and reads as "nothing happened, try again" -- the one
	// thing a second copy of a comment must not be invited by (#219).
	ErrMayHaveLanded = errors.New("no answer to a write")
	// errWriteRedirected is a request other than a GET or HEAD that the
	// server answered with a redirect, which the client refused to follow.
	// See newHTTPClient.
	errWriteRedirected = errors.New("redirect not followed")
)

// clip400 matches the Python side, which shows the first 400 characters of an
// error body and no more.
func clip400(s string) string {
	if len(s) <= 400 {
		return s
	}
	return s[:400]
}

type Client struct {
	target config.Target
	token  string
	// account and credKind come from the CREDENTIAL, not from config. A
	// credential written by the vault knows who it authenticates as and under
	// which scheme; one written before the vault existed knows neither, and
	// leaves both decisions where they were. See the design's D3.
	account  string
	credKind string
	scheme   string
	http     *http.Client
	// replay, record, rateDir and userAgent are the caller's Options, fixed
	// when the client is built. The transport reads none of them from the
	// environment: a library reading ANTLER_HTTP_RECORD would write a
	// server's responses wherever its caller's environment pointed.
	replay    string
	record    string
	rateDir   string
	userAgent string
	// anonymous is a client Anonymous built: it read no credential and sends
	// no auth header of any scheme. It is the only client Probe runs on.
	anonymous bool
}

// Options is what a caller decides about a client that the transport used to
// read from the environment. The zero value is a client that talks to the
// network, records nothing, shares no rate file and sends the CLI's
// User-Agent. internal/cli fills it from ANTLER_HTTP_REPLAY,
// ANTLER_HTTP_RECORD and its cache directory, in one place (newClient).
type Options struct {
	// Replay serves recorded responses from this directory: no request
	// leaves the process and no credential is read.
	Replay string
	// Record writes every successful read's response into this directory.
	Record string
	// RateDir is the directory of the machine-wide rate files (shared.go).
	// "" turns the shared bucket off, leaving each host the process's own.
	RateDir string
	// UserAgent is sent on every request; "" is "antler-cli/<version>".
	UserAgent string
	// RoundTripper carries the requests in place of Go's own connections, for
	// a program whose platform should make them, so that the system's proxy,
	// VPN and certificate trust apply. nil is Go's. Everything above the connection stays: the credential's host
	// binding, the redirect policy, the limits and the retries.
	//
	// It must hand a redirect back rather than follow it: one it followed
	// would skip the policy that keeps the credential on its host. It must
	// also call WroteHeaders of the request's httptrace.ClientTrace once a
	// request may have left. That is what separates "nothing was sent" from
	// ErrMayHaveLanded on a write whose answer was lost.
	RoundTripper http.RoundTripper
}

// requestTimeout bounds one JSON call or write, from the moment it has a slot
// to the last byte of its answer. It is what http.Client.Timeout used to be
// for every request; the time spent queueing for a slot was never part of it.
// A var so a test can shorten it.
var requestTimeout = 30 * time.Second

// idleTimeout bounds a body read through Do -- an attachment, a Jenkins
// console, a GitHub job log -- by silence rather than by length: it fails
// only when no byte has arrived for this long (D2). A client-wide Timeout cut
// every one of them at 30 seconds however steadily it was arriving, because
// that Timeout covers the body read. A var so a test can shorten it.
var idleTimeout = 30 * time.Second

// newHTTPClient is the one http.Client this package builds. Its redirect
// policy is the rail: Go strips Authorization and Cookie when a redirect
// leaves the original domain and forwards every other header, so a GitLab
// credential in PRIVATE-TOKEN would follow a 302 to an SSO portal on another
// host. The HTML rail catches that body one request too late. A hop from
// https to http drops them too, on the same host: the host is the one the
// credential is for, but over plain http anyone on the path can read it.
//
// Anything but a GET or HEAD -- every write, and PostJSON's search -- follows
// a redirect only when following cannot change what is sent or where (B3):
//
//   - 301, 302 and 303 are refused. Go re-sends them as a GET with no body,
//     and Send used to hand back that GET's answer as the write's, so a write
//     a proxy or a moved context path bounced read as done when nothing had
//     been written. A followed search became a bodiless GET that answered with
//     every issue in place of the query's.
//   - 307 and 308 are followed on the same host and scheme. They ask for the
//     same method and body again, which Go sends from the request's GetBody,
//     with the credential, because the host is the one it is for. GitHub
//     answers a write to a renamed repository this way.
//   - A 307 or 308 to another host, or from https to http, is refused rather
//     than followed with the credential stripped: the write would land where
//     nobody chose, or come back as a 401 that reads like a bad token. So is
//     one whose body cannot be sent again; Go would not follow it either.
//
// A refusal carries the status and where the redirect pointed; attempt words
// it. A 3xx Go hands back unfollowed -- no Location, or a body it could not
// replay -- never reaches here, which is why attempt checks for one too.
//
// It sets no Timeout. How long a request may take is decided per call, in
// attempt, because a JSON call and a download need different limits.
func newHTTPClient(host string, rt http.RoundTripper) *http.Client {
	return &http.Client{
		Transport: rt,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			if m := via[0].Method; m != http.MethodGet && m != http.MethodHead {
				return keepsAWrite(req, via[0], host)
			}
			downgraded := via[0].URL.Scheme == "https" && req.URL.Scheme != "https"
			if downgraded || !strings.EqualFold(req.URL.Host, host) {
				for _, h := range []string{"PRIVATE-TOKEN", "Authorization", "Cookie"} {
					req.Header.Del(h)
				}
			}
			return nil
		},
	}
}

// keepsAWrite is newHTTPClient's answer for a redirect of anything but a GET
// or HEAD: nil to follow it, or the refusal saying why not.
func keepsAWrite(next, first *http.Request, host string) error {
	rw := &redirectedWrite{target: next.URL}
	if next.Response != nil {
		rw.status = next.Response.StatusCode
	}
	switch {
	case rw.status != http.StatusTemporaryRedirect && rw.status != http.StatusPermanentRedirect:
		rw.why = "following it would send the request again as a GET without its body"
	case !strings.EqualFold(next.URL.Host, host):
		rw.why = "that is another host, and antler follows the redirect of anything but a GET only on " +
			"the same host and scheme, where the credential goes with it"
	case next.URL.Scheme != first.URL.Scheme:
		rw.why = fmt.Sprintf("that is %s where the request was %s, and antler follows the redirect of anything "+
			"but a GET only on the same host and scheme, where the credential goes with it",
			next.URL.Scheme, first.URL.Scheme)
	case first.GetBody == nil && first.Body != nil && first.Body != http.NoBody:
		rw.why = notReplayable
	default:
		return nil
	}
	return rw
}

// notReplayable is the reason for a 307 or 308 whose body cannot be sent
// again. It names what did not happen as well as what did, because "the
// redirect was not followed" alone leaves "was it sent twice?" open.
const notReplayable = "its body could not be sent again, and nothing was sent twice"

// redirectedWrite is errWriteRedirected with the status, the place the
// redirect pointed (nil when it named none) and why it was not followed,
// which is what the person needs to fix the source's host.
type redirectedWrite struct {
	status int
	target *url.URL
	why    string
}

func (e *redirectedWrite) Error() string {
	return fmt.Sprintf("%v (HTTP %d %s)", errWriteRedirected, e.status, e.to())
}

func (e *redirectedWrite) Unwrap() error { return errWriteRedirected }

// where is the target without its query, fragment or user info: a Location
// is the server's to write, and one pointing at a login page commonly carries
// a session or SSO state in its query, which an error string must not print.
func (e *redirectedWrite) where() string {
	u := url.URL{Scheme: e.target.Scheme, Host: e.target.Host, Path: e.target.Path, RawPath: e.target.RawPath}
	return u.String()
}

// to is where the redirect pointed, as the rest of a sentence.
func (e *redirectedWrite) to() string {
	if e.target == nil {
		return "and no Location"
	}
	return "to " + e.where()
}

// refusal is what a redirected request returns; write is attempt's, true for
// Send and SendReply. A 303 is worded apart from the rest because HTTP
// defines it, answering a POST, as "done, and the result is over there":
// saying nothing was written would invite a second copy, the one thing
// ErrMayHaveLanded exists to stop. Every other redirect says the request
// belongs somewhere else, so the server did not act on it.
func (e *redirectedWrite) refusal(host string, write bool) error {
	if write && e.status == http.StatusSeeOther {
		return fmt.Errorf("%w: %s answered the write with HTTP 303 %s, which means it was done and the "+
			"result is there; %w, because following a 303 sends a GET. It may have landed: check it before sending it again",
			ErrMayHaveLanded, host, e.to(), errWriteRedirected)
	}
	outcome := ""
	if write {
		outcome = " It was not followed, so nothing was written."
	}
	return fmt.Errorf("%w: %s answered with HTTP %d %s; %s.%s Check the source's host and path: "+
		"a proxy or a moved context path redirects like this",
		errWriteRedirected, host, e.status, e.to(), e.why, outcome)
}

func New(t config.Target, s SecretStore, o Options) (*Client, error) {
	// Under replay no request leaves the process, so no credential is read --
	// matching the Python implementation, which never reaches get_pat() in replay mode either.
	// Requiring one here would make the parity harness need a real Keychain.
	if o.Replay != "" {
		return &Client{target: t, scheme: "https", http: newHTTPClient(t.Host, o.RoundTripper),
			replay: o.Replay, record: o.Record, rateDir: o.RateDir, userAgent: o.UserAgent}, nil
	}
	origin := Origin(t.Host)
	cred, err := s.Credential(t.CredentialKey, origin)
	if err != nil {
		return nil, err
	}
	// The credential goes only to the host it was stored for (#289), and that
	// is checked HERE, not left to the store: a store a caller wrote never
	// judges, so trusting its answer would send whatever it returned wherever
	// the target points. An empty Host is refused too -- deciding where an
	// unbound credential may go is the store's job (internal/secret's vault
	// does it from configuration the environment cannot redirect), and a
	// store that hands one back unbound has not done it. Decided between
	// reading the credential and building the one client every request goes
	// through, so a refusal sends nothing. Never formats the token.
	//
	// A target with no host has the origin "", which an unbound credential's
	// empty Host would otherwise match.
	if origin == "" {
		return nil, fmt.Errorf("source %q names no host, so credential %q is bound to none it could be sent to; nothing was sent", t.Name, t.CredentialKey)
	}
	if cred.Host != origin {
		return nil, fmt.Errorf("credential %q is not bound to %s, the host this request is for; nothing was sent", t.CredentialKey, origin)
	}
	// The credential's account wins when it has one, and Target.AccountEmail
	// is the fallback. The vault is the newer and more specific fact; the
	// config field stays until phase 7 has a live Cloud contract to test its
	// removal against, because deleting it in the phase that adds the thing
	// replacing it leaves both halves unexercised.
	account := cred.Account
	if account == "" {
		account = t.AccountEmail
	}
	return &Client{
		target:    t,
		token:     cred.Token,
		account:   account,
		credKind:  cred.Kind,
		scheme:    "https",
		http:      newHTTPClient(t.Host, o.RoundTripper),
		replay:    o.Replay,
		record:    o.Record,
		rateDir:   o.RateDir,
		userAgent: o.UserAgent,
	}, nil
}

// ---------- the retry ----------

const (
	// maxAttempts is the whole request, first try included. Three, so the
	// ladder below only ever spends its first two rungs.
	maxAttempts = 3
	// defaultBackoff is the first wait when the host asked for none: 1s, then
	// 2s, doubling.
	defaultBackoff = time.Second
	// retryAfterCeiling is the longest delay this tool will sit through.
	// Above it, waiting only spends the user's time and another request to
	// learn what the header already said -- and a 300s wait inside a client
	// whose own JSON calls are bounded at 30s looks like a hang.
	retryAfterCeiling = 30 * time.Second
)

// sleep is the retry's wait, seamed so a test can grade the ladder without
// spending it. A header of "0" is indistinguishable from an absent one, so a
// test cannot control the wait through the wire at all. Tests in this package
// reassign it and restore it with t.Cleanup; nothing else may.
var sleep = func(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// parseRetryAfter reads the header in either form RFC 9110 allows:
// delta-seconds, or an HTTP-date. Anything else, a negative, or a date already
// past reads as absent -- 0 is "the host asked for nothing", which is what the
// default ladder is for.
func parseRetryAfter(h http.Header, now time.Time) time.Duration {
	v := h.Get("Retry-After")
	if v == "" {
		return 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			return 0
		}
		return time.Duration(secs) * time.Second
	}
	when, err := http.ParseTime(v)
	if err != nil {
		return 0
	}
	if d := when.Sub(now); d > 0 {
		return d
	}
	return 0
}

// backoffFor is how long to wait before the next attempt: what the host asked
// for, or the doubling ladder when it asked for nothing.
func backoffFor(se *StatusError, attempt int) time.Duration {
	if se.RetryAfter > 0 {
		return se.RetryAfter
	}
	return defaultBackoff << (attempt - 1)
}

// throttled names the delay a throttle asked for, and why nothing more was
// retried.
//
// It WRAPS rather than replaces, which is the whole of why it is safe:
// StatusOf still answers 429, a caller can still read RetryAfter off the
// StatusError, and StatusError.Error() itself is untouched -- that message is
// byte-identical to the one that preceded the type, and every other status
// still gets it unchanged. It names the delay and nothing else: no URL, no
// path, no credential.
func throttled(se *StatusError, why string) error {
	if se.RetryAfter <= 0 {
		return fmt.Errorf("%w (%s)", se, why)
	}
	return fmt.Errorf("%w (the host asked to wait %s; %s)", se, se.RetryAfter.Round(time.Second), why)
}

// throttles is the one answer to "does this status mean ask again later":
// a 429, or a 403 carrying a Retry-After that asks for a wait. GitHub refuses
// with the second for its secondary rate limit (D7), and the header is the
// host saying when to come back -- so it gets everything a 429 gets: the
// bounded retry for a read, the same ceiling, the paused host, and never a
// retry for a write. A 403 without one is a refusal, and asking again would
// only be refused again. The retry, the limiter and Throttled all ask here, so
// none of them can disagree with the others.
func throttles(code int, retryAfter time.Duration) bool {
	return code == http.StatusTooManyRequests || (code == http.StatusForbidden && retryAfter > 0)
}

// Throttled reports whether err is a throttle -- a 429, or a 403 carrying
// Retry-After (see throttles) -- and the delay the host asked for.
//
// Two answers rather than one, because a 429 carrying no Retry-After is a real
// case and 0 is its legitimate delay. It sits here, beside StatusOf and for
// the same reason, so that internal/tui needs neither net/http nor a second
// opinion about which status means "ask again shortly".
func Throttled(err error) (time.Duration, bool) {
	var se *StatusError
	if errors.As(err, &se) && throttles(se.Code, se.RetryAfter) {
		return se.RetryAfter, true
	}
	return 0, false
}

// HostWide reports whether err is about the host or the credential rather
// than about the one thing that was asked: the host did not answer, something
// that was not the API answered instead (an SSO portal when the VPN is down),
// or the credential was refused. internal/tui keeps a failure like that on
// screen wherever the cursor goes, because every other read will fail the
// same way; any other failure belongs to the row or list that asked (#235).
func HostWide(err error) bool {
	if errors.Is(err, ErrUnreachable) || errors.Is(err, ErrNotJSON) || errors.Is(err, ErrNotText) {
		return true
	}
	var se *StatusError
	return errors.As(err, &se) && se.Code == http.StatusUnauthorized
}

// Do returns the open response; the caller closes the body. The transport
// error is deliberately not wrapped into the message: a *url.Error prints the
// full URL, and rail 1 has no exception for "it was only in an error string".
//
// path is defined as ALREADY percent-escaped. Do preserves what it is given
// rather than escaping it again -- a caller that needs a "/" or any other
// reserved character inside a single path segment must escape it itself
// (url.PathEscape), never hand Do a raw, decoded value expecting it to be
// escaped here. This is what lets the GitLab adapter address a whole
// namespace/path (group/subgroup/project) as one path segment
// (group%2Fsubgroup%2Fproject): Do does not know or care that the "/" inside
// it came from a "/" in the namespace, only that the caller already turned it
// into %2F. A caller holding an already-decoded path (for instance one read
// out of url.URL.Path rather than url.URL.EscapedPath) must escape it before
// passing it here, or a percent sign already present in it will pass through
// unescaped and the server will read it as its own encoding.
//
// The body Do hands back is bounded by idleTimeout, not by requestTimeout:
// Do is the bytes path, and its callers read a body of any length.
func (c *Client) Do(ctx context.Context, method, path string, q url.Values, body io.Reader, accept string) (*http.Response, error) {
	return c.do(ctx, method, path, q, body, accept, streamed, true)
}

// labelling is how a body is described on the wire: its Content-Type, and
// any header its server demands beyond the ones attempt always sets -- and,
// since it travels with every request, how long that request may take. Every
// body was JSON until the attachment upload, which is why jsonBody is what
// the JSON calls and a plain Send still pass.
type labelling struct {
	contentType string
	header      map[string]string
	// upload, when non-zero, replaces requestTimeout for this request. That
	// limit covers writing the body, so an upload bigger than a few megabytes
	// on a slow link would be cut off mid-send and reported as an unreachable
	// host -- after the server may already have it.
	upload time.Duration
	// noRedirect hands a 3xx back to the caller instead of following it.
	// SendReply and Probe set it; see each for why.
	noRedirect bool
	// probe hands a 4xx or 5xx back as the answer it is, rather than turning
	// it into an error. Only Probe sets it: what a host says to an anonymous
	// GET -- a 401 in JSON, a 404 page in HTML -- is the classifier's
	// evidence, and the translated errors keep neither the status line's
	// content type nor the body. A throttle is still an error, so do retries
	// it as it retries every read.
	probe bool
	// stream bounds the request by idleTimeout instead of a deadline. Only Do
	// sets it, for the callers that read a body of any length.
	stream bool
}

// uploadTimeout is the limit for sending n bytes: the ordinary 30 seconds
// plus the time the body takes at 256 KiB/s, a floor a VPN link clears.
// A var so a test can shorten it.
var uploadTimeout = func(n int) time.Duration {
	return 30*time.Second + time.Duration(n)*time.Second/(256<<10)
}

var jsonBody = labelling{contentType: "application/json"}

// streamed is Do's: a JSON label for the body a caller may send, and an idle
// limit for the one it reads back.
var streamed = labelling{contentType: "application/json", stream: true}

// reservedHeaders are the ones attempt decides. A labelling's extra headers
// are applied first and then these are cleared, so an adapter can add a
// header and never choose the credential a source sends, nor relabel a body.
var reservedHeaders = []string{"Authorization", "Private-Token", "Cookie", "Accept", "Content-Type", "User-Agent"}

// do is Do plus the decisions Do's signature cannot carry: whether this call
// may be retried, and (in lb) how long it may take.
//
// The discriminator is the CLIENT METHOD, not the HTTP verb. do is reached
// from exactly five places: JSONRaw and PostJSON directly, Stream and the CI
// logs through Do, and Send and SendReply directly. Every one but the last two
// is a read, and those two are every mutation. A
// GET/HEAD-only rule would silently exclude PostJSON -- Jira's JQL search,
// which the TUI's issue lists, antler jql, antler issues and antler mine all ride on,
// so the busiest read path in the tool. That is the kind of wrong that
// produces no error at all.
func (c *Client) do(ctx context.Context, method, path string, q url.Values, body io.Reader, accept string, lb labelling, retry bool) (*http.Response, error) {
	// Both at once would record what replay served -- a copy of the corpus
	// filed as though a server had said it. Refused rather than resolved, so
	// neither variable silently wins. The words name the CLI's variables
	// because that is how every caller so far spells these two options.
	if c.replay != "" && c.record != "" {
		return nil, fmt.Errorf("ANTLER_HTTP_REPLAY and ANTLER_HTTP_RECORD are both set; " +
			"replay serves recordings and record writes them, so set one")
	}
	if dir := c.replay; dir != "" {
		// FIRST, and it must stay first. Replay touches no network, so a slot
		// or a retry here would be the frozen corpus paying for something it
		// never asked for -- and that corpus is this repository's
		// specification rather than a record of one.
		//
		// The body is read into memory here because the key needs it, and a
		// reader can only be consumed once.
		var canonical []byte
		if body != nil {
			raw, err := io.ReadAll(body)
			if err != nil {
				return nil, err
			}
			canonical, err = canonicalJSON(raw)
			if err != nil {
				return nil, err
			}
		}
		return replayResponse(dir, method, path, q, canonical)
	}
	// Buffered so a retried attempt can send the body again. Every body that
	// reaches here is already a bytes.Reader over a marshalled document -- or
	// an encoded upload, which is why the attach command caps the whole set.
	var raw []byte
	if body != nil {
		var err error
		if raw, err = io.ReadAll(body); err != nil {
			return nil, err
		}
	}
	for attempt := 1; ; attempt++ {
		var rdr io.Reader
		if body != nil {
			rdr = bytes.NewReader(raw)
		}
		resp, err := c.attempt(ctx, method, path, q, rdr, accept, lb, !retry)
		if err == nil {
			// Reads only: retry is false for Send alone, which is every
			// mutation, and write.Call refuses those under the seam anyway.
			if dir := c.record; dir != "" && retry {
				var canonical []byte
				if raw != nil {
					if canonical, err = canonicalJSON(raw); err != nil {
						resp.Body.Close()
						return nil, err
					}
				}
				return record(dir, method, path, q, canonical, resp)
			}
			return resp, nil
		}
		var se *StatusError
		if !errors.As(err, &se) || !throttles(se.Code, se.RetryAfter) {
			return nil, err
		}
		switch {
		case !retry:
			return nil, throttled(se, "a write is never retried for you -- run it again")
		case se.RetryAfter > retryAfterCeiling:
			return nil, throttled(se, fmt.Sprintf("longer than the %s this tool waits; not retried", retryAfterCeiling))
		case attempt >= maxAttempts:
			return nil, throttled(se, fmt.Sprintf("still refused after %d attempts", maxAttempts))
		}
		if werr := sleep(ctx, backoffFor(se, attempt)); werr != nil {
			return nil, werr
		}
	}
}

// attempt is one request on the wire, from the URL to the translated failure.
//
// It is split out of Do because a retry loop goes around it, and because the
// limiter's slot has to be taken and handed back once per REQUEST rather than
// once per call. The replay short-circuit deliberately stays in Do, ahead of
// this: replay touches no network, so a slot taken there is one the frozen
// corpus pays for and nothing hands back -- and the corpus is this
// repository's specification, not a record of one.
//
// write is do's !retry: Send, every mutation. It decides only how a lost
// answer is worded.
func (c *Client) attempt(ctx context.Context, method, path string, q url.Values, body io.Reader, accept string, lb labelling, write bool) (*http.Response, error) {
	// path may already carry percent-encoding a caller needs preserved
	// byte-for-byte -- the GitLab adapter escapes a whole namespace/path into
	// one segment (group%2Fsubgroup%2Fproject) precisely so a "/" inside it is
	// never read as a path separator. Setting only u.Path would have url.URL
	// re-escape that literal "%" into "%25", corrupting it into %252F. Setting
	// RawPath alongside the unescaped Path is what net/url documents for this:
	// EscapedPath() returns RawPath verbatim once it verifies RawPath decodes
	// back to Path, so an ordinary path with no "%" in it (every existing
	// caller) round-trips unchanged.
	u := url.URL{Scheme: c.scheme, Host: c.target.Host, Path: path, RawPath: path}
	if decoded, err := url.PathUnescape(path); err == nil {
		u.Path = decoded
	}
	if q != nil {
		u.RawQuery = q.Encode()
	}
	// The request itself is DETACHED from ctx's cancellation; only the wait
	// for a slot below honours it. Once a request is on the wire, cancelling
	// it saves nothing -- the server does the work regardless and the host's
	// budget is already spent -- and abandoning the answer means the caller
	// who comes back pays for it a second time. So a cancel reaches what is
	// still queued, which under a rate budget is most of what waits, and
	// nothing that has been sent. The request's own time limit, w below,
	// still bounds it: w holds the only cancel this context has.
	reqCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	w := &watch{cancel: cancel}
	// Until the body is handed to the caller, every way out of here ends the
	// request's context; from then on the body's Close does.
	handedOff := false
	defer func() {
		if !handedOff {
			w.stop()
		}
	}()
	// sent is whether a write's headers were written toward the server, on
	// ANY hop: the trace rides the context every hop is built on, and a write
	// takes a second one when newHTTPClient follows a same-host 307 or 308.
	// Asked of the request rather than read off the error, because the error
	// cannot say it: a dial cut off by the client's timeout carries no
	// *net.OpError, and a second hop's dial error looks exactly like the
	// first's (#219).
	var sent atomic.Bool
	if write {
		reqCtx = httptrace.WithClientTrace(reqCtx, &httptrace.ClientTrace{
			WroteHeaders: func() { sent.Store(true) },
		})
	}
	req, err := http.NewRequestWithContext(reqCtx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	// The auth header is per kind, not universal. Atlassian Data Center takes
	// a PAT as a bearer token; every curl example in GitLab's API
	// documentation uses PRIVATE-TOKEN instead; Atlassian Cloud has no PATs
	// at all and authenticates as base64(email:token). Sending the wrong one
	// is a 401 that reads like a bad token, so it is chosen here rather than
	// guessed at per call.
	//
	// The credential decides when it says so, and the source's kind and
	// deployment decide otherwise (SchemeFor). That order is what lets a
	// vault credential carry its own scheme without changing a single
	// existing install: everything stored before the vault -- and everything
	// a test store hands back -- has an empty Kind and takes the second
	// branch, exactly as it always did.
	for k, v := range lb.header {
		req.Header.Set(k, v)
	}
	for _, k := range reservedHeaders {
		req.Header.Del(k)
	}
	//
	// An anonymous client skips the choice entirely rather than choosing with
	// an empty token: a bearer header with nothing after it, or Basic with an
	// empty pair, is still a credential header, and a probe sends none.
	if !c.anonymous {
		switch c.scheme_() {
		case KindPrivateToken:
			req.Header.Set("PRIVATE-TOKEN", c.token)
		case KindBasic:
			req.SetBasicAuth(c.account, c.token)
		default:
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
	}
	req.Header.Set("Accept", accept)
	ua := c.userAgent
	if ua == "" {
		ua = "antler-cli/" + version.String()
	}
	req.Header.Set("User-Agent", ua)
	if body != nil {
		// Without this Jira accepts the POST, ignores the body and answers as
		// though the search were empty -- no error, nought results. Replay
		// cannot catch it because replay sends nothing, which is what the live
		// half of the parity criterion is for.
		req.Header.Set("Content-Type", lb.contentType)
	}
	// The slot is taken AFTER the request is built, so a build that fails
	// cannot leak one, and it is handed back on every path out of here.
	lim := limiterFor(c.target.Host, c.target.RequestsPerSecond, c.rateDir)
	if err := lim.acquire(ctx); err != nil {
		return nil, err
	}
	hc := c.http
	if lb.noRedirect {
		cp := *c.http
		cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		hc = &cp
	}
	// The clock starts once the slot is held: time spent queueing behind the
	// host's budget is not the request's, as it never was under the
	// client-wide Timeout this replaces.
	switch {
	case lb.stream:
		w.start(idleTimeout, true)
	case lb.upload > 0:
		w.start(lb.upload, false)
	default:
		w.start(requestTimeout, false)
	}
	resp, err := hc.Do(req)
	if err != nil {
		lim.release()
		// First, ahead of the caller's cancellation and of "was it sent":
		// the server answered, and what it answered is the whole story.
		var rw *redirectedWrite
		if errors.As(err, &rw) {
			return nil, rw.refusal(c.target.Host, write)
		}
		// A request whose caller has stopped waiting is not an unreachable
		// host, even when the connection then fails: reporting it as "Is the
		// VPN up?" would put a network banner on the TUI for a row the cursor
		// has already left, and cache it under the key the user may walk back
		// to.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		if sent.Load() {
			// The request may have reached the server, and a retry of a
			// write is a second copy of it -- a comment posted twice, a file
			// attached twice -- which nothing here can take back.
			if lb.upload > 0 {
				return nil, unanswered(err, "%w: %s did not answer, or the upload was cut off (limit %s). "+
					"It may have landed: check it before sending it again",
					ErrMayHaveLanded, c.target.Host, lb.upload.Round(time.Second))
			}
			return nil, unanswered(err, "%w: %s did not answer. "+
				"It may have landed: check it before sending it again",
				ErrMayHaveLanded, c.target.Host)
		}
		return nil, unanswered(err, "%w: %s. %s", ErrUnreachable, c.target.Host, c.NetworkHint())
	}
	lim.observe(resp.StatusCode, parseRetryAfter(resp.Header, time.Now()))
	// A redirect Go handed back unfollowed: one naming no Location, or a 307
	// whose body it could not send again. CheckRedirect never saw it, and a
	// 3xx is below 400, so without this a write answered so read as done --
	// B3 by another road. SendReply asks for every 3xx back, and judges it.
	if !lb.noRedirect && method != http.MethodGet && method != http.MethodHead && isRedirect(resp.StatusCode) {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		lim.release()
		rw := &redirectedWrite{status: resp.StatusCode, why: notReplayable}
		if loc, err := resp.Location(); err == nil {
			rw.target = loc
		} else {
			rw.why = "a redirect that points nowhere is no answer to anything but a GET"
		}
		return nil, rw.refusal(c.target.Host, write)
	}
	// urllib raises for any 4xx or 5xx, so the Python side translates them all
	// here; without this a 404 body decoded cleanly and the command carried on
	// as though the issue existed. A probe's status is its answer (see
	// labelling.probe), except a throttle, which the retry below needs as an
	// error to wait on.
	if resp.StatusCode >= 400 && !(lb.probe && !throttles(resp.StatusCode, parseRetryAfter(resp.Header, time.Now()))) {
		// Read and closed here rather than deferred, so the slot is handed
		// back after the body is done with and not before it.
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		lim.release()
		switch resp.StatusCode {
		case http.StatusUnauthorized:
			return nil, fmt.Errorf("%w: the %s PAT is invalid or expired", ErrBadToken, c.target.Name)
		case http.StatusNotFound:
			return nil, fmt.Errorf("%w: %s", ErrNotFound, path)
		}
		se := &StatusError{
			Code: resp.StatusCode, Host: c.target.Host, Path: path,
			Body: clip400(string(detail)),
			// Parsed for every status, because it costs a header lookup and
			// the alternative is a branch that has to know which statuses
			// carry it. Only a throttle (see throttles) is acted on.
			RetryAfter: parseRetryAfter(resp.Header, time.Now()),
		}
		if write && gatewayStatus(se.Code) {
			// A 502, 503 or 504 is usually a proxy answering FOR the server,
			// and the server behind it may have acted on the write already:
			// a 504 is the proxy giving up on an answer the server may still
			// be writing. Worded as a bare status it read as "refused", which
			// is the invitation to a second copy that ErrMayHaveLanded exists
			// to withhold (C4). Both wrapped, so StatusOf still answers.
			return nil, fmt.Errorf("%w: %w. That status can come from a proxy after the server acted. "+
				"It may have landed: check it before sending it again", ErrMayHaveLanded, se)
		}
		return nil, se
	}
	// The headers are bytes too: an idle window starts again from them.
	w.progress()
	// The slot is held until the CALLER closes the body, because for Stream --
	// an attachment download -- the body read is the occupancy. So is the
	// time limit, for the same reason: the body read is part of the request.
	resp.Body = &releaseOnce{ReadCloser: &watchedBody{ReadCloser: resp.Body, w: w, host: c.target.Host}, release: lim.release}
	handedOff = true
	return resp, nil
}

// watch is one request's time limit, in place of http.Client.Timeout: a
// deadline for a JSON call or a write, or for a body read through Do a window
// that every arriving byte starts again. It owns the cancel of the request's
// context, which is how either ends the request.
//
// An idle window measures the gaps between the bytes the caller READS, so a
// caller that stops reading for longer than it -- rather than a server that
// stops sending -- is judged stalled too. Every caller of Do reads its body
// straight through, to a file or to memory.
type watch struct {
	cancel context.CancelFunc
	limit  time.Duration
	idle   bool
	// timer is set by start, before the request is sent, and only read after.
	timer *time.Timer
	// fired is what tells a body read that failed because the limit ended
	// the request from one the network failed.
	fired atomic.Bool
}

func (w *watch) start(limit time.Duration, idle bool) {
	w.limit, w.idle = limit, idle
	w.timer = time.AfterFunc(limit, func() {
		w.fired.Store(true)
		w.cancel()
	})
}

// progress is a byte arriving. It starts an idle window again and leaves a
// deadline alone.
func (w *watch) progress() {
	if w.idle && w.timer != nil {
		w.timer.Reset(w.limit)
	}
}

// stop ends the request's context, as every request must: on an error path
// before the body is handed over, or when the caller closes the body.
func (w *watch) stop() {
	if w.timer != nil {
		w.timer.Stop()
	}
	w.cancel()
}

// expired is a body read the limit cut off, in words. A stalled transfer
// wraps ErrStalled rather than ErrUnreachable: the host answered, so the VPN
// is up, and saying otherwise sends the person to the wrong problem.
func (w *watch) expired(host string) error {
	if w.idle {
		return fmt.Errorf("%w: %s sent nothing for %s", ErrStalled, host, w.limit)
	}
	return fmt.Errorf("%s did not finish answering within %s", host, w.limit)
}

// watchedBody is a response body that reports each byte to its watch, says
// so when the watch is what ended it, and ends the request when closed.
type watchedBody struct {
	io.ReadCloser
	w    *watch
	host string
}

func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.w.progress()
	}
	if err != nil && err != io.EOF && b.w.fired.Load() {
		err = b.w.expired(b.host)
	}
	return n, err
}

func (b *watchedBody) Close() error {
	err := b.ReadCloser.Close()
	b.w.stop()
	return err
}

// isRedirect is a status Go's client would follow, given a Location.
func isRedirect(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// gatewayStatus is a status a proxy in front of the server answers with when
// the server behind it failed, was unavailable, or did not answer in time.
func gatewayStatus(code int) bool {
	return code == http.StatusBadGateway || code == http.StatusServiceUnavailable || code == http.StatusGatewayTimeout
}

// StatusError is a 4xx or 5xx that is not one of the two translated above.
//
// It carries the status code so an adapter can answer differently for one it
// has a better sentence for, which is the whole reason it is a type rather
// than the fmt.Errorf it replaced: GitLab answers 403 both for "your token
// cannot see this" and for "this project has the feature switched off", and
// the only layer that knows a request was a feature endpoint is the adapter
// that built it. Nothing here interprets the code -- translating a status into
// a sentence about a product is exactly what this package must not do.
//
// Error() is byte-identical to the message that preceded it, deliberately: the
// status seam was added for one adapter's benefit and must not reword every
// other command's failures on the way past.
type StatusError struct {
	Code int
	Host string
	// Path is the already-escaped request path, for a caller that wants to say
	// which endpoint refused. It is not in Error(): rail 1 keeps a host out of
	// an error string, and a path is the half of a URL that survives that.
	Path string
	Body string
	// RetryAfter is what a 429's Retry-After header asked for, or 0 when the
	// host sent none. It is deliberately NOT in Error(): a field is added
	// here, a sentence is not, and the message stays byte-identical for every
	// status. throttled() is what names the delay, by wrapping.
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("HTTP %d from %s: %s", e.Code, e.Host, e.Body)
}

// StatusOf is the status code behind an error, or 0 when it was not an HTTP
// status at all. A helper rather than an errors.As at each call site, because
// every caller wants the number and none wants the struct.
func StatusOf(err error) int {
	var se *StatusError
	if errors.As(err, &se) {
		return se.Code
	}
	return 0
}

// unansweredError is a request that got no answer. The reason stays out of its
// text, which is for a person, and out of its Unwrap chain: a request cut off
// at its time limit ends in context.Canceled, and errors.Is must not read that
// as the caller's own cancel.
type unansweredError struct {
	error
	cause error
}

func (e *unansweredError) Unwrap() error { return errors.Unwrap(e.error) }

func unanswered(cause error, format string, args ...any) error {
	return &unansweredError{error: fmt.Errorf(format, args...), cause: cause}
}

// CauseOf is why a request got no answer, as the connection reported it, or
// nil when err is not that. It is for a program deciding what to advise -- an
// untrusted certificate wants different words than a VPN that is off -- and
// its text is not for showing: it carries the request's address.
func CauseOf(err error) error {
	var u *unansweredError
	if errors.As(err, &u) {
		return u.cause
	}
	return nil
}

// SetSchemeForTest points the client at a local server instead of the target's
// real host. It exists because scheme and the http.Client are unexported -- the
// alternative was making them public API, which would let production code aim a
// bearer token at an arbitrary host by assignment. Tests in other packages need
// it; nothing else may call it.
func (c *Client) SetSchemeForTest(scheme string, hc *http.Client) {
	c.scheme = scheme
	c.http = hc
}

// Host is the target's hostname, read-only. An adapter that must decide
// whether a server-supplied URL still points at ITS server -- rather than
// follow it wherever it points -- needs this to compare against; jirav2's
// attachment content path is the first caller.
func (c *Client) Host() string { return c.target.Host }

// scheme_ is the authentication scheme this call uses: what the credential
// says, or what the source's kind and deployment imply when the credential
// says nothing. It passed the host where the deployment belongs (D7), so a
// Cloud source with such a credential sent Bearer and read as a bad token.
//
// SchemeFor is the mapping, and it is exported because `antler auth migrate`
// has to record the same answer when it copies a credential into the vault. Two
// copies of this table would drift, and the failure mode is a 401 that reads
// like a bad token.
func (c *Client) scheme_() string {
	if c.credKind != "" {
		return c.credKind
	}
	return SchemeFor(c.target.Kind, c.target.Deployment)
}

// SchemeForKind maps a source kind to the scheme its server expects, for a
// caller that has no host to hand.
//
// Prefer SchemeFor. This stays because removing it would touch every caller
// for no benefit, and because a kind ALONE still answers correctly for every
// non-Atlassian source.
func SchemeForKind(kind string) string { return SchemeFor(kind, "") }

// DeploymentCloud is the deployment string a Cloud source carries. The value
// is decided by the contract table in internal/cli and travels on the Target;
// this package does not derive it, because deriving it here was one of three
// copies of the same host-suffix rule.
const DeploymentCloud = "cloud"

// SchemeFor answers from the kind and the DEPLOYMENT, never from the host.
//
// It used to sniff the host for ".atlassian.net". That rule now lives in
// exactly one place -- default contract resolution in internal/cli -- and the
// answer travels here as data, because three packages deriving the same fact
// from a hostname is three things a custom domain breaks at once.
//
// An empty deployment reads as Data Center, which is the safe default and what
// every Target built by hand in a test carries.
func SchemeFor(kind, deployment string) string {
	switch kind {
	case "gitlab":
		return KindPrivateToken
	case "jira-cloud", "confluence-cloud":
		return KindBasic
	case "jenkins":
		// Jenkins authenticates an API token as basic user:token, on every
		// deployment; a bearer header is read as no credential at all.
		return KindBasic
	}
	if deployment == DeploymentCloud {
		// Atlassian Cloud authenticates as base64(email:api-token). Sending
		// a bearer token there is a 401 that reads like a bad credential,
		// which is the failure this exists to prevent.
		return KindBasic
	}
	return KindBearer
}

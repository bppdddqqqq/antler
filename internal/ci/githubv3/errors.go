package githubv3

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// missing turns GitHub's 404 into the typed error, worded as the code role
// words it (pkg/forge/githubv3's notFound): GitHub answers 404 rather than 403
// for a private repository a token cannot see, so "absent" and "not yours"
// arrive identically, and a bare "no such job" sends a person looking for a
// typo in a name that was right. Every other failure passes through as the
// client reported it.
func missing(err, typed error, what string) error {
	if !errors.Is(err, transport.ErrNotFound) {
		return err
	}
	return fmt.Errorf("%w: %s does not exist, or this token cannot see it.\n"+
		"  GitHub answers 404 rather than 403 for a private repository a token has no access to, "+
		"so the two are indistinguishable from the response.\n"+
		"  For a fine-grained token, check that it lists this repository and grants Actions (read).", typed, what)
}

// limited is a rate-limit refusal in words, still carrying the transport's
// *StatusError for a caller that asks for the status.
type limited struct {
	words string
	err   error
}

func (e *limited) Error() string { return e.words }
func (e *limited) Unwrap() error { return e.err }

// rateLimited words a 403 whose body names a rate limit. GitHub signals its
// secondary limit, and an exhausted primary one, with 403 as well as 429.
// The transport throttles a 403 only when it carries Retry-After -- a read
// was then asked again, up to its ceiling, before it reached here -- so that
// one's words name the wait and claim nothing about retrying. Without the
// header the refusal is only worded, and nothing is retried: a retry before
// the limit lifts is what GitHub says extends it. Any other error passes
// through.
func rateLimited(err error) error {
	var se *transport.StatusError
	if !errors.As(err, &se) || se.Code != http.StatusForbidden {
		return err
	}
	body := strings.ToLower(se.Body)
	if !strings.Contains(body, "rate limit") {
		return err
	}
	which := "GitHub's rate limit for this token"
	if strings.Contains(body, "secondary rate limit") {
		which = "GitHub's secondary rate limit"
	}
	if se.RetryAfter > 0 {
		return &limited{
			words: fmt.Sprintf("%s refused this request (HTTP 403) and asked to wait %s. Wait that long before asking again.",
				which, se.RetryAfter.Round(time.Second)),
			err: err,
		}
	}
	return &limited{
		words: which + " refused this request (HTTP 403); nothing was retried. Wait a few minutes before asking again.",
		err:   err,
	}
}

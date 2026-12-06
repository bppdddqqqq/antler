package transport

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// The status has to be recoverable from the error, because one adapter needs
// to answer a 403 differently -- GitLab returns it both for "your token cannot
// see this" and for "this project has the feature switched off", and only the
// adapter knows the request was a feature endpoint.
//
// The message must NOT have moved. This seam was added for one adapter's
// benefit, and rewording every other command's failures on the way past is
// exactly the kind of change that is invisible until somebody greps for a
// string they have relied on for a year.
func TestTheStatusIsRecoverableAndTheMessageIsUnchanged(t *testing.T) {
	for _, code := range []int{403, 409, 500} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte("boom"))
		}))
		t.Cleanup(srv.Close)
		host := strings.TrimPrefix(srv.URL, "http://")
		c, err := New(config.Target{Name: "t", Host: host, CredentialKey: "k"}, fakeStore{"k": "tok"}, Options{})
		if err != nil {
			t.Fatal(err)
		}
		c.SetSchemeForTest("http", srv.Client())

		_, _, err = c.JSONRaw(context.Background(), "/x", nil, nil)
		if err == nil {
			t.Fatalf("%d: want an error", code)
		}
		if got := StatusOf(err); got != code {
			t.Errorf("StatusOf = %d, want %d", got, code)
		}
		if want := fmt.Sprintf("HTTP %d from %s: boom", code, host); err.Error() != want {
			t.Errorf("message is %q, want %q -- it must not have moved", err, want)
		}
	}
}

// The two statuses translated above StatusError keep their own sentences, and
// answer 0 -- a caller asking "was this an HTTP status" gets the honest no
// rather than a number that would send it down the wrong branch.
func TestTheTranslatedStatusesAreNotStatusErrors(t *testing.T) {
	for _, c := range []struct {
		code     int
		sentinel error
	}{{401, ErrBadToken}, {404, ErrNotFound}} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.code)
		}))
		t.Cleanup(srv.Close)
		cl, err := New(config.Target{
			Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k",
		}, fakeStore{"k": "tok"}, Options{})
		if err != nil {
			t.Fatal(err)
		}
		cl.SetSchemeForTest("http", srv.Client())
		_, _, err = cl.JSONRaw(context.Background(), "/x", nil, nil)
		if !errors.Is(err, c.sentinel) {
			t.Errorf("%d: got %v, want the sentinel", c.code, err)
		}
		if got := StatusOf(err); got != 0 {
			t.Errorf("%d: StatusOf = %d, want 0 -- it is not a StatusError", c.code, got)
		}
	}
}

func TestStatusOfANonHTTPErrorIsZero(t *testing.T) {
	if got := StatusOf(errors.New("something else")); got != 0 {
		t.Errorf("StatusOf = %d, want 0", got)
	}
	if got := StatusOf(nil); got != 0 {
		t.Errorf("StatusOf(nil) = %d, want 0", got)
	}
}

// The auth scheme follows the HOST, not the kind.
//
// Measured in P0: a Cloud site is *.atlassian.net, the same marker the grand
// design already uses to derive Confluence's base path. Keying this on a
// "jira-cloud" kind instead would mean inventing a kind D2 deliberately does
// not have -- a Cloud source is {kind: "jira", api: "2"} -- and sending a
// bearer token to Cloud is a 401 that reads like a bad credential.
// TestTheSchemeFollowsTheDeploymentNotTheHost. This package used to sniff the
// host for ".atlassian.net". It does not any more: which deployment a source
// is, is configuration, and the answer arrives here on the Target. The
// host-suffix edge cases that used to live here are gone with the rule -- they
// were testing a guess this design removed rather than relocated.
func TestJenkinsSchemeIsBasic(t *testing.T) {
	if got := SchemeFor("jenkins", "dc"); got != KindBasic {
		t.Errorf("SchemeFor(jenkins, dc) = %q, want basic", got)
	}
}

func TestTheSchemeFollowsTheDeploymentNotTheHost(t *testing.T) {
	for _, c := range []struct{ kind, deployment, want string }{
		{"jira", "dc", KindBearer},
		{"jira", "cloud", KindBasic},
		{"confluence", "dc", KindBearer},
		{"confluence", "cloud", KindBasic},
		{"bitbucket", "dc", KindBearer},
		// GitLab wins on kind wherever it is deployed: PRIVATE-TOKEN is
		// GitLab's, whatever the deployment says.
		{"gitlab", "saas", KindPrivateToken},
		{"gitlab", "cloud", KindPrivateToken},
		// An empty deployment reads as Data Center -- the safe default, and
		// what every Target built by hand in a test carries.
		{"jira", "", KindBearer},
		{"confluence", "", KindBearer},
		// The two legacy kind names still answer Basic on their own.
		{"jira-cloud", "", KindBasic},
		{"confluence-cloud", "", KindBasic},
	} {
		if got := SchemeFor(c.kind, c.deployment); got != c.want {
			t.Errorf("SchemeFor(%q, %q) = %q, want %q", c.kind, c.deployment, got, c.want)
		}
	}
	if got := SchemeForKind("gitlab"); got != KindPrivateToken {
		t.Errorf("SchemeForKind(gitlab) = %q", got)
	}
}

package bitbucketv1

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Who the credential belongs to cannot change within a process, so it is
// asked once -- including when several callers ask at the same moment, which
// is what a dashboard's launch does: the identity lookup for the badges and a
// "mine" section's author filter go out together. Two answers to one
// question is a request of the host's budget spent on nothing, and before the
// lock the memo was a data race besides.
func TestConcurrentCallersAskWhoTheViewerIsOnce(t *testing.T) {
	var asked atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("X-AUSERNAME", "someone")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"values": []}`))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "bitbucket"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	a := New(c, "code.example.invalid", "test-code")

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			u, err := a.Me(context.Background())
			if err != nil || u.Name != "someone" {
				t.Errorf("Me() = %+v, %v", u, err)
			}
		}()
	}
	wg.Wait()
	if n := asked.Load(); n != 1 {
		t.Fatalf("eight concurrent callers made %d requests, want 1", n)
	}
}

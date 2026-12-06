package jira

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// fieldServer serves GET /field and counts how many times it was asked.
func fieldServer(t *testing.T, calls *int) (*transport.Client, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode([]map[string]string{
			{"id": "summary", "name": "Summary"},
			// Deliberately NOT customfield_10007. That is the id on one real
			// server, and a test that used it would pass against an
			// implementation which hardcoded the number -- which is the exact
			// thing rail 7 forbids.
			{"id": "customfield_54321", "name": "Sample Criteria"},
			{"id": "customfield_10101", "name": "  Story Points  "},
			{"id": "", "name": "No Id At All"},
		})
	}))
	host := srv.URL[len("http://"):]
	c, err := transport.New(config.Target{Name: "jira", Host: host, CredentialKey: "svc", Kind: "jira"},
		secret.Credentials(secret.Fake{"svc": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return c, srv.Close
}

func newFields(t *testing.T, c *transport.Client) *Fields {
	return &Fields{Client: c, CachePath: filepath.Join(t.TempDir(), "jira-fields.json")}
}

// Rail 7: fields resolve by name, never by a hardcoded id.
func TestIDResolvesByName(t *testing.T) {
	calls := 0
	c, done := fieldServer(t, &calls)
	defer done()
	f := newFields(t, c)
	got, err := f.ID(context.Background(), "Sample Criteria")
	if err != nil {
		t.Fatal(err)
	}
	if got != "customfield_54321" {
		t.Fatalf("got %q -- the id must come from the server, not from source", got)
	}
	// Name matching is case- and space-insensitive, as the Python side is.
	if got, _ := f.ID(context.Background(), "story points"); got != "customfield_10101" {
		t.Fatalf("trimmed/lowercased lookup failed: %q", got)
	}
}

// Rail 7 again: absent must stay distinguishable from empty.
func TestAnUnknownFieldResolvesToAbsentNotEmpty(t *testing.T) {
	calls := 0
	c, done := fieldServer(t, &calls)
	defer done()
	f := newFields(t, c)
	found, absent, err := f.Resolve(context.Background(), []string{"Summary", "No Such Field", "Summary"})
	if err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 || found[0].ID != "summary" {
		t.Fatalf("found = %+v; ids must deduplicate in order", found)
	}
	if len(absent) != 1 || absent[0] != "No Such Field" {
		t.Fatalf("absent = %v", absent)
	}
}

func TestAConfigOverrideWinsOverDiscovery(t *testing.T) {
	calls := 0
	c, done := fieldServer(t, &calls)
	defer done()
	f := newFields(t, c)
	f.Overrides = map[string]string{"sample_criteria": "customfield_99999"}
	got, err := f.ID(context.Background(), "Sample Criteria")
	if err != nil {
		t.Fatal(err)
	}
	if got != "customfield_99999" {
		t.Fatalf("got %q, want the override", got)
	}
	if calls != 0 {
		t.Fatalf("an override must not need the field list; %d calls made", calls)
	}
}

func TestABareCustomFieldIdNeedsNoLookup(t *testing.T) {
	calls := 0
	c, done := fieldServer(t, &calls)
	defer done()
	got, err := newFields(t, c).ID(context.Background(), "CustomField_10123")
	if err != nil {
		t.Fatal(err)
	}
	if got != "customfield_10123" {
		t.Fatalf("got %q", got)
	}
	if calls != 0 {
		t.Fatalf("a bare id must not need the field list; %d calls made", calls)
	}
}

// Rail 8: the map is cached on disk, because one run is one process.
func TestTheFieldMapIsCachedOnDiskAndExpires(t *testing.T) {
	calls := 0
	c, done := fieldServer(t, &calls)
	defer done()
	path := filepath.Join(t.TempDir(), "jira-fields.json")

	f1 := &Fields{Client: c, CachePath: path}
	if _, err := f1.Map(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("first call made %d requests", calls)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("nothing was written to disk: %v", err)
	}

	// A second process, same cache file: no request.
	f2 := &Fields{Client: c, CachePath: path}
	if _, err := f2.Map(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("a fresh cache still made a request (%d total)", calls)
	}

	// A day later it is refetched.
	f3 := &Fields{Client: c, CachePath: path, Now: func() time.Time {
		return time.Now().Add(FieldCacheTTL + time.Minute)
	}}
	if _, err := f3.Map(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("an expired cache did not refetch (%d requests)", calls)
	}
}

// An unwritable cache directory must not fail a read command.
func TestAnUnwritableCacheDoesNotFailTheLookup(t *testing.T) {
	calls := 0
	c, done := fieldServer(t, &calls)
	defer done()
	f := &Fields{Client: c, CachePath: "/proc/nonexistent/deep/jira-fields.json"}
	got, err := f.ID(context.Background(), "Summary")
	if err != nil {
		t.Fatalf("an unwritable cache must not fail the lookup: %v", err)
	}
	if got != "summary" {
		t.Fatalf("got %q", got)
	}
}

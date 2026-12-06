package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// codeAdapterOnTestServer builds contract c's code adapter against a server
// that answers every request with an empty listing, recording what it was
// asked.
func codeAdapterOnTestServer(t *testing.T, c pkgclient.Contract) (forge.Code, *[]string) {
	t.Helper()
	asked := &[]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+r.URL.Path)
		w.Header().Set("X-AUSERNAME", "a.developer")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"values":[]}`))
	}))
	t.Cleanup(srv.Close)
	cl, err := transport.New(config.Target{
		Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"),
		CredentialKey: "k", Kind: c.Kind,
	}, secret.Credentials(secret.Fake{"k": "NOTAREALTOKEN"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cl.SetSchemeForTest("http", srv.Client())
	return c.Code(pkgclient.Deps{
		Client:   cl,
		Source:   config.Source{Name: "src", Kind: c.Kind, Host: "code.example.invalid"},
		Contract: c,
		Projects: []string{"PROJ/repo-one"},
	}), asked
}

// Every code adapter decides about FeatureDraftEdit, and its declaration and
// EditPR agree: the TUI hides `W` (mark ready) where it is not declared, so a
// declaration that lied would hide a key that works, or offer one that is
// refused only after its confirmation -- the defect G-P5 names.
//
// An undeclared host must refuse Draft before any request; a declaring one
// must get as far as asking its server (the read of the pull request it
// edits, or the edit itself).
func TestEveryCodeAdapterDecidesAboutDraftEdit(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Code == nil {
			continue
		}
		checked++
		t.Run(c.ID, func(t *testing.T) {
			a, asked := codeAdapterOnTestServer(t, c)
			w, ok := a.(forge.CodeWriter)
			if !ok {
				t.Fatalf("%s's code adapter is not a forge.CodeWriter", c.ID)
			}
			declared := a.Capabilities().Can(forge.FeatureDraftEdit)
			ready := false
			_, err := w.EditPR(context.Background(), forge.ParseRepoRef("PROJ/repo-one"), "1",
				forge.EditIntent{Draft: &ready})
			switch {
			case !declared && err == nil:
				t.Fatalf("%s does not declare %q, and EditPR took a Draft without refusing it",
					c.ID, forge.FeatureDraftEdit)
			case !declared && len(*asked) != 0:
				t.Fatalf("%s does not declare %q, and asked %v before refusing it", c.ID, forge.FeatureDraftEdit, *asked)
			case declared && len(*asked) == 0:
				t.Fatalf("%s declares %q and refused a Draft without asking its server: %v",
					c.ID, forge.FeatureDraftEdit, err)
			}
		})
	}
	if checked < 3 {
		t.Fatalf("only %d code adapters were checked; the contract table has more than that", checked)
	}
}

// Every code adapter says what it calls itself and a decline, so nothing
// above pkg/forge keeps a list of host names to compare a kind against.
func TestEveryCodeAdapterNamesItself(t *testing.T) {
	checked := 0
	for _, c := range pkgclient.Contracts() {
		if c.Code == nil {
			continue
		}
		checked++
		t.Run(c.ID, func(t *testing.T) {
			a, _ := codeAdapterOnTestServer(t, c)
			v, ok := a.(forge.Vocabulary)
			if !ok {
				t.Fatalf("%s's code adapter is not a forge.Vocabulary", c.ID)
			}
			if w := v.Words(); w.Product == "" || w.Decline == "" {
				t.Fatalf("%s names itself %+v; both words are needed", c.ID, w)
			}
		})
	}
	if checked < 3 {
		t.Fatalf("only %d code adapters were checked", checked)
	}
}

// Every wiki adapter names itself, as every code host does: antler tui's `3`
// read "Confluence" on a GitLab workspace, where it is the project's wiki.
// Words is a local declaration, so the adapter is built with no client and
// asked nothing.
func TestEveryWikiAdapterNamesItself(t *testing.T) {
	names := map[string]bool{}
	for _, c := range pkgclient.Contracts() {
		if c.Wiki == nil {
			continue
		}
		t.Run(c.ID, func(t *testing.T) {
			a := c.Wiki(pkgclient.Deps{Contract: c})
			v, ok := a.(wiki.Vocabulary)
			if !ok {
				t.Fatalf("%s's wiki adapter is not a wiki.Vocabulary", c.ID)
			}
			if w := v.Words(); w.Product == "" {
				t.Fatalf("%s names itself %+v", c.ID, w)
			} else {
				names[w.Product] = true
			}
		})
	}
	if len(names) < 2 {
		t.Fatalf("the wiki adapters name themselves %v; Confluence and the GitLab wiki are two things", names)
	}
}

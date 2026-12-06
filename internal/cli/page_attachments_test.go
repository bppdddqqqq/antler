package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// confluenceAttachmentEnv is a Confluence whose page 77 holds two files, and
// which serves their bytes where its download links say.
func confluenceAttachmentEnv(t *testing.T) (*Env, *bytes.Buffer) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/content/77/child/attachment"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"results":[
				{"id":"att1","title":"spec.yaml","extensions":{"fileSize":11},
				 "_links":{"download":"/download/attachments/77/spec.yaml?version=1"}},
				{"id":"att2","title":"diagram.png","extensions":{"fileSize":4},
				 "_links":{"download":"/download/attachments/77/diagram.png"}}],"_links":{}}`))
		// The link's query arrives AS a query: a "?" left in the path was
		// escaped to %3F and answered 404.
		case r.URL.Path == "/download/attachments/77/spec.yaml" && r.URL.Query().Get("version") == "1":
			_, _ = w.Write([]byte("openapi: 3"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", t.TempDir())
	isolateAttachments(t)
	var out bytes.Buffer
	cfg := &config.Config{Resolution: &config.Resolution{
		Org: "test-org",
		Roles: map[config.Role]config.Source{
			config.RoleWiki: {Name: "test-wiki", Kind: "confluence",
				Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "svc"},
		},
	}}
	cfg.Eff = effWithRepos(t, "confluence", nil)
	return &Env{
		Opts: &Options{MaxChars: 6000}, Stdout: &out, Stderr: &bytes.Buffer{},
		Stdin: strings.NewReader(""), Store: secret.Fake{"svc": "NOTAREALTOKEN"}, Cfg: cfg,
		aimClientAtTest: func(c *transport.Client) { c.SetSchemeForTest("http", srv.Client()) },
	}, &out
}

// #225: a file attached to a page could only be fetched in a browser.
func TestAPagesAttachmentIsListedAndFetched(t *testing.T) {
	env, out := confluenceAttachmentEnv(t)
	if err := runRegistered(t, env, pageAttachmentsRegistration(), "77"); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"page 77: 2 attachments", "spec.yaml", "diagram.png", "antler page attachment-get 77 --all"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("listing lacks %q:\n%s", want, out)
		}
	}

	out.Reset()
	if err := runRegistered(t, env, pageAttachmentGetRegistration(), "77", "--name", "SPEC.yaml"); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(pageAttachmentDir("77"), "spec.yaml"))
	if err != nil || string(got) != "openapi: 3" {
		t.Fatalf("fetched %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(pageAttachmentDir("77"), "diagram.png")); err == nil {
		t.Fatal("--name fetched a file it did not name")
	}
}

func TestAPageAttachmentPickIsRefusedWhenAmbiguous(t *testing.T) {
	env, _ := confluenceAttachmentEnv(t)
	err := runRegistered(t, env, pageAttachmentGetRegistration(), "77")
	if err == nil || !strings.Contains(err.Error(), "2 attachments on that page") {
		t.Fatalf("err = %v", err)
	}
}

// A GitLab wiki's uploads are links in the page's text; there is no list to
// read, and the command says so rather than answering an empty one.
func TestAGitLabWikiRefusesPageAttachments(t *testing.T) {
	env, _ := gitlabExampleEnv(t)
	err := runRegistered(t, env, pageAttachmentsRegistration(), "home")
	if err == nil || !strings.Contains(err.Error(), "keeps no attachment list") {
		t.Fatalf("err = %v", err)
	}
}

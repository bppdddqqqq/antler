package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// isolateAttachments points antler's download folder at a fresh temporary
// directory for one test, so a download neither lands in the machine's real
// temp folder nor depends on what an earlier run left there.
func isolateAttachments(t *testing.T) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
}

// B1: --out and --force let whoever drives the command -- an agent steered by
// ticket text, through the MCP read tool or through the Bash spelling the
// write guard approves as a read -- put an attachment's bytes at any path,
// ~/.zshrc and a clone's .claude/settings.json included. A download now lands
// only in antler's own folder, so neither flag may be reachable from any of
// the three surfaces: the spec, the MCP schema, and the command line.
func TestAttachmentGetHasNoDestinationFlag(t *testing.T) {
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", t.TempDir())
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	isolateAttachments(t)

	for _, reg := range []registration{attachmentGetRegistration(), pageAttachmentGetRegistration()} {
		for _, f := range reg.spec.allFlags() {
			if f.Long == "--out" || f.Long == "--force" || f.Short == "-o" {
				t.Errorf("%s %s declares %s %s", reg.group, reg.spec.Name, f.Short, f.Long)
			}
		}
	}

	tools := map[string]map[string]any{}
	for _, tool := range mcpTools(config.Builtin()) {
		props, _ := tool.InputSchema["properties"].(map[string]any)
		tools[tool.Name] = props
	}
	// The positional each tool requires, so a call is refused for the
	// parameter named and not for a missing key.
	for name, positional := range map[string]string{
		mcpToolPrefix + "issue_attachment_get": "key",
		mcpToolPrefix + "page_attachment_get":  "id",
	} {
		props, ok := tools[name]
		if !ok {
			t.Fatalf("no MCP tool %s; this check would pass by not looking", name)
		}
		for _, p := range []string{"out", "force"} {
			if _, has := props[p]; has {
				t.Errorf("%s offers %q", name, p)
			}
			args := map[string]any{positional: "77", p: "~"}
			if _, err := mcpArgv(name, args); err == nil || !strings.Contains(err.Error(), `"`+p+`"`) {
				t.Errorf("%s accepted %v: %v", name, args, err)
			}
		}
	}

	for _, path := range [][]string{{"issue", "attachment-get"}, {"page", "attachment-get"}} {
		out, errb, code := runAntler(t, append(append([]string{}, path...), "--help")...)
		if code != 0 {
			t.Fatalf("%v --help: exit %d, %s", path, code, errb)
		}
		for _, s := range []string{"--out", "--force", "-o,"} {
			if strings.Contains(out, s) {
				t.Errorf("%v --help still offers %s:\n%s", path, s, out)
			}
		}
		// The shell spelling the write guard approves is refused while
		// parsing, before anything is fetched.
		for _, flag := range []string{"--out", "-o", "--force"} {
			argv := append(append([]string{}, path...), "EXAMPLE-1", flag)
			if flag != "--force" {
				argv = append(argv, "/tmp/elsewhere")
			}
			_, errb, code := runAntler(t, argv...)
			if code == 0 || !strings.Contains(errb, "unknown") {
				t.Errorf("%v: exit %d, stderr %q; want an unknown-flag refusal", argv, code, errb)
			}
		}
	}
}

// versionedPageEnv is a Confluence whose page 77 holds a file for each title,
// in that order, and whose bytes change every time one is fetched: the first
// fetch of a file answers "v1", the next "v2".
func versionedPageEnv(t *testing.T, titles ...string) (*Env, *bytes.Buffer) {
	t.Helper()
	fetched := make([]atomic.Int32, len(titles))
	var results []string
	for i, title := range titles {
		results = append(results, fmt.Sprintf(
			`{"id":"att%d","title":%q,"extensions":{"fileSize":2},"_links":{"download":"/download/attachments/77/%d"}}`,
			i, title, i))
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/content/77/child/attachment") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"results":[%s],"_links":{}}`, strings.Join(results, ","))
			return
		}
		i, err := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/download/attachments/77/"))
		if err != nil || i < 0 || i >= len(titles) {
			http.NotFound(w, r)
			return
		}
		_, _ = fmt.Fprintf(w, "v%d", fetched[i].Add(1))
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

// With --force gone, fetching an attachment again has to bring the current
// bytes: the folder is antler's own and only this account can write it, so
// the earlier copy is replaced rather than kept and skipped as "exists", and
// no numbered sibling piles up beside it.
func TestReDownloadReplacesTheEarlierCopy(t *testing.T) {
	env, out := versionedPageEnv(t, "spec.yaml")
	if err := runRegistered(t, env, pageAttachmentGetRegistration(), "77"); err != nil {
		t.Fatal(err)
	}
	dir := pageAttachmentDir("77")
	if got, err := os.ReadFile(filepath.Join(dir, "spec.yaml")); err != nil || string(got) != "v1" {
		t.Fatalf("first fetch holds %q, %v", got, err)
	}

	out.Reset()
	if err := runRegistered(t, env, pageAttachmentGetRegistration(), "77", "--json"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(filepath.Join(dir, "spec.yaml")); err != nil || string(got) != "v2" {
		t.Fatalf("a second fetch left %q, %v; want the new bytes", got, err)
	}
	var doc struct {
		Saved []struct {
			Filename, Path string
		} `json:"saved"`
		Skipped []any `json:"skipped"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
	if len(doc.Saved) != 1 || doc.Saved[0].Path != filepath.Join(dir, "spec.yaml") || len(doc.Skipped) != 0 {
		t.Fatalf("second fetch reported saved %+v, skipped %v", doc.Saved, doc.Skipped)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		var names []string
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("the folder holds %v; want only spec.yaml", names)
	}
}

// One page can hold the same filename twice, and the second copy lands on a
// numbered name. A run replaces what the last one fetched, so it must land on
// the SAME number every time: counting the earlier run's files as taken would
// put the second copy on a new name each run and leave the old ones behind.
func TestARepeatedNameLandsOnTheSameNumberEveryRun(t *testing.T) {
	env, _ := versionedPageEnv(t, "image.png", "image.png")
	for run := 1; run <= 2; run++ {
		if err := runRegistered(t, env, pageAttachmentGetRegistration(), "77", "--all"); err != nil {
			t.Fatal(err)
		}
	}
	dir := pageAttachmentDir("77")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, " ") != "image-2.png image.png" {
		t.Fatalf("after two runs the folder holds %v; want image.png and image-2.png", names)
	}
	for _, name := range names {
		if got, _ := os.ReadFile(filepath.Join(dir, name)); string(got) != "v2" {
			t.Errorf("%s holds %q; want the second run's bytes", name, got)
		}
	}
}

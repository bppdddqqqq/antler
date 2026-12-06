package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// exampleProfiles is what examples/profiles/ ships: the starting points a
// stranger imports instead of writing a profile from docs/configuration.md,
// each with the organisation it declares, which is what --for names.
var exampleProfiles = []struct{ file, org string }{
	{"github.json", "github"},
	{"gitlab-com.json", "gitlab"},
	{"atlassian-cloud.json", "atlassian"},
	{"jira-confluence-dc.json", "datacenter"},
}

// exampleHosts are the only hosts an example may name: the public services,
// an Atlassian Cloud site that is plainly a placeholder, and anything under
// example.com, which RFC 2606 reserves. Anything else is either somebody's
// own server -- a company value, which may not leave its profile -- or a
// placeholder a reader might mistake for a real one.
func exampleHost(h string) bool {
	switch h {
	case "api.github.com", "gitlab.com", "your-site.atlassian.net":
		return true
	}
	return strings.HasSuffix(h, ".example.com")
}

// examplePlaceholders is every string value in an example (its description
// aside) that a person has to replace: one naming "your" or under
// example.com.
func examplePlaceholders(v any, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			if k == "description" {
				continue
			}
			examplePlaceholders(e, out)
		}
	case []any:
		for _, e := range x {
			examplePlaceholders(e, out)
		}
	case string:
		if strings.Contains(strings.ToLower(x), "your") || strings.HasSuffix(x, ".example.com") {
			out[x] = true
		}
	}
}

// Roadmap task 3.3: with no profile in the binary, these are how a stranger
// gets in -- so each must install exactly as shipped, placeholders and all,
// and resolve once installed. Offline: import validates and writes, and
// context resolves; neither reaches a host. Every directory antler would
// write to is a temporary one, so the developer's own config is untouched.
func TestEveryExampleProfileImportsAsShippedAndResolves(t *testing.T) {
	dir, err := filepath.Abs(filepath.Join("..", "..", "examples", "profiles"))
	if err != nil {
		t.Fatal(err)
	}
	// Exactly these files: a fifth would ship untested, and a renamed one
	// would leave README and docs/configuration.md pointing at nothing.
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var got, want []string
	for _, p := range paths {
		got = append(got, filepath.Base(p))
	}
	for _, e := range exampleProfiles {
		want = append(want, e.file)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("examples/profiles holds %v, want %v", got, want)
	}
	for _, e := range exampleProfiles {
		t.Run(e.file, func(t *testing.T) {
			installed := profileHome(t)
			t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
			t.Setenv("ANTLER_CACHE", t.TempDir())
			src := filepath.Join(dir, e.file)
			raw, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			d, err := config.ParseProfile(raw, src)
			if err != nil {
				t.Fatal(err)
			}
			// The schema this antler writes about. A newer one is a bump the
			// examples have to take too, or a stranger starts from a
			// document that is already behind the docs they read.
			if d.Schema != config.CurrentSchema || d.Legacy {
				t.Errorf("schema %v (legacy %v), want %q", d.Schema, d.Legacy, config.CurrentSchema)
			}
			if _, ok := d.Organisations[e.org]; !ok || d.Name != e.org {
				t.Errorf("profile %q does not declare organisation %q", d.Name, e.org)
			}
			for name, s := range d.Sources {
				if !exampleHost(s.Host) {
					t.Errorf("source %s names host %q, which is neither a public service nor a placeholder", name, s.Host)
				}
			}
			var doc any
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			placeholders := map[string]bool{}
			examplePlaceholders(doc, placeholders)
			if len(placeholders) == 0 {
				t.Error("no placeholder at all: an example nobody has to edit names somebody's real project")
			}
			for p := range placeholders {
				if !strings.Contains(d.Description, p) {
					t.Errorf("placeholder %q is not explained in the description:\n%s", p, d.Description)
				}
			}

			out, errb, code := runAntler(t, "profile", "import", src)
			if code != 0 || errb != "" {
				t.Fatalf("import: exit %d\n%s%s", code, out, errb)
			}
			if got, err := os.ReadFile(filepath.Join(installed, e.org+".json")); err != nil || string(got) != string(raw) {
				t.Fatalf("installed %q (%v), want the example byte for byte", got, err)
			}
			out, errb, code = runAntler(t, "--for", e.org, "context")
			if code != 0 || !strings.Contains(out, "organisation  "+e.org+"\n") {
				t.Fatalf("the imported example does not resolve: exit %d\n%s%s", code, out, errb)
			}
		})
	}
}

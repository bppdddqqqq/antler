package conformance

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Report is what a match produces. It is a REPORT: an unmatched path is
// printed, never a build failure. See the package comment and D9.
type Report struct {
	Matched   []Site
	Unmatched []Site
	Dynamic   []Site
	Partial   []Site
}

func (r Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d matched, %d unmatched, %d partial, %d dynamic\n",
		len(r.Matched), len(r.Unmatched), len(r.Partial), len(r.Dynamic))
	for _, s := range r.Unmatched {
		fmt.Fprintf(&b, "  unmatched  %s\n", s)
	}
	for _, s := range r.Partial {
		fmt.Fprintf(&b, "  partial    %s\n", s)
	}
	for _, s := range r.Dynamic {
		fmt.Fprintf(&b, "  dynamic    %s\n", s)
	}
	return b.String()
}

type specDoc struct {
	Provenance struct {
		Source  string   `json:"source"`
		Version string   `json:"version"`
		Servers []string `json:"servers"`
		Fetched string   `json:"fetched"`
	} `json:"provenance"`
	Paths map[string][]string `json:"paths"`
}

// param matches an OpenAPI path parameter, {issueIdOrKey} and friends.
var param = regexp.MustCompile(`\{[^}]*\}`)

// normaliseSpecTemplate puts a spec's own template into the shape the
// inventory produces: every parameter becomes {}, and Bitbucket's floating
// `latest` segment becomes the version our adapter actually pins.
//
// That last part is an ASSUMPTION recorded as such, not a ruling the document
// supports: the specification never states which concrete version `latest`
// resolves to, so it cannot be derived. A single read against a live server
// would confirm it. What is NOT an assumption is that no adapter may call
// `latest` itself -- a floating pointer resolves to whatever the server has
// after an upgrade, so the call silently changes contract the moment the
// deployment moves, which is the failure this work exists to make visible.
func normaliseSpecTemplate(t string) string {
	t = param.ReplaceAllString(t, "{}")
	return strings.Replace(t, "/latest/", "/1.0/", 1)
}

// serverPrefix is the part of a spec's server URL that our paths carry but its
// templates do not. Jira and Bitbucket DC serve from {baseurl}/rest and
// template their paths as /api/..., so our /rest/api/... needs the /rest
// stripped before comparison. Confluence DC's server is {baseurl}/confluence,
// a context path the adapter deliberately does not send, so its templates
// already carry the /rest our calls do.
func serverPrefix(servers []string) string {
	for _, s := range servers {
		if strings.HasSuffix(s, "/rest") {
			return "/rest"
		}
	}
	return ""
}

// loadSpecs reads every vendored specification.
//
// A missing or unreadable directory is an ERROR, not an empty result. That is
// the second liveness condition: a report generated against specs that are not
// there grades nothing and says so in green, which is the failure this whole
// package exists to prevent.
func loadSpecs(dir string) (map[string]specDoc, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("conformance: reading spec directory %s: %w", dir, err)
	}
	out := map[string]specDoc{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("conformance: reading %s: %w", e.Name(), err)
		}
		var d specDoc
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, fmt.Errorf("conformance: parsing %s: %w", e.Name(), err)
		}
		if len(d.Paths) == 0 {
			return nil, fmt.Errorf("conformance: %s carries no paths; it cannot grade anything", e.Name())
		}
		out[strings.TrimSuffix(e.Name(), ".json")] = d
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("conformance: no specifications found under %s", dir)
	}
	return out, nil
}

// Match matches each site against every vendored specification.
//
// Against ALL of them rather than against the one contract a source resolves
// to, because a call site has no source: internal/cli builds a Jira path and a
// Bitbucket path in the same package, and the adapters serve two contracts
// each. The question this can answer is "does any contract we vendor document
// this path", which is the honest one for a report.
func Match(sites []Site, specDir string) (Report, error) {
	specs, err := loadSpecs(specDir)
	if err != nil {
		return Report{}, err
	}
	known := map[string]bool{}
	for _, d := range specs {
		prefix := serverPrefix(d.Provenance.Servers)
		for tmpl := range d.Paths {
			known[normaliseSpecTemplate(prefix+tmpl)] = true
		}
	}
	var r Report
	for _, s := range sites {
		switch {
		case s.Dynamic:
			r.Dynamic = append(r.Dynamic, s)
		case s.Partial:
			r.Partial = append(r.Partial, s)
		case known[strings.TrimSuffix(s.Template, "/")]:
			r.Matched = append(r.Matched, s)
		default:
			r.Unmatched = append(r.Unmatched, s)
		}
	}
	sort.Slice(r.Unmatched, func(i, j int) bool { return r.Unmatched[i].Template < r.Unmatched[j].Template })
	return r, nil
}

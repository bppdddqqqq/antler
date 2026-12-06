package config

import (
	"bytes"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// term is one value a scan must not find, and where it came from.
//
// A hit reports where(), never value: a scan's output is pasted into CI logs,
// issues and chat, which are exactly the places a term must not reach. That
// is the roster check's rule (a hit names the roster line, not the login),
// made the rule for every term.
type term struct {
	value string
	from  string         // the source: "repository profile x.json", "term file", "people roster", ...
	kind  string         // what the value is in that source: "host", "line", "name", ...
	n     int            // its number among that source's terms of that kind, from 1
	re    *regexp.Regexp // how it is matched: boundedTerm, or the roster's own rule
}

func (tm term) where() string { return fmt.Sprintf("%s, %s %d", tm.from, tm.kind, tm.n) }

// in reports whether the term occurs in body. lower is body in lower case,
// made once per file: a term absent from it cannot match under any rule here,
// and asking that first keeps a regular expression per term off the common
// case, which is most files.
func (tm term) in(body, lower []byte) bool {
	return bytes.Contains(lower, bytes.ToLower([]byte(tm.value))) && tm.re.Match(body)
}

// boundedTerm is the rule a term is matched by, wherever a scan looks -- Go
// source and goldens (TestNoCompanySpecificValueInGoSource) or the whole
// public tree and its commits (TestThePublicTreeNamesNobody) -- so the two
// cannot drift:
//
//   - Bounded. The characters either side of a match are not letters or
//     digits, so a longer identifier that merely contains a term is a
//     different identifier. A dot, a hyphen, a slash, an @ or an underscore
//     IS a boundary, so a host's subdomain, a key with a suffix, an e-mail's
//     domain and a key the replay recorder joined into a file's name with
//     underscores are all still found. The substring match this replaced
//     could not hold an organisation's own name as a term: a two-letter one
//     fires inside ordinary words.
//   - Escaped. An escape sequence is a boundary too, though it ends in a
//     letter or a digit: a JSON or Go string's \n, \t or \u003d, and a URL's
//     %3D. Recorded responses and goldens are exactly where an organisation's
//     key follows one ("first line\nKEY-12", "jql=project%3DKEY"), and the
//     substring match caught those before this rule replaced it.
//   - Case. An identifier -- a host, a key, a repository, a name -- is the
//     same identifier in any case, so it is matched without case. Prose an
//     organisation wrote -- an always-shown field's label, a profile's
//     description -- is matched as written: the same words in lower case are
//     ordinary English ("acceptance criteria" is a trigger phrase of the tool
//     skill's own).
//   - Length. A derived term is used at any length, because an organisation
//     known by two letters is still that organisation. A hand-written list --
//     a term file, the roster -- refuses an entry under three characters, as
//     the roster always has (parseList): a typo there would fire everywhere.
//     A line that starts with = opts into any length.
//
// A roster entry keeps one refinement of its own, a dot may end a login but
// not precede it (parseRoster), because x.p.sample is not p.sample.
func boundedTerm(value string, prose bool) *regexp.Regexp {
	return boundedBy(value, prose, notAWord)
}

// notAWord is a character that ends an identifier on either side of a term,
// and escape a sequence that does though its last character would not.
const (
	notAWord = `[^A-Za-z0-9]`
	escape   = `\\(?:[abfnrtv]|x[0-9A-Fa-f]{2}|u[0-9A-Fa-f]{4})|%[0-9A-Fa-f]{2}`
)

// boundedBy is boundedTerm with the class of characters allowed before the
// term given, which is all the roster's rule changes. Only the term is
// matched without case: an escape is the bytes it is.
func boundedBy(value string, prose bool, before string) *regexp.Regexp {
	t := regexp.QuoteMeta(value)
	if !prose {
		t = "(?i:" + t + ")"
	}
	return regexp.MustCompile(`(?:^|` + before + `|` + escape + `)` + t + `(?:$|` + notAWord + `)`)
}

// termKinds is the order a profile's terms are numbered in, and which of them
// are prose (matched as written).
var termKinds = []struct {
	name  string
	prose bool
}{
	{"host", false}, {"domain", false}, {"credential key", false},
	{"project key", false}, {"repository", false},
	{"field", true}, {"description", true},
	{"organisation", false}, {"profile", false}, {"source", false},
	{"project", false}, {"root", false},
}

// profileTerms is every value one profile declares that names its
// organisation, labelled from (e.g. "repository profile x.json"): each
// source's host and its domain (suffixTermsFor) and credential key, each
// organisation's project keys, repositories and always-shown fields, and the
// description -- the whole sentence, not its words: "Bitbucket" is a product
// name that belongs in a comment, while the sentence naming the organisation
// is the thing that must not be a Go constant.
//
// Every source and every organisation, not only the default organisation's
// role targets: a profile declaring two organisations, or a source no role
// uses yet, still names them.
//
// names adds what only a scan of the public tree can hold a tree to: the
// profile's, organisations', sources' and projects' own names and the
// projects' roots. TestNoCompanySpecificValueInGoSource leaves them out,
// because the private tree it runs on names its organisations in shared files
// on purpose -- the marketplace's entry for an organisation plugin, that
// plugin's manifest -- which only the public copy drops (dev/path-classes.py).
//
// Values are numbered per kind in sorted order, so "host 2" is the second of
// the profile's hosts as `sort` would list them, the same on every run.
func profileTerms(d *Document, from string, names bool) ([]term, error) {
	byKind := map[string][]string{}
	add := func(kind, v string) {
		if v != "" {
			byKind[kind] = append(byKind[kind], v)
		}
	}
	for _, name := range sortedKeys(d.Sources) {
		src := d.Sources[name]
		for v := range suffixTermsFor(src) {
			if v == src.Host {
				add("host", v)
			} else {
				add("domain", v)
			}
		}
		// Credential keys were the hole: they name the organisation as
		// surely as a hostname does, and nothing derived them.
		add("credential key", src.CredentialKey)
		if names {
			add("source", name)
		}
	}
	for _, name := range sortedKeys(d.Organisations) {
		org := d.Organisations[name]
		if len(org.Defaults) > 0 {
			order, sections, err := decodeOrderedObject(org.Defaults)
			if err != nil {
				return nil, fmt.Errorf("profile %s organisation %s: %w", d.Name, name, err)
			}
			// The settings sections are read off the organisation's own
			// defaults, not a list of the kinds this repository happened to
			// ship: an organisation names a section after its own products.
			eff := builtin().Eff
			for _, k := range order {
				eff.mergeUnder(k, sections[k])
			}
			for _, k := range order {
				add("project key", eff.String(k, "project"))
				for _, r := range eff.Strings(k, "repos") {
					add("repository", r)
				}
			}
		}
		for _, f := range org.AlwaysShowFields {
			add("field", f)
		}
		if names {
			add("organisation", name)
		}
	}
	add("description", d.Description)
	if names {
		add("profile", d.Name)
		for _, name := range sortedKeys(d.Projects) {
			add("project", name)
			for _, r := range d.Projects[name].Roots {
				add("root", r)
			}
		}
	}
	var out []term
	for _, k := range termKinds {
		values := byKind[k.name]
		sort.Slice(values, func(i, j int) bool { return strings.ToLower(values[i]) < strings.ToLower(values[j]) })
		seen := map[string]bool{}
		n := 0
		for _, v := range values {
			key := v
			if !k.prose {
				key = strings.ToLower(v)
			}
			if seen[key] {
				continue
			}
			seen[key] = true
			n++
			out = append(out, term{value: v, from: from, kind: k.name, n: n, re: boundedTerm(v, k.prose)})
		}
	}
	return out, nil
}

// profileLabel is how a scan names a profile it read terms from: its file's
// name, which is how a person finds it again.
func profileLabel(prefix string, d *Document) string {
	if d.Origin == "" {
		return prefix + " " + d.Name
	}
	return prefix + " " + filepath.Base(d.Origin)
}

// distinctTerms drops a term whose value an earlier one already has -- the
// same profile installed and in the checkout, a host a term file repeats --
// so one occurrence is one hit. The first source named keeps it.
func distinctTerms(terms []term) []term {
	seen := map[string]bool{}
	var out []term
	for _, tm := range terms {
		key := strings.ToLower(tm.value)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tm)
	}
	return out
}

// The matching rule is the scanners' whole precision, so each clause of
// boundedTerm's comment is a case here: what it must find, and what it must
// leave alone for the check not to fire on ordinary text and be switched off.
func TestATermIsMatchedByTheBoundedRule(t *testing.T) {
	for _, tc := range []struct {
		name, value string
		prose       bool
		text        string
		want        bool
	}{
		{"a host in a URL", "jira.acme.example", false, "see https://jira.acme.example/browse", true},
		{"a subdomain of a domain", "acme.example", false, "ci.acme.example", true},
		{"an e-mail's domain", "acmecorp", false, "someone@acmecorp.example", true},
		{"a key with a suffix", "acme-jira-pat", false, "acme-jira-pat-2", true},
		{"an identifier in another case", "ACME", false, "the acme board", true},
		{"a two-letter name standing alone", "zq", false, "--for zq", true},
		{"a two-letter name inside a word", "zq", false, "the azqb tool", false},
		{"a longer identifier is another one", "acme", false, "acmesoft", false},
		{"an underscore bounds, as a hyphen does", "acme", false, "acme_widget", true},
		{"prose as written", "Release Train", true, "the Release Train field", true},
		{"prose in another case is English", "Release Train", true, "a release train", false},
		// Recorded server traffic and goldens put an escape between two
		// words where prose has a space: a JSON or Go string's \n, \t or
		// \u003d, and a URL's percent-encoding. The letter or digit an
		// escape ends with is not the start of a longer identifier.
		{"a key after a JSON newline escape", "ZQXP", false, `{"body": "first line\nZQXP-12 is the ticket"}`, true},
		{"a key after a percent-escape", "ZQXP", false, `/rest/api/2/search?jql=project%3DZQXP%20ORDER`, true},
		{"a repository after a JSON tab escape", "zqx-widgets", false, `{"body": "a\tzqx-widgets b"}`, true},
		{"a name after a JSON unicode escape", "zqxacme", false, `{"q": "\u003dzqxacme\u0022"}`, true},
		{"half a percent-escape still joins", "zq", false, `100%azq`, false},
		{"a letter that is no escape still joins", "zqxp", false, `{"k": "nzqxp"}`, false},
		// The replay recorder names a recording after its request, joining
		// the path's segments with underscores, so a key and a repository
		// sit between two underscores in a file's name.
		{"a key between underscores in a recording's name", "ZQXP", false,
			"r/GET_rest_api_1.0_projects_ZQXP_repos_zqx-widgets_pull-requests_limit=50.json", true},
		{"a repository between underscores in a recording's name", "zqx-widgets", false,
			"r/GET_rest_api_1.0_projects_ZQXP_repos_zqx-widgets_pull-requests_limit=50.json", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := boundedTerm(tc.value, tc.prose).MatchString(tc.text); got != tc.want {
				t.Fatalf("boundedTerm(%q, prose=%v) on %q = %v, want %v", tc.value, tc.prose, tc.text, got, tc.want)
			}
		})
	}
}

package cli

import (
	"slices"
	"strconv"
	"strings"

	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// What a bound tracker CLAIMS decides where a bare key goes when a project
// binds more than one organisation (ruling 8). It is a table beside
// pkgclient.KindHasCustomFields for that one's reason: the alternative is
// each command asking "is this Jira" in its own words.
//
// A claim is grammar plus configuration and NEVER a request. A refusal has
// to cost no credential read and no network call -- asking each server
// whether it has a 42 would send a person's key to a host nobody named, which
// is the thing the refusal exists to prevent.

// candidate is one bound organisation whose source for a role claims a typed
// key, and the refs that name it there.
type candidate struct {
	Org     string
	Primary bool
	Source  config.Source
	// Refs are <source>:<local>, minted through internal/ref: one for an
	// issue or a page, one per repository for a pull request id, which a
	// number alone does not place.
	Refs  []string
	Local string // the typed key, normalised for this source
	// lists is whether the organisation's configured repositories (or wiki
	// space) name the path the typed key or its hint flag carries -- what
	// narrowByRepo picks one source by.
	lists bool
}

// kindClaimsIssueKey reports whether a tracker of this kind would read key as
// one of its issues. prefixes narrows a Jira's claim to its own projects' keys
// (issueKeyPrefixes, else its project): without it two bound Jiras would both
// claim, and refuse, every key there is.
func kindClaimsIssueKey(kind, key string, prefixes []string) bool {
	key = strings.TrimSpace(key)
	switch kind {
	case "jira":
		up := strings.ToUpper(key)
		if !jiraKeyRe.MatchString(up) {
			return false
		}
		if len(prefixes) == 0 {
			return true
		}
		project, _, _ := strings.Cut(up, "-")
		return slices.ContainsFunc(prefixes, func(p string) bool { return strings.EqualFold(p, project) })
	case "gitlab", "github":
		_, n := splitHashKey(key)
		return n != ""
	}
	return false
}

// splitHashKey reads a GitHub or GitLab issue key -- N, #N or <path>#N -- into
// its path and number. The number is empty when key is none of those.
func splitHashKey(key string) (path, number string) {
	key = strings.TrimSpace(key)
	path, number, found := strings.Cut(key, "#")
	if !found {
		path, number = "", key
	}
	if strings.Contains(number, "#") || !digitsOnly(number) {
		return "", ""
	}
	return path, number
}

func digitsOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// issueLocal is a claimed issue key as its ref spells it: 42 and #42 are one
// issue on a hash-keyed tracker, and a Jira key is upper-cased the way
// issueRefKey upper-cases it.
func issueLocal(kind, key string) string {
	key = strings.TrimSpace(key)
	switch kind {
	case "jira":
		return strings.ToUpper(key)
	case "gitlab", "github":
		if path, n := splitHashKey(key); n != "" {
			return path + "#" + n
		}
	}
	return key
}

// candidates is every bound organisation whose source for role claims typed,
// primary first, one per source. hint is the values of the role's hint flag
// (--repo, --space). The claim is grammar plus configuration and never a
// request.
func (e *Env) candidates(role config.Role, typed string, flags flagLookup, hint []string) ([]candidate, error) {
	r := e.Cfg.Resolution
	if r == nil {
		return nil, nil
	}
	var out []candidate
	seen := map[string]bool{}
	primarySource, primaryListed := "", false
	for _, org := range r.Bound { // primary first
		be, err := e.bound(org)
		if err != nil {
			return nil, err
		}
		s, ok := be.Cfg.Resolution.Source(role)
		if !ok {
			continue
		}
		// One source is one candidate, under the first organisation in bound
		// order that claims the key there: the same server cannot be
		// ambiguous with itself. The primary's own source is the primary's
		// whether or not the primary claims the key -- a key on that server
		// is the primary's to read even when only another organisation's
		// settings name its project, and refusing it would be the server
		// ambiguous with itself after all.
		//
		// A repository is the exception, on a code host. A bare slug is
		// placed in a project by the organisation reading it, so a --repo
		// only another organisation on the primary's server lists names that
		// organisation's repository: the primary would build its own
		// project's path from the slug and act on a different pull request.
		// That organisation is a candidate then, and its full ref is named.
		shared := org != r.Primary && s.Name == primarySource
		if org == r.Primary {
			primarySource = s.Name
		} else if (shared && (role != config.RoleCode || primaryListed)) || (!shared && seen[s.Name]) {
			continue
		}
		c, ok := be.claim(role, s, typed, flags, hint)
		if !ok || (shared && !c.lists) {
			continue
		}
		if org == r.Primary {
			primaryListed = c.lists
		}
		seen[s.Name] = true
		c.Org, c.Primary, c.Source = org, org == r.Primary, s
		out = append(out, c)
	}
	return narrowByRepo(out), nil
}

// claim is whether this organisation's source for role claims typed, with
// the refs that would name it. It reads the organisation's own effective
// settings, so the routed Env is the one asked.
func (e *Env) claim(role config.Role, s config.Source, typed string, flags flagLookup, hint []string) (candidate, bool) {
	typed = strings.TrimSpace(typed)
	switch role {
	case config.RoleIssues:
		var prefixes []string
		if s.Kind == "jira" {
			prefixes = e.issueKeyPrefixes()
		}
		if !kindClaimsIssueKey(s.Kind, typed, prefixes) {
			return candidate{}, false
		}
		c := candidate{Local: issueLocal(s.Kind, typed)}
		path, n := splitHashKey(typed)
		if path != "" {
			c.lists = slices.Contains(pkgclient.Projects(e.Cfg.Eff, s), path)
		}
		c.Refs = []string{issueRefKey(s, c.Local)}
		// A refusal promises its candidates are runnable, and `#42` on a
		// hash-keyed tracker with several repositories names none of them:
		// its adapter refuses it. So the candidate is one ref per
		// repository, as a pull request id's is.
		if repos := pkgclient.Projects(e.Cfg.Eff, s); s.Kind != "jira" && path == "" && len(repos) > 1 {
			c.Refs = nil
			for _, repo := range repos {
				c.Refs = append(c.Refs, issueRefKey(s, repo+"#"+n))
			}
		}
		return c, true
	case config.RoleCode:
		// Every code host numbers its pull requests, and a number alone does
		// not say in which repository: one ref per repository the hint, else
		// the configuration, gives.
		if !digitsOnly(typed) {
			return candidate{}, false
		}
		id, _ := strconv.ParseInt(typed, 10, 64)
		configured := e.Cfg.Eff.Strings(e.settingSection(config.RoleCode), "repos")
		// With no --repo, the checkout's origin is the hint, exactly as
		// --repo would be: it is how a single-organisation run already
		// places a bare id (bbOneRepo, #202), and it is local git
		// configuration, never a request. Without it every `pr 5` in the
		// primary's own clone was refused once another bound organisation
		// had a code host.
		if len(hint) == 0 {
			if r := repoFromOrigin(e.originURL(), configured); r != "" {
				hint = []string{r}
			}
		}
		repos := hint
		if len(repos) == 0 {
			repos = configured
		}
		c := candidate{Local: typed}
		for _, h := range hint {
			c.lists = c.lists || slices.Contains(configured, h)
		}
		for _, repo := range repos {
			path := repo
			if rr, err := e.codeRepoRefForRepo(flags, repo); err == nil {
				path = rr.String()
			}
			c.Refs = append(c.Refs, prRefKey(s, path, id))
		}
		if len(c.Refs) == 0 {
			c.Refs = []string{prRefKey(s, "<repo>", id)}
		}
		return c, true
	case config.RoleWiki:
		return e.claimPage(s, typed, hint)
	}
	return candidate{}, false
}

// claimPage is the wiki half of claim. A Confluence page id is a number, and
// a GitLab wiki page is a slug that means something only inside the project
// --space names, so GitLab claims nothing without one it lists.
func (e *Env) claimPage(s config.Source, typed string, hint []string) (candidate, bool) {
	space := ""
	if len(hint) > 0 {
		space = hint[0]
	}
	c := candidate{Local: typed}
	switch s.Kind {
	case "confluence":
		if !digitsOnly(typed) {
			return candidate{}, false
		}
		configured := e.Cfg.Eff.String(e.settingSection(config.RoleWiki), "space")
		c.lists = space != "" && strings.EqualFold(space, configured)
		if space == "" {
			space = configured
		}
	case "gitlab":
		if typed == "" || space == "" || !slices.Contains(pkgclient.Projects(e.Cfg.Eff, s), space) {
			return candidate{}, false
		}
		c.lists = true
	default:
		return candidate{}, false
	}
	if space == "" {
		space = "<space>"
	}
	c.Refs = []string{pageRefKey(s, space, typed)}
	return c, true
}

// narrowByRepo is ruling 8's single-lister rule: when the typed key names a
// repository and exactly one candidate's organisation lists it, only that one
// claims. A key copied out of the primary's own repository is then not
// refused as ambiguous for merely having a number another tracker could hold.
func narrowByRepo(cands []candidate) []candidate {
	var listing []candidate
	for _, c := range cands {
		if c.lists {
			listing = append(listing, c)
		}
	}
	if len(listing) == 1 {
		return listing
	}
	return cands
}

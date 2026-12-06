package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

func reviewersRegistration() registration {
	return registration{
		spec: Spec{Name: "reviewers", Flags: bbFlags()},
		help: "list reviewer candidates for a repo, with their config tags and login state",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "list reviewer candidates for a repo, with their config tags and login state", runReviewers)
		},
	}
}

// reviewerTags is the config's reviewers section: login -> tags. A bare string
// is split on commas, so both spellings in a hand-edited config work.
func (e *Env) reviewerTags() map[string][]string {
	out := map[string][]string{}
	for user, raw := range e.Cfg.Eff.Section("reviewers") {
		var tags []string
		switch v := raw.(type) {
		case string:
			tags = strings.Split(v, ",")
		case []any:
			for _, t := range v {
				tags = append(tags, fmt.Sprintf("%v", t))
			}
		}
		var kept []string
		for _, t := range tags {
			if t = strings.TrimSpace(t); t != "" {
				kept = append(kept, t)
			}
		}
		out[user] = kept
	}
	return out
}

// reviewerGroups are the groups configured on the repo, for DISPLAY only --
// which login belongs to which named group. A failure is no groups, not an
// error: the endpoint needs permissions not everyone has, and the command is
// still useful without it.
//
// It asks the adapter's forge.ReviewerGroupReader, the same method pr create
// and pr edit use, rather than parsing the endpoint a second time here (#89).
// A code host with no reviewer groups has nothing to report, which is what
// this answered there before -- through a Bitbucket client that could not
// open. forge.Code.Reviewers still makes the same request for the logins it
// resolves; both ask the same server the same question in one run, so they
// cannot disagree.
//
// The groups keep the server's order. --json prints them in the order they
// came back and the text listing sorts them, so a Go map would be right for
// one and wrong for the other.
type reviewerGroup = forge.ReviewerGroup

func (e *Env) reviewerGroups(ctx context.Context, c forge.Code, project, repo string) []reviewerGroup {
	groups, err := reviewerGroupsOf(ctx, c, forge.ParseRepoRef(project+"/"+repo))
	if err != nil {
		return nil
	}
	return groups
}

// lookupUser is the server's record for a login, or nil. A 404 here is an
// answer, not an error to print. Still used by pr-create's reviewer
// warning (write_pr_create.go) -- runReviewers itself now reads the
// directory through the forge adapter instead, so this is no longer that
// command's own lookup path.
func (e *Env) lookupUser(ctx context.Context, name string) map[string]any {
	c, err := e.bbClient()
	if err != nil {
		return nil
	}
	var u map[string]any
	if _, _, err := c.JSONRaw(ctx, "/rest/api/1.0/users/"+url.PathEscape(name), nil, &u); err != nil {
		return nil
	}
	return u
}

// reviewerStateWord recovers the Python implementation's three-word state (live/dead/
// unknown) from a forge.User the adapter resolved.
//
// forge.User carries only Active, a bool -- enough for the --json contract,
// but not enough on its own to tell "confirmed dead" (found, but active
// false or no mail address) apart from "unknown" (the directory would not
// confirm this login at all, which the Python implementation's own comment says is not
// proof of anything: some accounts the pull-request API accepts are
// invisible to it). Bitbucket's Reviewers reports the second case as a
// forge.User carrying only its Name, everything else at its zero value --
// DisplayName empty is that marker, because a real Bitbucket user record,
// retired or not, always carries one (see the recorded fixture in
// tests/fixtures/replay/reviewers/). GitLab's Reviewers never produces that
// placeholder, so this only ever answers "unknown" for a Bitbucket source.
func reviewerStateWord(u forge.User) string {
	if u.DisplayName == "" {
		return "unknown"
	}
	if !u.Active {
		return "dead"
	}
	return "live"
}

// reviewerJSON is `reviewers`' --json element: forge.User's own fields (name,
// displayName, email, active), plus the two things forge.User does not and
// should not carry -- the three-word state text the Python implementation's own vocabulary
// used, recovered by reviewerStateWord, and this login's locally configured
// tags, which have no server counterpart at all.
type reviewerJSON struct {
	Name        string   `json:"name"`
	DisplayName string   `json:"displayName"`
	Email       string   `json:"email"`
	Active      bool     `json:"active"`
	State       string   `json:"state"`
	Tags        []string `json:"tags"`
}

// reviewersDoc is `reviewers`' --json document.
type reviewersDoc struct {
	Users  []reviewerJSON      `json:"users"`
	Groups map[string][]string `json:"groups"`
}

func runReviewers(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	project := env.bbProject(flags.String("project"))
	repo, err := env.bbOneRepo(flags)
	if err != nil {
		return err
	}
	c, _, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	asJSON, raw := env.jsonMode()
	if raw {
		return env.emitRawReviewers(ctx, c, project, repo)
	}

	tagged := env.reviewerTags()
	groups := env.reviewerGroups(ctx, c, project, repo)

	ref, err := env.codeRepoRefForRepo(flags, repo)
	if err != nil {
		return err
	}
	// One fetch through the adapter feeds both the text view below and
	// --json: the Python implementation's own cmd_reviewers "people" set -- every
	// reviewer-group member PLUS every configured "reviewers" tag,
	// individually resolved against the directory regardless of group
	// membership -- is now built by Adapter.Reviewers instead of two
	// CLI-local functions. Config tags have no server counterpart of their
	// own, so they travel in as extraLogins rather than being resolved here:
	// the adapter gives a tagged login outside every group the SAME
	// per-login lookup a group member gets, so it reads "dead" or "live",
	// never a false "unknown" just because we stopped asking.
	revs, err := c.Reviewers(ctx, ref, sortedKeysOfTags(tagged))
	if err != nil {
		return err
	}
	// Keyed on the login alone, which is safe HERE and nowhere else: every
	// user in this map came from one Reviewers call against one source. A map
	// spanning two sources must key on User.Source as well, because two
	// servers can each have an "p.sample" and they are not the same person --
	// see forge.User, and #45.
	people := map[string]forge.User{}
	for _, u := range revs {
		people[u.Name] = u
	}

	names := make([]string, 0, len(people))
	for n := range people {
		names = append(names, n)
	}
	sort.Strings(names)

	if asJSON {
		users := make([]reviewerJSON, 0, len(names))
		for _, n := range names {
			u := people[n]
			users = append(users, reviewerJSON{
				Name: n, DisplayName: u.DisplayName, Email: u.Email,
				Active: u.Active, State: reviewerStateWord(u), Tags: tagsOrEmpty(tagged[n]),
			})
		}
		groupsOut := map[string][]string{}
		for _, g := range groups {
			groupsOut[g.Name] = tagsOrEmpty(g.Members)
		}
		_, err := render.Emit(env.Stdout, reviewersDoc{Users: users, Groups: groupsOut}, true)
		return err
	}

	out, p := env.Stdout, env.painter()
	fmt.Fprintf(out, "\n%d reviewer candidate(s) in %s/%s\n\n", len(people), project, repo)
	for _, n := range names {
		u := people[n]
		st := reviewerStateWord(u)
		fmt.Fprintf(out, "  %-22s %-8s %-28s %s\n",
			n, p.Paint(st, stateColour[st]),
			render.Trunc(person(u.DisplayName), 28),
			p.Paint(strings.Join(tagged[n], ","), "cyan"))
	}
	if len(groups) > 0 {
		fmt.Fprintf(out, "\nreviewer groups on the repo:\n")
		byName := make([]reviewerGroup, len(groups))
		copy(byName, groups)
		sort.Slice(byName, func(i, j int) bool { return byName[i].Name < byName[j].Name })
		for _, g := range byName {
			members := strings.Join(g.Members, ", ")
			if members == "" {
				members = "(empty)"
			}
			fmt.Fprintf(out, "  %-22s %s\n", g.Name, members)
		}
	}
	allTags := map[string]bool{}
	for _, tags := range tagged {
		for _, t := range tags {
			allTags[strings.ToLower(t)] = true
		}
	}
	where := render.Tilde(config.Path())
	if len(allTags) > 0 {
		sortedTags := make([]string, 0, len(allTags))
		for t := range allTags {
			sortedTags = append(sortedTags, t)
		}
		sort.Strings(sortedTags)
		note := "all=everyone tagged, until something carries it"
		if allTags["all"] {
			n := 0
			for _, tags := range tagged {
				for _, t := range tags {
					if strings.EqualFold(t, "all") {
						n++
						break
					}
				}
			}
			note = fmt.Sprintf("all=%d", n)
		}
		fmt.Fprintf(out, "\n  tags: %s  (%s)\n", strings.Join(sortedTags, ", "), note)
		fmt.Fprintf(out, "  use:  --reviewer-tag fe,qa [--reviewer <login>];  tagged in %s\n", where)
	} else {
		fmt.Fprintf(out, "\n  no tags yet. In %s:  \"reviewers\": {\"jan.novak\": [\"tl\", \"all\"]}\n", where)
	}
	return nil
}

// emitRawReviewers is `reviewers`' --json-raw escape hatch.
//
// For every other migrated command, --json-raw is a passthrough of one
// server response, because that happens to be exactly what the Python implementation's own
// --json/--json-raw already dumped. This command never worked that way:
// cmd_reviewers was always multi-call (a reviewer-groups fetch plus one
// directory lookup per candidate login), and what the Python implementation prints under
// --json or --json-raw -- it treats the two identically -- is the document
// it HAND-MERGES from those calls, never a single response's bytes.
// --json-raw's promise is that OLD OUTPUT, not any one response, so this
// reassembles it: the same two calls in the same order the Python implementation's
// cmd_reviewers used -- the groups through the adapter's ReviewerGroupReader,
// which parses the endpoint exactly as the pre-forge code did, and each login
// through env.lookupUser, around it -- serialised in the same key order. render.EmitRaw is used for its pretty-printer, which -- unlike
// json.Marshal on a Go map -- preserves the order these bytes were built in
// rather than sorting keys alphabetically; see reviewerGroups' own doc
// comment on why groups have to keep server order.
func (e *Env) emitRawReviewers(ctx context.Context, c forge.Code, project, repo string) error {
	tagged := e.reviewerTags()
	groups := e.reviewerGroups(ctx, c, project, repo)

	// The Python implementation: for n in list(tagged) + [group members]: people[n] = _user(n)
	people := map[string]map[string]any{}
	add := func(n string) {
		if n == "" {
			return
		}
		if _, seen := people[n]; seen {
			return
		}
		people[n] = e.lookupUser(ctx, n)
	}
	for _, n := range sortedKeysOfTags(tagged) {
		add(n)
	}
	for _, g := range groups {
		for _, m := range g.Members {
			add(m)
		}
	}

	names := make([]string, 0, len(people))
	for n := range people {
		names = append(names, n)
	}
	sort.Strings(names)

	var b strings.Builder
	b.WriteString(`{"users":[`)
	for i, n := range names {
		if i > 0 {
			b.WriteString(",")
		}
		u := people[n]
		entry := []struct {
			k string
			v any
		}{
			{"name", n},
			{"displayName", orNil(u, "displayName")},
			{"emailAddress", orNil(u, "emailAddress")},
			{"state", bitbucket.UserState(u)},
			{"tags", tagsOrEmpty(tagged[n])},
		}
		b.WriteString("{")
		for j, fld := range entry {
			if j > 0 {
				b.WriteString(",")
			}
			k, _ := json.Marshal(fld.k)
			v, _ := json.Marshal(fld.v)
			b.Write(k)
			b.WriteString(":")
			b.Write(v)
		}
		b.WriteString("}")
	}
	b.WriteString(`],"groups":{`)
	for i, g := range groups {
		if i > 0 {
			b.WriteString(",")
		}
		k, _ := json.Marshal(g.Name)
		v, _ := json.Marshal(g.Members)
		b.Write(k)
		b.WriteString(":")
		b.Write(v)
	}
	b.WriteString("}}")
	_, err := render.EmitRaw(e.Stdout, []byte(b.String()), true)
	return err
}

// orNil reads a raw user record's field, or nil for a record that is itself
// nil (a login the directory would not resolve at all) -- distinct from an
// empty string, which json.Marshal renders as `""` rather than `null`,
// matching the Python implementation's own `(people[n] or {}).get("displayName")`.
func orNil(m map[string]any, key string) any {
	if m == nil {
		return nil
	}
	v, ok := m[key]
	if !ok {
		return nil
	}
	return v
}

func sortedKeysOfTags(m map[string][]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func tagsOrEmpty(t []string) []string {
	if t == nil {
		return []string{}
	}
	return t
}

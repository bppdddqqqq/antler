package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// bbFlags are the two every code-host command inherits, in argparse's order.
// --project is the namespace a bare --repo is joined to (codeRepoRefForRepo),
// which each host spells its own way: the help named Bitbucket alone, on
// commands GitHub and GitLab answer too.
func bbFlags() []Flag {
	return []Flag{
		{Long: "--project", Kind: String, Scopes: true, Help: "the project: a Bitbucket project key, a GitHub owner or a GitLab group (default: from config)"},
		{Long: "--repo", Kind: StringSlice, Scopes: true, Help: "repo slug; repeatable. Default: remembered repos from config"},
	}
}

func (e *Env) bbClient() (*transport.Client, error) {
	c, _, err := e.client(config.RoleCode)
	return c, err
}

func (e *Env) bbHost() string { return e.host(config.RoleCode) }

// codeRepoRef is bbOneRepo, as a forge.RepoRef.
//
// Bitbucket's project and repo are two config values and GitLab's is one
// path, so the ref is assembled here: --project joined to --repo for a
// two-level forge, and the repo string alone where it already carries its
// namespace.
func (e *Env) codeRepoRef(flags flagLookup) (forge.RepoRef, error) {
	repo, err := e.bbOneRepo(flags)
	if err != nil {
		return forge.RepoRef{}, err
	}
	return e.codeRepoRefForRepo(flags, repo)
}

// codeRepoRefForRepo is codeRepoRef's assembly step applied to one already
// resolved repo, for `prs`' loop over bbRepos rather than bbOneRepo -- a
// multi-repo command has no single repo to hand codeRepoRef.
func (e *Env) codeRepoRefForRepo(flags flagLookup, repo string) (forge.RepoRef, error) {
	if strings.Contains(repo, "/") {
		return forge.ParseRepoRef(repo), nil
	}
	project := e.bbProject(flags.String("project"))
	if project == "" {
		return forge.RepoRef{}, fmt.Errorf("repo %q needs a project; set one in %s or pass --project", repo, config.Path())
	}
	return forge.ParseRepoRef(project + "/" + repo), nil
}

func (e *Env) bbProject(flag string) string {
	if flag != "" {
		return flag
	}
	return e.Cfg.Eff.String(e.settingSection(config.RoleCode), "project")
}

// repoForms is how each code host spells a repository, as setup's
// --repo takes it.
var repoForms = map[string]string{"github": "owner/name", "gitlab": "group/project", "bitbucket": "PROJECT/slug"}

// addRepoStep is the command that gives role's source a repository, for an
// error that found none (I2): `antler setup edit` for a workspace setup can
// read back and write, and otherwise the `antler config set` antler tui names,
// which reaches any organisation. It used to say to edit config.json.
func (e *Env) addRepoStep(role config.Role) string {
	s, err := e.source(role)
	if err != nil {
		return ""
	}
	if name := e.editableWorkspace(s.Name); name != "" && repoForms[s.Kind] != "" {
		return fmt.Sprintf("antler setup edit %s --repo %s", name, repoForms[s.Kind])
	}
	return e.configSetReposCommand(s.Kind)
}

// editableWorkspace is the workspace declaring source when it is one `setup
// edit` can change -- in the person's own profile directory, and read back
// without loss (D8) -- and "" otherwise.
func (e *Env) editableWorkspace(source string) string {
	name := e.workspaceOf(source)
	if name == "" || checkProfileName(name) != nil {
		return ""
	}
	path := filepath.Join(config.UserProfileDir(), name+".json")
	if filepath.Clean(e.Cfg.Catalog.Origin("source", source)) != filepath.Clean(path) {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	if _, err := setup.Editable(raw); err != nil {
		return ""
	}
	return name
}

// noReposErr is bbRepos' and bbOneRepo's refusal: the step that configures a
// repository, and the flag that names one for this run.
func (e *Env) noReposErr() error {
	if step := e.addRepoStep(config.RoleCode); step != "" {
		return fmt.Errorf("no repos configured, and --repo was not passed.\n  add one with:  %s", step)
	}
	return errors.New("no repos configured, and --repo was not passed")
}

// bbRepos is the repo list a multi-repo command acts on.
func (e *Env) bbRepos(flags flagLookup) ([]string, error) {
	if err := e.requireImplemented(config.RoleCode); err != nil {
		return nil, err
	}
	if r := flags.Strings("repo"); len(r) > 0 {
		return r, nil
	}
	repos := e.Cfg.Eff.Strings(e.settingSection(config.RoleCode), "repos")
	if len(repos) == 0 {
		return nil, e.noReposErr()
	}
	return repos, nil
}

// bbOneRepo is for the commands that act on exactly one.
func (e *Env) bbOneRepo(flags flagLookup) (string, error) {
	if err := e.requireImplemented(config.RoleCode); err != nil {
		return "", err
	}
	if r := flags.Strings("repo"); len(r) > 0 {
		if len(r) > 1 {
			return "", fmt.Errorf("this command acts on one repo; --repo was given %d times", len(r))
		}
		return r[0], nil
	}
	repos := e.Cfg.Eff.Strings(e.settingSection(config.RoleCode), "repos")
	if len(repos) == 0 {
		return "", e.noReposErr()
	}
	// The checkout this runs in names its repository in `origin`, and that
	// beats the list's order (#202). Falling back to the first entry
	// regardless answered `pr 133` with the first repo's PR 133 from a
	// second repo's checkout, with no error -- and `pr create` refused a
	// pushed branch as "not on the server" for the same reason. The pick is
	// said on stderr whenever it is not the entry a reader would assume.
	if len(repos) > 1 {
		if r := repoFromOrigin(e.originURL(), repos); r != "" {
			if r != repos[0] {
				fmt.Fprintf(e.Stderr, "repo: %s (this checkout's origin; --repo to choose another)\n", r)
			}
			return r, nil
		}
	}
	return repos[0], nil
}

// originURL is the working directory's `origin` remote, or "" outside a git
// checkout or without one.
func (e *Env) originURL() string {
	if e.checkoutOrigin != nil {
		return e.checkoutOrigin()
	}
	out, err := exec.Command("git", "remote", "get-url", "origin").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// repoFromOrigin is the configured repo a remote URL points at, or "". A repo
// matches when the URL's path is it, or ends in it at a path boundary --
// Bitbucket lists bare slugs (`web` for `.../PROJ/web.git`), GitHub and GitLab
// full paths. Case is ignored, as both hosts ignore it. The longest match
// wins, so `group/web` beats `web` when both are configured.
func repoFromOrigin(origin string, repos []string) string {
	path := strings.ToLower(remotePath(origin))
	if path == "" {
		return ""
	}
	best := ""
	for _, r := range repos {
		lr := strings.ToLower(strings.Trim(r, "/"))
		if lr == "" || len(r) <= len(best) {
			continue
		}
		if path == lr || strings.HasSuffix(path, "/"+lr) {
			best = r
		}
	}
	return best
}

// remotePath is the repository path of a git remote URL with the scheme,
// credentials, host, port and `.git` taken off: `git@host:a/b.git`,
// `ssh://git@host:7999/a/b.git` and `https://host/scm/a/b.git` all give the
// path after the host.
func remotePath(u string) string {
	u = strings.TrimSpace(u)
	if i := strings.Index(u, "://"); i >= 0 {
		u = u[i+3:]
		if j := strings.IndexByte(u, '/'); j >= 0 {
			u = u[j+1:]
		} else {
			return ""
		}
	} else if i := strings.IndexByte(u, ':'); i >= 0 && !strings.Contains(u[:i], "/") {
		u = u[i+1:] // scp-like: [user@]host:path
	}
	u = strings.TrimSuffix(strings.Trim(u, "/"), ".git")
	return strings.Trim(u, "/")
}

var prColour = map[string]string{"OPEN": "green", "MERGED": "magenta", "DECLINED": "red", "DRAFT": "dim"}

func prStateText(p render.Painter, s string) string {
	colour, ok := prColour[strings.TrimSpace(s)]
	if !ok {
		colour = "cyan"
	}
	return p.Paint(s, colour)
}

// ---------- repos ----------

func reposRegistration() registration {
	return registration{
		spec: Spec{
			Name:  "repos",
			Flags: append(bbFlags(), Flag{Long: "--limit", Short: "-n", Kind: Int, DefInt: 100, Help: "at most N repositories"}),
		},
		help: "list the repositories in the code host's project, group or owner",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "list the repositories in the code host's project, group or owner", runRepos)
		},
	}
}

func runRepos(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	project := env.bbProject(flags.String("project"))
	c, _, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	asJSON, raw := env.jsonMode()
	if raw {
		return env.emitRawRepos(ctx, project, flags.Int("limit"))
	}

	// One fetch through the adapter feeds both the text view below and
	// --json: forge.Repo carries the name and the slug the text view needs,
	// matching pr/prs' single-fetch shape.
	repos, err := c.Repos(ctx, project, flags.Int("limit"))
	if err != nil {
		return err
	}

	if asJSON {
		out := make([]repoJSON, 0, len(repos))
		for _, r := range repos {
			out = append(out, repoJSON{Repo: r.Ref.String(), Name: r.Name, Slug: r.Slug})
		}
		_, err := render.Emit(env.Stdout, out, true)
		return err
	}

	remembered := map[string]bool{}
	for _, r := range env.Cfg.Eff.Strings("bitbucket", "repos") {
		remembered[r] = true
	}
	fmt.Fprintf(env.Stdout, "\n%d repo(s) in %s\n\n", len(repos), project)
	for _, r := range repos {
		mark := "  "
		if remembered[r.Slug] {
			mark = " *"
		}
		fmt.Fprintf(env.Stdout, "  %s%-40s %s\n", mark, r.Slug, r.Name)
	}
	fmt.Fprintf(env.Stdout, "\n  * = remembered in %s\n", config.Path())
	return nil
}

// repoJSON is `repos`' --json element: forge.Repo plus its ref string.
// forge.Repo excludes Ref from its own JSON (RepoRef is opaque and, per rail
// 3, carries no MarshalJSON of its own), so this CLI-local wrapper is what
// puts the identity back for an agent reading --json, the same way prJSON
// wraps forge.PullRequest with the merge check that is not one of its own
// fields either.
type repoJSON struct {
	Repo string `json:"repo"`
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// emitRawRepos is `repos`' --json-raw escape hatch: the exact fetch this
// command has always made, going AROUND the forge adapter rather than
// through it, so the bytes handed back are the server's own. This is
// the Python implementation's cmd_repos request, unchanged: limit only.
func (e *Env) emitRawRepos(ctx context.Context, project string, limit int) error {
	bbc, err := e.bbClient()
	if err != nil {
		return err
	}
	body, _, err := bbc.JSONRaw(ctx,
		"/rest/api/1.0/projects/"+project+"/repos",
		urlValues("limit", fmt.Sprint(limit)), nil)
	if err != nil {
		return err
	}
	_, err = render.EmitRaw(e.Stdout, body, true)
	return err
}

// ---------- users ----------

func usersRegistration() registration {
	return registration{
		spec: Spec{
			Name:  "users",
			Args:  []Arg{{Name: "query", Help: "name, login or mail fragment"}},
			Flags: []Flag{{Long: "--limit", Short: "-n", Kind: Int, DefInt: 25, Help: "at most N users"}},
		},
		help: "search the Bitbucket directory for a login",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "search the Bitbucket directory for a login", runUsers)
		},
	}
}

// userSearch swallows a failure into an empty list, as the Python side does: a
// directory that will not answer is a search with no matches, not a crash.
func (e *Env) userSearch(ctx context.Context, query string, limit int) (rawList, error) {
	c, err := e.bbClient()
	if err != nil {
		return rawList{}, err
	}
	raw, _, err := c.JSONRaw(ctx, "/rest/api/1.0/users",
		urlValues("filter", query, "limit", fmt.Sprint(limit)), nil)
	if err != nil {
		return rawList{}, nil
	}
	values, err := rawField(raw, "values")
	if err != nil {
		return rawList{}, err
	}
	all, err := decodeRawList(values)
	if err != nil {
		return rawList{}, err
	}
	var keep []int
	for i := range all.Parsed {
		if str(all.at(i)["name"]) != "" {
			keep = append(keep, i)
		}
	}
	return all.keep(keep), nil
}

var stateColour = map[string]string{"live": "green", "dead": "red", "unknown": "yellow"}

func runUsers(env *Env, spec Spec, flags flagLookup, args []string) error {
	query := args[0]
	users, err := env.userSearch(context.Background(), query, flags.Int("limit"))
	if err != nil {
		return err
	}
	if env.Opts.JSON {
		body := append(append([]byte(`{"values":`), users.marshal()...), '}')
		handled, err := render.EmitRaw(env.Stdout, body, true)
		if handled {
			return err
		}
	}
	p := env.painter()
	fmt.Fprintf(env.Stdout, "\n%d match(es) for %s\n\n", users.Len(), pyRepr(query))
	for i := range users.Parsed {
		u := users.at(i)
		st := bitbucket.UserState(u)
		mail := str(u["emailAddress"])
		if mail == "" {
			mail = "-"
		}
		fmt.Fprintf(env.Stdout, "  %-22s %-8s %-30s %s\n",
			str(u["name"]), p.Paint(st, stateColour[st]),
			render.Trunc(person(str(u["displayName"])), 30), mail)
	}
	return nil
}

// ---------- prs ----------

func prsRegistration() registration {
	return registration{
		spec: Spec{
			Name:    "list",
			FansOut: true,
			Reads:   []config.Role{config.RoleCode},
			Flags: append(bbFlags(),
				Flag{Long: "--limit", Short: "-n", Kind: Int, DefInt: 15, Help: "at most N pull requests per repository"},
				Flag{Long: "--state", Kind: String, DefStr: "open",
					Help: "open | draft | draft+open | merged | declined | closed | all; open excludes drafts"},
				Flag{Long: "--mine", Kind: Bool, Help: "only PRs I authored"},
				// The help says the filter is refused today, because antler mcp
				// hands this text to an agent as the parameter's description,
				// and "only PRs I am a reviewer on" promises a filter no host
				// has yet (#157). Reword it when #150 lands.
				Flag{Long: "--reviewer", Kind: String, Scopes: true, Help: "only PRs this login is a reviewer on; Bitbucket and GitLab, refused by name elsewhere"},
				Flag{Long: "--reviewing", Kind: Bool, Help: "only PRs I am a reviewer on; Bitbucket and GitLab, refused by name elsewhere"},
			),
		},
		help:  "list pull requests across the remembered repos",
		group: "pr",
		// The retired flat name is kept literal, not derived from the group
		// and the verb -- "prs" is not "pr" plus "list", so there is nothing
		// to derive it from. Renaming the verb would leave this line correct
		// and untouched.
		retired: []string{"prs"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "list pull requests across the remembered repos", runPRs)
		},
	}
}

func (e *Env) fetchPRs(ctx context.Context, project, repo, apiState string, limit int, author, reviewer string) (rawList, error) {
	c, err := e.bbClient()
	if err != nil {
		return rawList{}, err
	}
	q := urlValues("state", apiState, "limit", fmt.Sprint(limit), "order", "NEWEST")
	bitbucket.AddUserPairs(q, author, reviewer)
	raw, _, err := c.JSONRaw(ctx, bitbucket.Base(project, repo)+"/pull-requests", q, nil)
	if err != nil {
		return rawList{}, err
	}
	values, err := rawField(raw, "values")
	if err != nil {
		return rawList{}, err
	}
	return decodeRawList(values)
}

// emitRawPRs is `prs`' --json-raw escape hatch: the exact fetch this command
// has always made -- per repo, with the two-fetch merge for the closed
// pseudo-state -- going AROUND the forge adapter rather than through it, so
// the bytes handed back are the server's own rather than the normalised
// model. This is the only place a forge's own schema still reaches the user,
// and it is opt-in -- --json now means the model, everywhere else.
func (e *Env) emitRawPRs(ctx context.Context, flags flagLookup) error {
	reviewer, reviewing := flags.String("reviewer"), flags.Bool("reviewing")
	// Two flags naming two different people, checked first -- before any
	// identity lookup (the bbUsername below). See runPRs' identical check for
	// why a syntactic refusal must not wait behind a network round trip, one
	// layer up, against a shared server. Kept here too, not only in the
	// caller: this function is reached through exactly one path today, but
	// it should not depend on staying that way to keep its own invariant.
	if reviewer != "" && reviewing {
		return &forge.ConflictingReviewerFiltersError{Reviewer: reviewer}
	}
	repos, err := e.bbRepos(flags)
	if err != nil {
		return err
	}
	key := strings.ToLower(flags.String("state"))
	st, ok := bitbucket.LookupState(key)
	if !ok {
		return fmt.Errorf("unknown --state %s. Try: %s",
			pyRepr(flags.String("state")), strings.Join(bitbucket.StateNames(), ", "))
	}
	// --mine resolves "me" here, and only here, because this path goes around
	// the adapter by design: it makes the Bitbucket request this command has
	// always made and hands back the server's own bytes. So it asks the way
	// it always has -- the X-AUSERNAME header, through the Bitbucket client --
	// rather than through the adapter's Me(), and that is also what keeps a
	// non-Bitbucket source refused BEFORE any request: bbClient refuses one by
	// name, where the adapter's Me() would first spend a request asking a
	// GitLab or GitHub host who the caller is, only for the listing below to
	// refuse anyway. runPRs no longer resolves it at all, so this is the one
	// lookup a --json-raw listing makes, not the second.
	//
	// --reviewing resolves the same login the same way, and a --mine
	// --reviewing asks once rather than twice. The reviewer pair is the one
	// the adapter sends (bitbucket.AddUserPairs), so --json-raw answers the
	// same filtered listing the command does, in the server's own bytes. It
	// used to refuse every reviewer filter here in Bitbucket's name, which
	// became wrong the moment the adapter could answer one (#147).
	author, reviewerLogin := "", reviewer
	if flags.Bool("mine") || reviewing {
		c, err := e.bbClient()
		if err != nil {
			return err
		}
		me, err := bbUsername(ctx, c)
		if err != nil {
			return err
		}
		if flags.Bool("mine") {
			author = me
		}
		if reviewing {
			reviewerLogin = me
		}
	}
	project := e.bbProject(flags.String("project"))
	limit := flags.Int("limit")

	collected := map[string]rawList{}
	for _, repo := range repos {
		var vals rawList
		if st.API == bitbucket.Closed {
			merged, err := e.fetchPRs(ctx, project, repo, "MERGED", limit, author, reviewerLogin)
			if err != nil {
				return err
			}
			declined, err := e.fetchPRs(ctx, project, repo, "DECLINED", limit, author, reviewerLogin)
			if err != nil {
				return err
			}
			vals = merged.concat(declined)
			order := make([]int, vals.Len())
			for i := range order {
				order[i] = i
			}
			sort.SliceStable(order, func(i, j int) bool {
				return num(vals.at(order[i])["updatedDate"]) > num(vals.at(order[j])["updatedDate"])
			})
			if len(order) > limit {
				order = order[:limit]
			}
			vals = vals.keep(order)
		} else if vals, err = e.fetchPRs(ctx, project, repo, st.API, limit, author, reviewerLogin); err != nil {
			return err
		}
		if st.Draft != nil {
			var kept []int
			for i := range vals.Parsed {
				d, _ := vals.at(i)["draft"].(bool)
				if d == *st.Draft {
					kept = append(kept, i)
				}
			}
			vals = vals.keep(kept)
		}
		collected[repo] = vals
	}

	body, err := marshalRepoMap(repos, collected)
	if err != nil {
		return err
	}
	_, err = render.EmitRaw(e.Stdout, body, true)
	return err
}

func runPRs(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()

	// Two flags naming two different people. Checked here, at the very top --
	// before --mine's identity lookup below and before the --json-raw
	// dispatch -- because a syntactic refusal that needs nothing but the
	// flags themselves must not wait behind a network round trip already
	// spent reaching an authenticated endpoint. That is the same principle
	// the adapters' own tests assert about a refusal arriving "before any
	// request", one layer up, against a shared server.
	//
	// Refused here rather than through Spec.Mutex, whose refusal is a generic
	// usage error: this one is typed rather than a bare message, so a caller
	// can tell it apart from every other refusal with errors.As -- the same
	// family FileNotInDiffError and LineNotAnchorableError already belong to.
	// (Spec.Mutex could not have held --reviewer at all until #132; it can
	// now, and this stays a typed error by choice.)
	reviewer, reviewing := flags.String("reviewer"), flags.Bool("reviewing")
	if reviewer != "" && reviewing {
		return &forge.ConflictingReviewerFiltersError{Reviewer: reviewer}
	}

	project := env.bbProject(flags.String("project"))
	repos, err := env.bbRepos(flags)
	if err != nil {
		return err
	}
	key := strings.ToLower(flags.String("state"))
	if _, ok := bitbucket.LookupState(key); !ok {
		return fmt.Errorf("unknown --state %s. Try: %s",
			pyRepr(flags.String("state")), strings.Join(bitbucket.StateNames(), ", "))
	}
	// --mine is NOT resolved here. "Whoever this credential is" is the
	// adapter's question, answered in its own server's terms or refused by
	// name, which is forge.PRFilter.AuthorMine's whole contract. This used to
	// ask Bitbucket's X-AUSERNAME header before any adapter was chosen, which
	// is why --mine could not run on any other host (#131).
	c, _, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	// A reviewer filter this host has not declared is refused HERE, before
	// the --json-raw dispatch and before emitRawPRs' own --mine lookup
	// (#157). Both used to come first, so --json-raw --mine --reviewing spent
	// an authenticated request on a listing that was always going to refuse,
	// and --json-raw answered in emitRawPRs' Bitbucket words on every host.
	// The refusal is the adapter's own: an adapter that has not declared the
	// feature refuses it before issuing any request, which
	// TestEveryCodeAdapterDecidesAboutTheReviewerFilter holds every contract
	// to, so asking it costs nothing.
	if want := (forge.PRFilter{Reviewer: reviewer, ReviewerMine: reviewing}); want.WantsReviewer() && len(repos) > 0 {
		feature := forge.FeatureReviewerMine
		if reviewer != "" {
			feature = forge.FeatureReviewerByLogin
		}
		if !c.Capabilities().Can(feature) {
			ref, err := env.codeRepoRefForRepo(flags, repos[0])
			if err != nil {
				return err
			}
			if _, err := c.PRs(ctx, ref, want); err != nil {
				return err
			}
		}
	}
	asJSON, raw := env.jsonMode()
	if raw {
		return env.emitRawPRs(ctx, flags)
	}
	limit := flags.Int("limit")

	collected := map[string][]forge.PullRequest{}
	// Whether ANY repo's listing stopped at the limit. Accumulated rather
	// than read once after the loop, because ListTruncated reports the last
	// call and a multi-repo listing makes several.
	bounded := false
	for _, repo := range repos {
		ref, err := env.codeRepoRefForRepo(flags, repo)
		if err != nil {
			return err
		}
		prs, err := c.PRs(ctx, ref, forge.PRFilter{
			State: key, AuthorMine: flags.Bool("mine"),
			Reviewer: reviewer, ReviewerMine: reviewing,
			Limit: limit,
		})
		if lt, ok := c.(forge.ListTruncation); ok && lt.ListTruncated() {
			bounded = true
		}
		if err != nil {
			return err
		}
		collected[repo] = prs
	}

	if asJSON && bounded {
		// The per-repo map has no room for it, so it goes to stderr, where a
		// person sees it and the MCP tool passes it on beside the JSON.
		fmt.Fprintf(env.Stderr, "antler: stopped at -n %d in at least one repo, so there may be more; raise -n to widen it.\n", limit)
	}
	if asJSON {
		// antler prs is inherently multi-repo, and a flat list cannot say "this
		// repo had none" as opposed to "this repo was not asked" -- nor,
		// since the model carries no per-PR repo field, which repo a pull
		// request came from at all (pr.URL is not a reliable way back:
		// Adapter.prURL returns "" for any ref that is not exactly
		// project/repo). So this keeps the Python implementation's per-repo map shape, with
		// normalised forge.PullRequest values in place of its raw ones.
		if handled, err := render.Emit(env.Stdout, prsByRepo{repos: repos, collected: collected}, true); handled {
			return err
		}
	}

	out, p := env.Stdout, env.painter()
	total := 0
	for _, repo := range repos {
		total += len(collected[repo])
	}
	// Every filter that narrowed the listing is named, so a narrowed count
	// never reads as the whole repository's.
	var narrowed []string
	if flags.Bool("mine") {
		narrowed = append(narrowed, "authored by me")
	}
	switch {
	case reviewing:
		narrowed = append(narrowed, "where I am a reviewer")
	case reviewer != "":
		narrowed = append(narrowed, "where "+render.Line(reviewer)+" is a reviewer")
	}
	scope := ""
	if len(narrowed) > 0 {
		scope = " " + strings.Join(narrowed, ", ")
	}
	fmt.Fprintf(out, "\n%d %s PR(s)%s across %d repo(s)%s\n", total, key, scope, len(repos), codeScope(project))
	if bounded {
		// The count above is of what -n FETCHED, filtered. A state filter
		// that runs client-side can therefore show none while matches sit
		// past the window, and saying nothing makes that read as "there are
		// none" -- the wrong answer this note exists to prevent.
		fmt.Fprintf(out, "  (stopped at -n %d, so there may be more; --state filters what was fetched. Raise -n to widen it.)\n", limit)
	}

	// One pass over every repo's PRs, so the state file is read once for the
	// whole listing rather than once per repo.
	var rows []state.Row
	// A badge is only as good as the key it looks up, so the listing mints the
	// same ref the read does -- which is the whole reason both go through
	// prRefKey. An unresolvable source means no badges rather than badges
	// against keys nothing will ever write.
	src, srcErr := env.codeSource()
	if srcErr == nil {
		for _, repo := range repos {
			for _, pr := range collected[repo] {
				rows = append(rows, state.Row{
					Key:     prRefKey(src, repoLabel(project, repo), pr.ID),
					Updated: prUpdatedMillis(pr.Updated),
				})
			}
		}
	}
	badges := state.Badges(env.loadState(state.Path()), rows)

	i := 0
	for _, repo := range repos {
		vals := collected[repo]
		fmt.Fprintf(out, "\n  %s - %d PR(s)\n", repoLabel(project, repo), len(vals))
		if len(vals) == 0 {
			fmt.Fprintln(out, "    (none)")
			continue
		}
		for _, pr := range vals {
			prLine(out, p, pr, badges[i], env.prKeyCell(src, repoLabel(project, repo), pr.ID))
			fmt.Fprintf(out, "        %s\n", pr.URL)
			i++
		}
	}
	if total > 0 {
		fmt.Fprintln(out, badgeLegend(p, badges))
		fmt.Fprintln(out, "  read one with:  antler pr <id>")
	}
	return nil
}

// prLine is one pull request's three lines. id is its identifier column,
// trailing gap included, as prKeyCell spells it.
func prLine(out interface{ Write([]byte) (int, error) }, p render.Painter, pr forge.PullRequest, badge state.Badge, id string) {
	who := person(pr.Author.DisplayName)
	stateName := strings.ToUpper(pr.State)
	if pr.Draft {
		stateName = "DRAFT"
	}
	fmt.Fprintf(out, "  %s%s[%s] %s\n",
		badge, id, prStateText(p, fmt.Sprintf("%-8s", stateName)),
		render.Trunc(render.Line(pr.Title), 56))
	fmt.Fprintf(out, "  %s%-7s  %s | %s | updated %s\n",
		"    ", "", who, pr.Source.Display, render.TS(prUpdatedMillis(pr.Updated)))
	fmt.Fprintf(out, "  %s%-7s  %s\n", "    ", "", forge.ApprovalText(pr.Reviewers))
}

func userOf(v any) any {
	m, _ := v.(map[string]any)
	return m["user"]
}

// marshalRepoMap renders the per-repo map --json prints, in the order the repos
// were asked for rather than Go's map order.
func marshalRepoMap(repos []string, collected map[string]rawList) ([]byte, error) {
	var b strings.Builder
	b.WriteString("{")
	for i, repo := range repos {
		if i > 0 {
			b.WriteString(",")
		}
		k, err := json.Marshal(repo)
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteString(":")
		b.Write(collected[repo].marshal())
	}
	b.WriteString("}")
	return []byte(b.String()), nil
}

// prsByRepo is prs' --json document: the Python implementation's own `collected` shape --
// a map from repo to its pull requests, in the order the repos were asked
// for -- with normalised forge.PullRequest values standing in for the
// server's raw ones. A flat list across every repo cannot say "this repo had
// none" as opposed to "this repo was not asked", and the model carries no
// per-PR repo field to recover which repo one came from (pr.URL cannot
// stand in for that either: Adapter.prURL returns "" for any ref that is not
// exactly project/repo), so the map shape survives normalisation even though
// the values inside it do not.
type prsByRepo struct {
	repos     []string
	collected map[string][]forge.PullRequest
}

// MarshalJSON builds the object by hand rather than marshaling a plain Go
// map, the same reason marshalRepoMap does for --json-raw's shape:
// encoding/json sorts a map's string keys alphabetically, which would
// silently reorder this away from the order --repo (or the configured repo
// list) gave. A repo with no matches is marshaled as [], never omitted and
// never nil's "null" -- collected[repo] holds a nil slice only if PRs() ever
// returns one (it does not: it always allocates with make), and the explicit
// substitution below is the belt for that braces anyway.
func (m prsByRepo) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, repo := range m.repos {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, err := marshalNoEscape(repo)
		if err != nil {
			return nil, err
		}
		buf.Write(k)
		buf.WriteByte(':')
		prs := m.collected[repo]
		if prs == nil {
			prs = []forge.PullRequest{}
		}
		v, err := marshalNoEscape(prs)
		if err != nil {
			return nil, err
		}
		buf.Write(v)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// marshalNoEscape is encoding/json.Marshal with HTML escaping turned off.
// Python's json.dumps(ensure_ascii=False) leaves <, > and & alone, which is
// what render.Emit's own encoder normally arranges -- but a value's
// MarshalJSON runs in a fresh json.Marshal call that does not inherit the
// outer encoder's SetEscapeHTML(false), so a custom MarshalJSON has to ask
// again itself or silently escape a PR title or description containing one
// of those characters.
func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// codeScope and repoLabel are how a multi-repo listing names where it looked.
//
// Bitbucket puts a project above the repo and prints both. GitLab has no
// project at all, and its repo identity already carries the whole namespace --
// so an empty project must print nothing, rather than the trailing "in " and
// the leading "/" that a bare %s/%s produced against a GitLab source.
//
// Both are written so a non-empty project renders byte-identically to what they
// replaced: this output is graded, and the Bitbucket half of it must not move.
//
// A repo that already names where it lives -- GitHub's owner/repo, GitLab's
// group/project, or a Bitbucket PROJ/slug -- is taken whole, which is
// codeRepoRefForRepo's rule. Joining the project on as well asked GitHub for
// owner/owner/repo whenever github.project named the owner, which is the
// command antler tui hands a person for "Repos in the project"; the listings
// built here were the Overview's Needs you and My PRs, and both failed.
func codeScope(project string) string {
	if project == "" {
		return ""
	}
	return " in " + project
}

func repoLabel(project, repo string) string {
	if project == "" || strings.Contains(repo, "/") {
		return repo
	}
	return project + "/" + repo
}

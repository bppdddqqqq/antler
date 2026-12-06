package cli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker/jirav2"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki/confluencev1"
)

// The widths were the Python implementation's, back when the second column
// held one of three fixed names. It now holds a role and the name of the
// source filling it, which is wider and variable, so the columns are set for
// that instead. This is a deliberate parity divergence: the whoami case is
// retired from the harness and pinned by a Go golden.
func whoamiRow(status, role, source, host, who string) string {
	return fmt.Sprintf("  %-5s %-7s %-15s %-30s %s", status, role, source, host, who)
}

// whoamiRepoInfo names the repos the code role is pointed at: the section the
// RESOLVED code source's kind names, "bitbucket" when nothing resolved one --
// read from the effective view, never from c.Bitbucket. The typed fields are
// a convenience Assemble fills as a side effect and can disagree with Eff,
// so trusting them unconditionally once printed another organisation's, or a
// stale, project and repo list instead of what the active profile resolved.
//
// Pulled out of whoamiFooter so the JSON document's repos block can share it
// rather than re-deriving it -- two readings of the same resolved config
// would drift the moment a third role kind is added.
func whoamiRepoInfo(c *config.Config) (project string, names []string) {
	section := "bitbucket"
	if src, ok := c.Resolution.Source(config.RoleCode); ok {
		section = src.Kind
	}
	return c.Eff.String(section, "project"), c.Eff.Strings(section, "repos")
}

// whoamiFooter names the config file and the repos whoamiRepoInfo found. The
// project half is Bitbucket's own concept, and an empty one prints no stray
// slash -- the same rule repoLabel follows for the listings.
func whoamiFooter(c *config.Config, path string, present bool) string {
	note := ""
	if !present {
		note = "  (not present; using built-in defaults)"
	}
	project, names := whoamiRepoInfo(c)
	repos := strings.Join(names, ", ")
	if repos == "" {
		repos = "(none)"
	}
	if project == "" {
		return fmt.Sprintf("  config: %s%s\n  repos:  %s", path, note, repos)
	}
	return fmt.Sprintf("  config: %s%s\n  repos:  %s/%s", path, note, project, repos)
}

var trailingParen = regexp.MustCompile(`\s*(\([^()]*\))\s*$`)

// person turns "Kolacek, Petr (ND)" into "Petr Kolacek (ND)". Both directories
// store the surname first, which reads badly in a list you scan by first name;
// the "(ND)" marker separates internal accounts from partner ones, so it is
// kept, just moved off the given name it would otherwise trail.
//
// A port of the Python person(). It has to agree character for character --
// this string lands in the middle of a row the parity harness diffs.
func person(display string) string {
	// One line: a display name is a single-line field, and every name antler
	// prints comes through here. See render.Line.
	s := strings.TrimSpace(render.Line(display))
	suffix := ""
	if m := trailingParen.FindStringSubmatchIndex(s); m != nil {
		suffix = " " + s[m[2]:m[3]]
		s = strings.TrimSpace(s[:m[0]])
	}
	if i := strings.Index(s, ","); i >= 0 {
		last, first := s[:i], s[i+1:]
		s = strings.TrimSpace(strings.TrimSpace(first) + " " + strings.TrimSpace(last))
	}
	if s == "" {
		return display
	}
	return s + suffix
}

// whose is the Python whose(): a response that identifies nobody is not a
// pass. Printing OK next to "None (None)" is how a dead VPN once read as a
// working setup. The hint is the target's own (transport.NetworkHint): a
// VPN is no question to put about github.com.
func whose(name string, t config.Target) (string, error) {
	if name == "" {
		return "", fmt.Errorf("%s did not identify the owner of this PAT. %s", t.Host, transport.NetworkHint(t))
	}
	return name, nil
}

type identity struct {
	Name     string `json:"name"`
	Username string `json:"username"`
	// AccountID is Cloud's identity. Atlassian Cloud has no usernames at
	// all, on any API version, so this is the only thing a Cloud response
	// identifies an account by.
	AccountID   string `json:"accountId"`
	DisplayName string `json:"displayName"`
	// Login is GitHub's. It is a fourth spelling of the same idea, and it
	// exists for the same reason the three above do: the servers disagree.
	Login string `json:"login"`
}

// who is the first identifier a response actually carried.
//
// Four fields rather than one because the servers disagree about which they
// send, and an account identified by any of them is identified.
// whose() still refuses when ALL of them are empty, which is the rail:
// printing OK beside a blank is how a dead VPN once read as a working setup.
func (i identity) who() string {
	for _, v := range []string{i.Name, i.Username, i.AccountID, i.Login} {
		if v != "" {
			return v
		}
	}
	return ""
}

// identify returns the login (the bare account name) and the "who" column
// (formatted for display) for one target. The three targets answer on three
// different endpoints, and Bitbucket does not answer with a body at all --
// the login name comes back in the X-AUSERNAME response header.
//
// The two are split so a JSON consumer can read the bare login without
// re-parsing the "name (Display Name)" text column, which moves when a
// display name changes -- the whole reason whoami --json exists.
func identify(ctx context.Context, c *transport.Client, t config.Target) (login, display string, err error) {
	switch t.Kind {
	case "jira":
		// Routed through the tracker adapter rather than a direct c.JSON
		// call, same as the rest of the issues role will be from Task 6 on.
		// whose still gates emptiness here, even though jirav2.Adapter.Me
		// already refuses an empty login itself -- this is the one column
		// every target's arm produces the same way, and that uniformity is
		// worth keeping even where it is now a second check.
		//
		// u.ID is already the right login for both deployments: jirav2's
		// Me() falls back to AccountID when Name is absent, so this is
		// "name" on Data Center and the accountId on Cloud without a second
		// branch here.
		u, err := jirav2.New(c, t.Deployment).Me(ctx)
		if err != nil {
			return "", "", err
		}
		name, err := whose(u.ID, t)
		if err != nil {
			return "", "", err
		}
		return name, fmt.Sprintf("%s (%s)", name, person(u.DisplayName)), nil
	case "confluence":
		var d identity
		// The base path is the deployment's, not the version's: Confluence
		// v1 is /rest/api on Data Center and /wiki/rest/api on Cloud. Asking
		// for the wrong one reported "404 not found" for a credential that
		// was in fact fine.
		//
		// It arrives on the Target, put there by the contract the source
		// declared. This used to derive it from the host, which was one of
		// three copies of that rule.
		base := t.BasePath
		if base == "" {
			base = confluencev1.DefaultBasePath
		}
		if err := c.JSON(ctx, base+"/user/current", nil, &d); err != nil {
			return "", "", err
		}
		name, err := whose(d.who(), t)
		if err != nil {
			return "", "", err
		}
		return name, fmt.Sprintf("%s (%s)", name, person(d.DisplayName)), nil
	case "jenkins":
		// Jenkins answers 200 with the id "anonymous" for a request whose
		// credential it did not accept, so a 2xx proves nothing here: only a
		// real user id does.
		var d struct {
			ID       string `json:"id"`
			FullName string `json:"fullName"`
		}
		if err := c.JSON(ctx, "/me/api/json", nil, &d); err != nil {
			return "", "", err
		}
		if d.ID == "anonymous" {
			return "", "", fmt.Errorf("%s the credential was not accepted (Jenkins answered as anonymous)", t.Host)
		}
		name, err := whose(d.ID, t)
		if err != nil {
			return "", "", err
		}
		if d.FullName == "" {
			return name, name, nil
		}
		return name, fmt.Sprintf("%s (%s)", name, person(d.FullName)), nil
	case "gitlab":
		// Asked here rather than falling through to bbUsername, which requests
		// a BITBUCKET path. gitlab.com answers a non-API path with a
		// Cloudflare challenge and a 403, so the whole row failed with
		// something that reads as a bad token rather than a wrong URL.
		//
		// GitLab's own field for the login is `username`, and `name` is the
		// display name -- the opposite way round from Jira's, which is why
		// this cannot share the jira case.
		var d identity
		if err := c.JSON(ctx, "/api/v4/user", nil, &d); err != nil {
			return "", "", err
		}
		name, err := whose(d.Username, t)
		if err != nil {
			return "", "", err
		}
		return name, fmt.Sprintf("%s (%s)", name, person(d.Name)), nil
	case "github":
		// Asked here rather than falling through to bbUsername, for exactly
		// the reason the gitlab arm gives: that helper requests a BITBUCKET
		// path, and api.github.com answers /rest/api/1.0/projects with a 404.
		// Both roles of a github organisation reported FAIL for a credential
		// that was fine, which is how this was found.
		//
		// GitHub's field for the login is `login`. `name` is the display
		// name and is frequently empty, which person() renders as it stands.
		var d identity
		if err := c.JSON(ctx, "/user", nil, &d); err != nil {
			return "", "", err
		}
		name, err := whose(d.Login, t)
		if err != nil {
			return "", "", err
		}
		// A GitHub display name is optional and frequently absent, so the
		// parenthesised half is the exception here rather than the rule --
		// unlike the Atlassian arms, where it is always sent.
		if who := person(d.Name); who != "" {
			return name, fmt.Sprintf("%s (%s)", name, who), nil
		}
		return name, name, nil
	default:
		// Bitbucket has no separate display name to fold in -- the login is
		// the whole answer, same as it always printed.
		who, err := bbUsername(ctx, c)
		if err != nil {
			return "", "", err
		}
		return who, who, nil
	}
}

// bbUsername reads the PAT owner's Bitbucket login from the X-AUSERNAME
// response header of any authenticated call. It is percent-encoded there.
//
// Two callers, both Bitbucket-only by construction: whoami's bitbucket arm,
// and pr list's --json-raw escape hatch, which goes around the adapter on
// purpose. Everything else asks the code adapter's own Me().
func bbUsername(ctx context.Context, c *transport.Client) (string, error) {
	var discard any
	hdr, err := c.JSONWithHeaders(ctx, "/rest/api/1.0/projects", url.Values{"limit": {"1"}}, &discard)
	if err != nil {
		return "", err
	}
	who := hdr.Get("X-AUSERNAME")
	if who == "" || who == "anonymous" {
		return "", fmt.Errorf("could not determine the Bitbucket user for this PAT")
	}
	if unquoted, err := url.QueryUnescape(who); err == nil {
		who = unquoted
	}
	return who, nil
}

// whoamiRegistration declares whoami once: the spec drives the cobra flags and
// the help is rendered from those, so the two cannot drift.
func whoamiRegistration() registration {
	return registration{
		spec: Spec{Name: "whoami"},
		help: "check every credential and show the active configuration",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "check every credential and show the active configuration", runWhoami)
		},
	}
}

// whoamiRowJSON is one row of `antler whoami --json`. Login is the bare account
// name a script can key on directly; Display is exactly the text column's
// "name (Display Name)" string, kept alongside rather than dropped, since a
// human reading --json piped through jq still wants the readable half.
type whoamiRowJSON struct {
	Status  string `json:"status"`
	Role    string `json:"role"`
	Source  string `json:"source"`
	Host    string `json:"host"`
	Login   string `json:"login"`
	Display string `json:"display"`
}

type whoamiReposJSON struct {
	Project string   `json:"project"`
	Names   []string `json:"names"`
}

type whoamiDoc struct {
	Project      string          `json:"project"`
	Organisation string          `json:"organisation"`
	Reason       string          `json:"reason"`
	Rows         []whoamiRowJSON `json:"rows"`
	Config       string          `json:"config"`
	Repos        whoamiReposJSON `json:"repos"`
}

func runWhoami(env *Env, spec Spec, flags flagLookup, args []string) error {
	// The assembled config, not a second load with a hardcoded profile: that
	// is what made whoami report the shipped organisation under every other profile.
	c := env.Cfg
	// env.Store is openStore()'s answer, made once when the Env was built:
	// through it a test runs whoami without this machine's keychain, as it
	// runs every other command.
	store := env.Store
	if store == nil {
		store = openStore()
	}

	if c.Resolution == nil {
		return resolutionFailure(c)
	}

	// The role, not the product name. With two deployments configured, "jira"
	// in this column says nothing about WHICH one answered -- the role plus
	// the source name does.
	type row struct{ status, role, source, host, login, who string }
	type answer struct {
		login, who string
		err        error
	}
	var rows []row
	// One source filling several roles -- GitHub's issues and code, GitLab's
	// three -- is asked once, and one failure is printed once however many
	// rows it fails: the same credential error under every role read as that
	// many problems (W4). Two sources sharing a credential fail in the same
	// words, which the second map folds too.
	asked := map[string]answer{}
	said := map[string]bool{}
	var failed failedRoles
	for _, role := range c.Resolution.SortedRoles() {
		src, _ := c.Resolution.Source(role)
		r := row{status: "OK", role: string(role), source: src.Name, host: src.Host}
		a, ok := asked[src.Name]
		if !ok {
			// env.target, not src.Target(): the bare one leaves Deployment and
			// BasePath empty, which reads as Data Center. A Cloud Confluence row
			// then asked /rest/api/user/current and failed for a good credential.
			login, who, err := identifyTarget(context.Background(), pkgclient.Target(src), store)
			if err != nil {
				err = env.nameWorkspace(err)
			}
			a = answer{login, who, err}
			asked[src.Name] = a
		}
		if a.err != nil {
			// Python prints the error and keeps going: one dead target must
			// not hide the state of the other two.
			if msg := a.err.Error(); !said[msg] {
				said[msg] = true
				fmt.Fprintf(env.Stderr, "antler: %v\n", a.err)
			}
			r.status, r.who = "FAIL", "see error above"
			failed.add(string(role), a.err)
		} else {
			r.login, r.who = a.login, a.who
		}
		rows = append(rows, r)
	}
	failed.of = len(rows)

	// --json-raw has no server payload to fall back to here -- whoami's rows
	// are already assembled from several requests, not one response to hand
	// back verbatim -- so it is treated as --json rather than refused.
	if asJSON, _ := env.jsonMode(); asJSON {
		repoProject, repoNames := whoamiRepoInfo(c)
		if repoNames == nil {
			repoNames = []string{}
		}
		doc := whoamiDoc{
			Project:      c.Resolution.Project,
			Organisation: c.Resolution.Org,
			Reason:       c.Resolution.Reason,
			Rows:         []whoamiRowJSON{},
			Config:       config.Path(),
			Repos:        whoamiReposJSON{Project: repoProject, Names: repoNames},
		}
		for _, r := range rows {
			doc.Rows = append(doc.Rows, whoamiRowJSON{
				Status: r.status, Role: r.role, Source: r.source, Host: r.host,
				Login: r.login, Display: r.who,
			})
		}
		if _, err := render.Emit(env.Stdout, doc, true); err != nil {
			return err
		}
		return failed.err()
	}

	project := c.Resolution.Project
	if project == "" {
		project = "-"
	}
	fmt.Fprintf(env.Stdout, "\n  project %s  ·  organisation %s  (%s)\n\n",
		project, c.Resolution.Org, c.Resolution.Reason)
	for _, r := range rows {
		fmt.Fprintln(env.Stdout, whoamiRow(r.status, r.role, r.source, r.host, r.who))
	}
	fmt.Fprintf(env.Stdout, "\n%s\n", whoamiFooter(c, config.Path(), config.Exists(config.Path())))
	return failed.err()
}

// failedRoles is whoami's exit status: every row still prints, and then a
// FAIL among them makes the run fail, as `auth test` and `status` do --
// whoami exited 0 over FAIL rows, which a script checking a setup read as
// a working one (W4). It wraps an unreachable host's error when any row had
// one, so the exit code is 3 for a VPN that is down, as for every other read.
type failedRoles struct {
	roles []string
	of    int
	cause error
}

func (f *failedRoles) add(role string, err error) {
	f.roles = append(f.roles, role)
	if f.cause == nil || (errors.Is(err, transport.ErrUnreachable) && !errors.Is(f.cause, transport.ErrUnreachable)) {
		f.cause = err
	}
}

// err is nil when every row answered.
func (f *failedRoles) err() error {
	if len(f.roles) == 0 {
		return nil
	}
	return &whoamiFailedError{roles: f.roles, of: f.of, cause: f.cause}
}

type whoamiFailedError struct {
	roles []string
	of    int
	cause error
}

func (e *whoamiFailedError) Error() string {
	return fmt.Sprintf("%d of %d roles could not be checked: %s; the error is above", len(e.roles), e.of, strings.Join(e.roles, ", "))
}

func (e *whoamiFailedError) Unwrap() error { return e.cause }

func identifyTarget(ctx context.Context, t config.Target, store secret.Store) (login, display string, err error) {
	client, err := newClient(t, store)
	if err != nil {
		return "", "", err
	}
	return identify(ctx, client, t)
}

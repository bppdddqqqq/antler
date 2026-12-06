package cli

import (
	"bufio"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/internal/term"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// `antler auth` is the credential surface: what is stored, where it lives, whether
// it works, and how what an older build stored gets into the vault.
//
// Two rails shape every verb here and neither is negotiable. No verb takes a
// --token flag, on any path -- a value passed as an argument is in the shell
// history and in every process listing on the machine for the life of the call,
// so a token arrives at a prompt with echo off or it does not arrive. And
// nothing here ever PRINTS a credential: `list` reports where one lives and who
// it authenticates as, `test` reports an identity, and a mismatch during
// migration is reported as a digest comparison rather than as two values.

// vaultStore is what `antler auth` needs beyond a plain Store. The concrete vault
// satisfies it; secret.Fake deliberately does not, so a test that hands a Fake
// to an auth command gets a sentence rather than a nil dereference.
type vaultStore interface {
	secret.Store
	Exists() bool
	InVault(service string) bool
	LegacyGet(service string) (string, error)
	LegacyRemove(service string) error
	// Inherits is whether a credential stored before #289 may go to host:
	// whether the configuration the environment cannot redirect gives the
	// key that host (secret's bind.go).
	Inherits(service, host string) bool
}

func (env *Env) vault() (vaultStore, error) {
	v, ok := env.Store.(vaultStore)
	if !ok {
		return nil, fmt.Errorf("this antler was built without a credential vault, so there is nothing to manage")
	}
	return v, nil
}

// authService is one credential the configuration asks for.
//
// The list comes from the catalogue rather than from a constant, for the reason
// setup-tokens.sh and doctor.sh already derive theirs from `antler context --list
// --json`: a credential key is written down in exactly one place, a profile,
// and a second organisation's keys have to be able to exist without editing Go.
type authService struct {
	Source string `json:"source"`
	Kind   string `json:"kind"`
	Host   string `json:"host"`
	// Deployment comes from the contract the source resolves to, and is what
	// decides the credential's auth scheme. Carried rather than re-derived:
	// a deployment is the contract's, never the host's -- DefaultContractID
	// does no host sniffing, so an unpinned source is Data Center whatever
	// its hostname says.
	Deployment string `json:"deployment,omitempty"`
	Key        string `json:"credentialKey"`
	Account    string `json:"account,omitempty"`
}

// inScopeSources is what the RESOLUTION says auth is scoped to: the sources
// its roles name, plus any source sharing one of those sources' credential
// keys (one Atlassian Cloud API token can serve both a Jira and a Confluence
// role, and the second must not read as "outside the resolution" for sharing
// the first's key).
//
// A nil map for names signals "no resolution, so nothing is out of scope" --
// config-security 6's other half: a machine that cannot resolve must not have
// auth hide anything either, which is why every caller treats a nil map as
// "scope is everything" rather than "scope is empty".
//
// Every organisation the project binds is in scope, not only the acting one:
// a read routes to each of them by a ref, so each one's credential is one
// this project uses. One that does not resolve contributes nothing, having
// no roles to read.
func inScopeSources(env *Env) (names map[string]bool, keys map[string]bool) {
	if env.Cfg == nil || env.Cfg.Resolution == nil {
		return nil, nil
	}
	names, keys = map[string]bool{}, map[string]bool{}
	for _, roles := range boundRoleSets(env) {
		for _, s := range roles.roles {
			names[s.Name] = true
			if s.CredentialKey != "" {
				keys[s.CredentialKey] = true
			}
		}
	}
	return names, keys
}

// orgRoles is one bound organisation and the sources its roles resolve to.
type orgRoles struct {
	org   string
	roles map[config.Role]config.Source
}

// boundRoleSets is every bound organisation's roles, in bound order --
// primary first -- skipping one ForBound cannot build. Without a project it
// is the acting organisation alone, so a single-organisation scope is the
// one it always was.
func boundRoleSets(env *Env) []orgRoles {
	r := env.Cfg.Resolution
	bound := r.Bound
	if len(bound) == 0 {
		bound = []string{r.Org}
	}
	out := make([]orgRoles, 0, len(bound))
	for _, o := range bound {
		bc, err := env.Cfg.ForBound(o)
		if err != nil || bc.Resolution == nil {
			continue
		}
		out = append(out, orgRoles{org: o, roles: bc.Resolution.Roles})
	}
	return out
}

// credentialOwners maps each source name, and each credential key, to the
// first bound organisation whose roles use it, and gives that organisation's
// place in bound order. A source no bound organisation uses is absent.
func credentialOwners(env *Env) (owner map[string]string, rank map[string]int) {
	owner, rank = map[string]string{}, map[string]int{}
	if env.Cfg == nil || env.Cfg.Resolution == nil {
		return owner, rank
	}
	for i, set := range boundRoleSets(env) {
		rank[set.org] = i
		for _, role := range config.AllRoles {
			s, ok := set.roles[role]
			if !ok {
				continue
			}
			if _, taken := owner[s.Name]; !taken {
				owner[s.Name] = set.org
			}
			if s.CredentialKey != "" {
				if _, taken := owner["key:"+s.CredentialKey]; !taken {
					owner["key:"+s.CredentialKey] = set.org
				}
			}
		}
	}
	return owner, rank
}

// sayUnreadBound names, on stderr, each organisation the project binds whose
// roles cannot be read -- one that does not resolve, or a bound one whose
// configuration cannot be built -- with why. Its credentials cannot be told
// from its roles, so they are not listed or tested as the project's, and an
// organisation left out has to be said rather than dropped, as an --all-orgs
// fan-out says it. Under --all they ARE listed, as outside the project, and
// the line says that instead. Stderr, so a --json document keeps its shape.
func sayUnreadBound(env *Env, all bool) {
	if env.Cfg == nil || env.Cfg.Resolution == nil {
		return
	}
	r := env.Cfg.Resolution
	declared := r.Declared
	if len(declared) == 0 {
		declared = r.Bound
	}
	tail := "its credentials are not included"
	if all {
		tail = "its credentials are listed as outside the project"
	}
	for _, o := range declared {
		err := unboundBlockErr(env.Cfg, r, o)
		if err == nil {
			// The same build boundRoleSets makes, so an organisation it
			// skips is the one said here.
			if _, ferr := env.Cfg.ForBound(o); ferr != nil {
				err = fmt.Errorf("this project binds it, but it cannot be read: %w", ferr)
			}
		}
		if err != nil {
			said := tail
			// Under --all an installed organisation's credentials are listed,
			// as outside the project; one nothing installs declares none, so
			// there is nothing of it to list, and the line must not say there is.
			if all && !installedOrganisation(env.Cfg, o) {
				said = "no installed profile declares it, so it has no credential to list"
			}
			fmt.Fprintf(env.Stderr, "antler: %s: %s; %s\n",
				config.ShowValue(o), config.ShowValue(firstLine(err.Error())), said)
		}
	}
}

// installedOrganisation is whether some installed profile declares org.
func installedOrganisation(c *config.Config, org string) bool {
	if c == nil || c.Catalog == nil {
		return false
	}
	o, ok := c.Catalog.Organisations[org]
	return ok && o.Declares()
}

// ownerOf is the bound organisation a source's credential belongs to: the
// first that names the source, else the first sharing its key; "" for none.
func ownerOf(owner map[string]string, source, key string) string {
	if o, ok := owner[source]; ok {
		return o
	}
	return owner["key:"+key]
}

// scopeDroppedCount is how many credentials the default (unscoped-by-flag)
// scoping hid: the whole inventory's count minus what a command scoped to the
// resolved organisation actually acted on. Zero whenever --all was given, or
// there is no resolution to scope by, since neither case hides anything.
func scopeDroppedCount(env *Env, all bool) int {
	if all || env.Cfg == nil || env.Cfg.Resolution == nil {
		return 0
	}
	return len(authServices(env, true)) - len(authServices(env, false))
}

// authScopeEmptyErr is the "nothing here" refusal for test, migrate and setup.
// Plain when there truly is no credential to name anywhere, but naming --all
// when credentials exist and scoping to the resolved organisation is what
// emptied the list -- config-security 6's confusion was exactly this: a
// credential that exists, elsewhere, read as "there is nothing", with no
// pointer back to the flag that would have found it.
func authScopeEmptyErr(env *Env, all bool, cmd, verb string) error {
	if !all && env.Cfg != nil && env.Cfg.Resolution != nil && len(authServices(env, true)) > 0 {
		return fmt.Errorf("no credential is used by the resolved organisation or project, so there is nothing to %s.\n"+
			"  see everything with:  antler auth %s --all", verb, cmd)
	}
	if env.Cfg == nil || noProfiles(env.Cfg) {
		return fmt.Errorf("no profile declares a credential, so there is nothing to %s.\n%s", verb, noProfilesNextSteps(true))
	}
	return fmt.Errorf("no profile declares a credential, so there is nothing to %s", verb)
}

// authServices lists the credentials the discovered profiles ask for, sorted
// by source name and deduplicated on the KEY: two organisations may legitimately
// share one credential, and prompting twice for it would be a second chance to
// paste a different token.
//
// Scoped to the RESOLVED organisation by default (config-security 6): `antler
// auth test` used to iterate every profile the search path found, so `--for
// acme auth test` failed on a healthy machine over a credential acme never
// uses. all=true, or a resolution that failed to resolve at all, lists the
// whole inventory instead.
func authServices(env *Env, all bool) []authService {
	if env.Cfg == nil || env.Cfg.Catalog == nil {
		return nil
	}
	names := make([]string, 0, len(env.Cfg.Catalog.Sources))
	for n := range env.Cfg.Catalog.Sources {
		names = append(names, n)
	}
	sort.Strings(names)
	// A project binding several organisations lists the primary's
	// credentials first, then each other bound organisation's in bound
	// order, then -- under --all -- every one no bound organisation uses;
	// by name within each. Sorted before the de-duplication below, so a key
	// two of them share is listed under the earlier one. A single
	// organisation keeps the plain name order it always had.
	if r := env.Cfg.Resolution; r != nil && len(r.Bound) > 1 {
		owner, rank := credentialOwners(env)
		place := func(n string) int {
			if o := ownerOf(owner, n, env.Cfg.Catalog.Sources[n].CredentialKey); o != "" {
				return rank[o]
			}
			return len(r.Bound)
		}
		sort.SliceStable(names, func(i, j int) bool { return place(names[i]) < place(names[j]) })
	}

	scopeNames, scopeKeys := inScopeSources(env)
	scoping := !all && scopeNames != nil

	seen := map[string]bool{}
	out := make([]authService, 0, len(names))
	for _, n := range names {
		s := env.Cfg.Catalog.Sources[n]
		if s.CredentialKey == "" || seen[s.CredentialKey] {
			continue
		}
		if scoping && !scopeNames[n] && !scopeKeys[s.CredentialKey] {
			continue
		}
		seen[s.CredentialKey] = true
		out = append(out, serviceOf(n, s))
	}
	return out
}

// serviceOf is the credential source s asks for, under its own name: the row
// authServices lists for a key, and what findService answers for a source
// that shares one.
func serviceOf(name string, s config.Source) authService {
	// The deployment is resolved here, once, so every later question --
	// which auth scheme to store, which to send -- reads an answer rather
	// than re-deriving one.
	deployment := ""
	if ct, _, err := pkgclient.ContractFor(s); err == nil {
		deployment = ct.Deployment
	}
	return authService{
		Source: name, Kind: s.Kind, Host: s.Host, Deployment: deployment,
		Key: s.CredentialKey, Account: s.AccountEmail,
	}
}

// sharers is every other source the catalogue gives svc's credential key, by
// name: the sources one stored token serves besides the one being named --
// same, at svc's own host -- and those that name the key at another host,
// elsewhere, which cannot use it: a token is sent only to the host it is
// stored for (M-4). Keys and hosts compare as the catalogue's own conflict
// check compares them, without case.
func sharers(env *Env, svc authService) (same []string, elsewhere []keyHolder) {
	if env.Cfg == nil || env.Cfg.Catalog == nil || svc.Key == "" {
		return nil, nil
	}
	for n, s := range env.Cfg.Catalog.Sources {
		if n == svc.Source || !strings.EqualFold(s.CredentialKey, svc.Key) {
			continue
		}
		if strings.EqualFold(s.Host, svc.Host) {
			same = append(same, n)
		} else {
			elsewhere = append(elsewhere, keyHolder{source: n, host: s.Host})
		}
	}
	sort.Strings(same)
	sort.Slice(elsewhere, func(i, j int) bool { return elsewhere[i].source < elsewhere[j].source })
	return same, elsewhere
}

// keyHolder is a source that names a credential key, and its host.
type keyHolder struct{ source, host string }

// refuseSplitKey refuses to store svc's credential when another source names
// its key at another host (M-4). That is refused when a profile is installed,
// but only warned about at load, so one reaching the catalogue by
// $ANTLER_PROFILE_PATH or a hand-copied file got here: the token was bound to
// the typed source's host, said to be shared, and from then on every read of
// the other was refused -- and one already stored for the other's host was
// taken from it. Nothing is stored; the fix is a key of its own, in a profile.
func refuseSplitKey(env *Env, svc authService) error {
	_, elsewhere := sharers(env, svc)
	if len(elsewhere) == 0 {
		return nil
	}
	at := make([]string, 0, len(elsewhere))
	names := make([]string, 0, len(elsewhere))
	for _, o := range elsewhere {
		at = append(at, o.source+" at "+o.host)
		names = append(names, o.source)
	}
	return fmt.Errorf("credential key %q is named by %s at %s and also by %s, another host; a token is sent only to "+
		"the host it is stored for, so storing it for %s would take it from %s. Nothing was stored.\n"+
		"  give one of them a credential key of its own in its profile (antler context --list warns which ones clash), "+
		"then run antler auth add again",
		svc.Key, svc.Source, svc.Host, joinAnd(at), svc.Host, joinAnd(names))
}

// findService resolves what the user typed, which may be a source name or the
// credential key itself. Both are things they can see in `antler auth list`, and
// refusing one of them would be a distinction only the implementation cares
// about.
func findService(env *Env, want string) (authService, error) {
	// Unscoped: naming a source is an explicit instruction, and `antler auth add
	// other-issues` must work to set up a credential for an organisation
	// outside the one currently resolved, not just the one auth test guards.
	svcs := authServices(env, true)
	for _, s := range svcs {
		if s.Source == want || s.Key == want {
			return s, nil
		}
	}
	// A source that SHARES a credential with another is not in that list:
	// authServices shows one row per credential, so only the first source
	// using a key is named. One Atlassian Cloud API token serves both Jira
	// and Confluence on the same site, so this is the ordinary case rather
	// than an oddity -- and being told "no source named acme-jira" when the
	// profile plainly declares one is a lie the implementation tells about
	// its own de-duplication.
	//
	// It answers as the source typed, not as that first one (W2): handing
	// back the row introduced `auth add acme-jira` as acme-confluence
	// (confluence), stored under that name, and refused a placeholder with
	// Confluence's flag -- a third name for one credential, in the one
	// dialogue where the person had just typed theirs. The header says once
	// which other sources the credential serves (printServiceHeader).
	if env.Cfg != nil && env.Cfg.Catalog != nil {
		if src, ok := env.Cfg.Catalog.Sources[want]; ok && src.CredentialKey != "" {
			for _, s := range svcs {
				if s.Key == src.CredentialKey {
					return serviceOf(want, src), nil
				}
			}
		}
	}
	names := make([]string, 0, len(svcs))
	for _, s := range svcs {
		names = append(names, s.Source)
	}
	if len(names) == 0 {
		if env.Cfg == nil || noProfiles(env.Cfg) {
			return authService{}, fmt.Errorf("no profile declares a credential, so there is nothing to name.\n%s",
				noProfilesNextSteps(true))
		}
		return authService{}, fmt.Errorf("no profile declares a credential, so there is nothing to name.\n" +
			"  see what was discovered with:  antler context --list")
	}
	return authService{}, fmt.Errorf("no source or credential named %q.\n  known sources: %s",
		want, strings.Join(names, ", "))
}

// digest is how two credentials are compared without either being formatted
// into a message. A migration that copied the wrong value has to be reportable,
// and "they differ" is the whole of what needs saying.
func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

// ------------------------------------------------------------------ group ---

func authRegistration() registration {
	return groupRegistration("auth", "manage the credentials antler authenticates with")
}

// ------------------------------------------------------------------- list ---

func authListRegistration() registration {
	const blurb = "show which credentials are configured, where each lives, and who it authenticates as"
	return registration{
		spec: Spec{
			Name: "list",
			Flags: []Flag{
				// No --json of its own: the root --json (valid after the
				// subcommand too) is the one every command reads. A local copy
				// shadowed it, so `antler --json auth list` and the MCP tool,
				// which sends the root flag, both printed text.
				{Long: "--all", Kind: Bool, Help: "list every profile's credentials, not only the resolved organisation's"},
			},
		},
		help:  blurb,
		group: "auth",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runAuthList)
		},
	}
}

type authRow struct {
	authService
	// Where is "vault", "legacy" or "missing". It is the answer doctor.sh
	// turns into a pending-migration hint, and the reason `list` exists at
	// all: before the vault there was nowhere to ask where a credential was.
	Where string `json:"where"`
	// InScope is whether the RESOLVED organisation is what asked for this
	// credential. --all shows every row this way marked; without it, only
	// the inScope rows are shown at all, so every row --all leaves out reads
	// as inScope: true by construction.
	InScope bool `json:"inScope"`
	// Organisation is the first bound organisation, in bound order, whose
	// roles use this credential: the primary's own before any other's. ""
	// for a credential no bound organisation uses, which only --all lists.
	Organisation string `json:"organisation"`
	// BoundHost is the origin the stored credential is bound to -- the only
	// host it is ever sent to (#289) -- or "" for one that records none: a
	// legacy item, a missing one, or a vault entry stored before the binding
	// existed and not used since.
	BoundHost string `json:"boundHost"`
}

func authRows(env *Env, all bool) ([]authRow, error) {
	v, err := env.vault()
	if err != nil {
		return nil, err
	}
	scopeNames, scopeKeys := inScopeSources(env)
	owner, _ := credentialOwners(env)
	rows := []authRow{}
	for _, s := range authServices(env, all) {
		inScope := scopeNames == nil || scopeNames[s.Source] || scopeKeys[s.Key]
		row := authRow{authService: s, Where: "missing", InScope: inScope, Organisation: ownerOf(owner, s.Source, s.Key)}
		switch {
		case v.InVault(s.Key):
			row.Where = "vault"
			if c, err := v.Get(s.Key); err == nil {
				if c.Account != "" {
					row.Account = c.Account
				}
				row.BoundHost = c.Host
			}
		default:
			if _, err := v.LegacyGet(s.Key); err == nil {
				row.Where = "legacy"
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func runAuthList(env *Env, spec Spec, flags flagLookup, args []string) error {
	all := flags.Bool("all")
	rows, err := authRows(env, all)
	if err != nil {
		return err
	}
	sayUnreadBound(env, all)
	if env.Opts.JSON || env.Opts.JSONRaw {
		enc := json.NewEncoder(env.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]any{"credentials": rows})
	}
	if len(rows) == 0 {
		if !all && env.Cfg != nil && env.Cfg.Resolution != nil {
			fmt.Fprintln(env.Stdout, "no credential is used by the resolved organisation or project.\n"+
				"  see everything with:  antler auth list --all")
			return nil
		}
		fmt.Fprintln(env.Stdout, "no profile declares a credential.")
		if env.Cfg == nil || noProfiles(env.Cfg) {
			fmt.Fprintln(env.Stdout, noProfilesNextSteps(true))
		}
		return nil
	}
	// Widths from the rows rather than from constants: "confluence" is longer
	// than any literal width guessed here, and a column that overflows makes
	// the next one ragged for every row.
	srcW, whereW, kindW, accountW := 0, 0, 0, 0
	for _, r := range rows {
		srcW = max(srcW, len(r.Source))
		whereW = max(whereW, len(r.Where))
		kindW = max(kindW, len(r.Kind))
		accountW = max(accountW, len(cmp.Or(r.Account, "-")))
	}
	pending := 0
	for _, r := range rows {
		account := cmp.Or(r.Account, "-")
		// The host the credential is bound to, and nothing for one that
		// records none: that one binds on its next use, if the configuration
		// the environment cannot redirect vouches for the host.
		bound := ""
		if r.BoundHost != "" {
			bound = "  bound to " + r.BoundHost
		}
		outside := ""
		if !r.InScope {
			// Only reachable under --all: without it, every listed row is
			// already the resolved organisation's, so this never fires.
			outside = "  (outside the resolved organisation or project)"
		}
		fmt.Fprintf(env.Stdout, "%s\n", strings.TrimRight(fmt.Sprintf("%-*s  %-*s  %-*s  %-*s%s%s",
			srcW, r.Source, whereW, r.Where, kindW, r.Kind, accountW, account, bound, outside), " "))
		if r.Where == "legacy" {
			pending++
		}
	}
	if pending > 0 {
		fmt.Fprintf(env.Stdout, "\n%d credential(s) are still only in the OS credential store.\n"+
			"  copy them into the vault with:  antler auth migrate\n", pending)
	}
	if dropped := scopeDroppedCount(env, all); dropped > 0 {
		fmt.Fprintf(env.Stdout, "\n%d credential(s) outside the resolved organisation or project skipped; --all includes them.\n", dropped)
	}
	return nil
}

// -------------------------------------------------------------------- add ---

func authAddRegistration() registration {
	const blurb = "store a credential for a source, prompting for the token"
	return registration{
		spec: Spec{
			Name: "add",
			Args: []Arg{{Name: "source", Help: "the source, or its credential key, as antler auth list names it"}},
			Flags: []Flag{
				{Long: "--account", Kind: String, Help: "the account the token authenticates as (Cloud Basic auth)"},
			},
		},
		help:   blurb,
		writes: scopeConfig,
		group:  "auth",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runAuthAdd)
		},
	}
}

// runAuthAdd writes only to local disk -- never to Jira, Bitbucket or GitLab --
// so it takes no confirmation gate and no --yes, the same class as `antler fields
// import`. What protects it from an agent is the scope in the write registry,
// which the harness guard reads.
func runAuthAdd(env *Env, spec Spec, flags flagLookup, args []string) error {
	v, err := env.vault()
	if err != nil {
		return err
	}
	svc, err := findService(env, args[0])
	if err != nil {
		return err
	}
	if err := env.refusePlaceholder(svc); err != nil {
		return err
	}
	if err := refuseSplitKey(env, svc); err != nil {
		return err
	}
	printServiceHeader(env, svc)
	account, err := accountFor(env, v, svc, flags.String("account"))
	if err != nil {
		return err
	}
	tok, err := promptForToken(env, svc)
	if err != nil {
		return err
	}
	return storeCredential(env, v, svc, account, tok)
}

// placeholderRefusal is I1's one sentence: a source that still names an
// example's placeholder host (setup.IsPlaceholderHost) and the edit that
// replaces it. Every path that would ask for, store, or send a credential
// says it instead, since the next step antler used to name there -- auth add
// -- bound a person's real token to a host they never chose. workspace is the
// profile `setup edit` takes; "" when the caller has no catalog to name it
// from. A kind setup does not connect has no flag to edit it with, so the
// profile itself is named.
func placeholderRefusal(source, kind, host, workspace string) string {
	if workspace == "" {
		workspace = "<workspace>"
	} else {
		workspace = config.ShowValue(workspace)
	}
	step := fmt.Sprintf("antler setup edit %s --%s <your site>", workspace, kind)
	if _, err := setup.ParseProduct(kind); err != nil {
		step = fmt.Sprintf("edit its host in the profile (antler profile show %s says where)", workspace)
	}
	return fmt.Sprintf("%s still points at the example's placeholder %s; set your own address first: %s",
		config.ShowValue(source), config.ShowValue(host), step)
}

// placeholderHostError is placeholderRefusal as newClient returns it, which
// has no catalog: the Env's own paths name the workspace (nameWorkspace).
type placeholderHostError struct{ source, kind, host, workspace string }

func (p *placeholderHostError) Error() string {
	return placeholderRefusal(p.source, p.kind, p.host, p.workspace)
}

// nameWorkspace fills in the workspace a placeholderHostError leaves out,
// from the catalog that declares its source. Any other error is itself.
func (env *Env) nameWorkspace(err error) error {
	var pe *placeholderHostError
	if errors.As(err, &pe) && pe.workspace == "" {
		pe.workspace = env.workspaceOf(pe.source)
	}
	return err
}

// workspaceOf is the name of the profile that declares source -- what `setup
// edit` takes -- or "" when nothing installed does.
func (env *Env) workspaceOf(source string) string {
	if env.Cfg == nil || env.Cfg.Catalog == nil {
		return ""
	}
	origin := env.Cfg.Catalog.Origin("source", source)
	if origin == "" {
		return ""
	}
	for _, d := range env.Cfg.Catalog.Docs {
		if d.Origin == origin {
			return d.Name
		}
	}
	return ""
}

// refusePlaceholder is placeholderRefusal for svc, before anything about its
// credential is asked; nil for a source on a host of its own.
func (env *Env) refusePlaceholder(svc authService) error {
	if !setup.IsPlaceholderHost(svc.Host) {
		return nil
	}
	return errors.New(placeholderRefusal(svc.Source, svc.Kind, svc.Host, env.workspaceOf(svc.Source)))
}

// credentialFor is the credential a token typed for svc becomes: the one
// `antler auth add` stores, and the one `antler setup` signs in with while
// it is still held in memory, so the sign-in tests exactly what is stored.
func credentialFor(svc authService, account, token string) transport.Credential {
	return transport.Credential{
		Token:   token,
		Account: account,
		// Recorded from the source's kind through the one mapping transport
		// itself uses, so the stored scheme cannot drift from the one the
		// request builder would have chosen.
		Kind: transport.SchemeFor(svc.Kind, svc.Deployment),
		// The host the header above named, and the only one this
		// credential will be sent to (#289). The person typed the token
		// at a terminal, having been shown where it goes.
		Host: transport.Origin(svc.Host),
	}
}

// storeCredential puts a typed token in the vault, bound to svc's host, and
// says so -- never the token. `antler auth add` and the setup wizard's
// preview both store through it, so a token setup stored is one auth add
// would have.
func storeCredential(env *Env, v vaultStore, svc authService, account, token string) error {
	cred := credentialFor(svc, account, token)
	if err := v.Put(svc.Key, cred); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "stored %s (%s) in the vault, bound to %s\n", svc.Source, svc.Key, cred.Host)
	return nil
}

// accountFor is who a credential authenticates as, asked for only when the
// scheme needs one and nothing already knows it. Atlassian Cloud sends
// base64(email:token), so a Cloud token stored without its email can never
// authenticate -- which is what `auth setup` used to store whenever the user
// config had no accountEmail. In order: the flag, the account on a credential
// already in the vault (so --force replaces a token without forgetting whose
// it is), the user config's fallback, and only then the prompt. It comes
// before the token prompt, so a person with no email to give is not asked to
// paste a token first.
func accountFor(env *Env, v vaultStore, svc authService, flag string) (string, error) {
	if transport.SchemeFor(svc.Kind, svc.Deployment) != transport.KindBasic {
		return flag, nil
	}
	if flag != "" {
		return flag, nil
	}
	// Only a key the vault itself holds is read (vaultHolds): Get falls back
	// to the OS credential store, whose items an older build wrote carry no
	// account anyway, so asking it could only cost a keychain prompt per key
	// -- the setup wizard's, for a key it has never stored (M8).
	if _, held := vaultHolds(v, svc.Key); held {
		if c, err := v.Get(svc.Key); err == nil && c.Account != "" {
			// Said out loud: a mistyped email shows up as a 401, the natural
			// retry is --force, and a silently kept address survives every one.
			fmt.Fprintf(env.Stdout, "  keeping account %s; to change it:  antler auth add %s --account %s\n",
				c.Account, svc.Source, accountPlaceholder(svc))
			return c.Account, nil
		}
	}
	if svc.Account != "" {
		return svc.Account, nil
	}
	return promptForAccount(env, svc)
}

// accountPlaceholder is what `auth add --account` takes for this source.
func accountPlaceholder(svc authService) string {
	if svc.Kind == "jenkins" {
		return "<jenkins user id>"
	}
	return "<email>"
}

// promptForAccount asks for the email, three times at most. The check is only
// "one @ with something either side and no spaces": its job is to catch a
// token pasted into the wrong prompt, not to validate an address.
func promptForAccount(env *Env, svc authService) (string, error) {
	if svc.Kind == "jenkins" {
		// A Jenkins account is the user id (a UUID here), never derived from
		// an email, so there is nothing to validate beyond "not empty".
		got, err := env.readLine(fmt.Sprintf("  Jenkins user id for %s (shown at https://%s/me/): ", svc.Source, svc.Host))
		if err != nil {
			return "", err
		}
		got = strings.TrimSpace(got)
		if got == "" {
			return "", errNothingEntered
		}
		if strings.ContainsAny(got, " \t") {
			return "", fmt.Errorf("a Jenkins user id holds no spaces: %w", errNothingEntered)
		}
		return got, nil
	}
	for range 3 {
		got, err := env.readLine(fmt.Sprintf("  account email for %s: ", svc.Source))
		if err != nil {
			return "", err
		}
		got = strings.TrimSpace(got)
		if got == "" {
			return "", errNothingEntered
		}
		local, domain, ok := strings.Cut(got, "@")
		if ok && local != "" && domain != "" && !strings.Contains(domain, "@") &&
			!strings.ContainsAny(got, " \t") {
			return got, nil
		}
		fmt.Fprintln(env.Stdout, "  that does not look like an email address")
	}
	return "", fmt.Errorf("no usable email after three tries: %w", errNothingEntered)
}

// errNothingEntered is an answer, not a failure: the person pressed Enter.
// `auth setup` reads it as "skip this one" and carries on, so a credential
// nobody needs -- a designer has no use for the code host's -- can be
// passed over. A failed READ is different and aborts the run: counting a
// closed terminal as a skip would print a tidy summary over a run nobody
// finished.
var errNothingEntered = errors.New("nothing was entered, so nothing was stored")

// inputClosedError is a run stopped by Ctrl-D. It reads as its own sentence
// and still unwraps to io.EOF, so a caller can tell it from a failure.
type inputClosedError struct{ msg string }

func (e inputClosedError) Error() string { return e.msg }
func (e inputClosedError) Unwrap() error { return io.EOF }

// printServiceHeader names the credential and where its token is issued. It
// is printed before ANY question about that credential -- the email included,
// which on its own is a question about nothing.
//
// An Atlassian Cloud token is issued on the account, at id.atlassian.com,
// which names no site, so the site it will be bound to and sent to is named
// first: otherwise the host appeared only after the token was stored.
//
// A credential other sources share is said to be shared, once, under the
// name: the token typed here is the one they send too, which is otherwise
// learned from a later "stored" line naming a key the person never typed. A
// source naming the key at another host is said to be unable to use it,
// rather than to share it (M-4).
func printServiceHeader(env *Env, svc authService) {
	where := "issue a token at " + tokenURL(svc)
	if accountToken(svc) {
		where = "for " + svc.Host + "; " + where
	}
	fmt.Fprintf(env.Stdout, "%s (%s)\n", svc.Source, svc.Kind)
	same, elsewhere := sharers(env, svc)
	if len(same) > 0 {
		fmt.Fprintf(env.Stdout, "  %s uses the credential it shares with %s\n", svc.Source, joinAnd(same))
	}
	for _, o := range elsewhere {
		fmt.Fprintf(env.Stdout, "  %s, at another host (%s), cannot use it\n", o.source, o.host)
	}
	fmt.Fprintf(env.Stdout, "  %s\n", where)
}

// joinAnd lists names as a sentence does: "a", "a and b", "a, b and c".
func joinAnd(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// accountToken is whether svc's token is minted on an account rather than on
// its own host: Jira's and Confluence's on Atlassian Cloud.
func accountToken(svc authService) bool {
	return (svc.Kind == "jira" || svc.Kind == "confluence") &&
		transport.SchemeFor(svc.Kind, svc.Deployment) == transport.KindBasic
}

// promptForToken is the only way a token enters this tool. There is no flag and
// no environment variable by design; see the file comment. The caller has
// printed the service header.
func promptForToken(env *Env, svc authService) (string, error) {
	tok, err := env.readSecret("  token (not echoed): ")
	if err != nil {
		return "", err
	}
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return "", errNothingEntered
	}
	return tok, nil
}

// readSecret reads one line with echo off from the terminal on stdin.
func (env *Env) readSecret(prompt string) (string, error) {
	if env.readSecretForTest != nil {
		return env.readSecretForTest(prompt)
	}
	stdin, ok := env.Stdin.(*os.File)
	if !ok {
		stdin = os.Stdin
	}
	return term.ReadSecret(stdin, env.Stdout, prompt)
}

// readLine reads one echoed line, for a value that is not a secret. It still
// refuses without a terminal: every caller is a prompt a person answers, and
// reading a pipe would let a script half-answer a credential dialogue.
func (env *Env) readLine(prompt string) (string, error) {
	if env.readLineForTest != nil {
		return env.readLineForTest(prompt)
	}
	if !env.StdinIsTTY {
		return "", fmt.Errorf("%s needs a terminal", strings.TrimSpace(prompt))
	}
	fmt.Fprint(env.Stdout, prompt)
	line, err := bufio.NewReader(env.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("nothing was read: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// tokenURL is where each product issues a personal access token. It is built
// from the source's own host, so it names no organisation.
func tokenURL(svc authService) string {
	switch svc.Kind {
	case "bitbucket":
		return "https://" + svc.Host + "/plugins/servlet/access-tokens/manage"
	case "gitlab":
		return "https://" + svc.Host + "/-/user_settings/personal_access_tokens"
	case "jira", "confluence":
		if accountToken(svc) {
			// Cloud has no PATs at all. The token is an API token, it is
			// minted on the ACCOUNT rather than on the site, and it is used
			// with the account's email -- which is why `antler auth add` takes
			// --account for exactly these.
			return "https://id.atlassian.com/manage-profile/security/api-tokens" +
				" -- an API token, used with --account <your email>"
		}
		return "https://" + svc.Host + " -- profile menu > Personal Access Tokens"
	case "jenkins":
		return "https://" + svc.Host + "/me/security -- an API token, used with --account <your Jenkins user id>"
	case "github":
		// The API host is not where a token is made: github.com is the only
		// GitHub antler speaks (github-saas-v3), and its token page is the
		// account's, on the web host.
		return "https://github.com/settings/tokens"
	default:
		return "https://" + svc.Host
	}
}

// ----------------------------------------------------------------- remove ---

func authRemoveRegistration() registration {
	const blurb = "delete a credential from the vault"
	return registration{
		spec: Spec{
			Name: "remove",
			Args: []Arg{{Name: "source", Help: "the source, or its credential key"}},
		},
		help:   blurb,
		writes: scopeConfig,
		group:  "auth",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runAuthRemove)
		},
	}
}

func runAuthRemove(env *Env, spec Spec, flags flagLookup, args []string) error {
	v, err := env.vault()
	if err != nil {
		return err
	}
	key := args[0]
	if svc, err := findService(env, args[0]); err == nil {
		key = svc.Key
	}
	return removeCredential(env, v, key)
}

// removeCredential deletes key from the vault and says so. `antler auth
// remove` and the setup menu's separate yes both remove through it, so a
// token the menu removes is one auth remove would have.
func removeCredential(env *Env, v vaultStore, key string) error {
	if err := v.Delete(key); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "removed %s from the vault\n", key)
	// Said plainly, because "removed" reads like the credential is gone and
	// on a machine that has not pruned it is not.
	if _, err := v.LegacyGet(key); err == nil {
		fmt.Fprintf(env.Stdout, "note: %s is still in the OS credential store, so reads will fall back to it\n", key)
	}
	return nil
}

// ------------------------------------------------------------------- test ---

func authTestRegistration() registration {
	const blurb = "check each credential against its server and report who it authenticates as"
	return registration{
		spec: Spec{
			Name: "test",
			Args: []Arg{{Name: "source", Nargs: "?", Help: "test one source instead of all of them"}},
			Flags: []Flag{
				{Long: "--all", Kind: Bool, Help: "test every profile's credentials, not only the resolved organisation's"},
			},
		},
		help:  blurb,
		group: "auth",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runAuthTest)
		},
	}
}

// identifyService is findService's counterpart for a live check: it builds the
// one client this credential would use and asks who it authenticates as,
// routed through env.aimClientAtTest so a test can point it at a fixture
// server. identifyTarget takes a store parameter and could be routed the same
// way, but runWhoami calls it with env.Store and
// never through this hook -- so routing it here instead of changing that call
// would make whoami's own tests silently start going through a test double
// they never asked for. A second, small function is what keeps the two
// callers' behaviour independent.
func (env *Env) identifyService(ctx context.Context, s authService) (login, display string, err error) {
	// The target is the contract's, as the setup menu's "Test sign-in" and
	// whoami build theirs: the bare row carries neither a Confluence Cloud
	// source's /wiki base path nor a Jira Cloud source's deployment, so it
	// asked Cloud the Data Center question and reported a working credential
	// as failing. The row is only the fallback for a source the catalog no
	// longer holds.
	target := config.Target{Name: s.Source, Host: s.Host, CredentialKey: s.Key, Kind: s.Kind, AccountEmail: s.Account}
	if src, ok := env.Cfg.Catalog.Sources[s.Source]; ok {
		target = pkgclient.Target(src)
	}
	client, err := env.newClient(target)
	if err != nil {
		return "", "", err
	}
	return identify(ctx, client, target)
}

func runAuthTest(env *Env, spec Spec, flags flagLookup, args []string) error {
	svcs := authServices(env, flags.Bool("all"))
	if len(args) == 1 {
		one, err := findService(env, args[0])
		if err != nil {
			return err
		}
		svcs = []authService{one}
	} else {
		sayUnreadBound(env, flags.Bool("all"))
	}
	if len(svcs) == 0 {
		return authScopeEmptyErr(env, flags.Bool("all"), "test", "test")
	}
	failed := 0
	for _, s := range svcs {
		_, who, err := env.identifyService(context.Background(), s)
		if err != nil {
			failed++
			fmt.Fprintf(env.Stdout, "%-12s FAIL  %s\n", s.Source, firstLine(err.Error()))
			continue
		}
		fmt.Fprintf(env.Stdout, "%-12s ok    %s\n", s.Source, who)
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d credentials did not authenticate", failed, len(svcs))
	}
	return nil
}

// firstLine is s up to its first line break: a newline, a carriage return,
// or a Unicode line or paragraph separator, which some renderers start a
// line at too.
func firstLine(s string) string {
	if i := strings.IndexAny(s, "\n\r\u2028\u2029"); i >= 0 {
		return s[:i]
	}
	return s
}

// ---------------------------------------------------------------- migrate ---

func authMigrateRegistration() registration {
	const blurb = "copy credentials from the OS credential store into the vault"
	return registration{
		spec: Spec{
			Name: "migrate",
			Flags: []Flag{
				{Long: "--dry-run", Kind: Bool, Help: "print what would be copied and copy nothing"},
				{Long: "--verify", Kind: Bool, Help: "re-read each copy and compare it to the original"},
				{Long: "--prune", Kind: Bool, Help: "delete the originals; requires --verify in the same run"},
				{Long: "--all", Kind: Bool, Help: "migrate every profile's credentials, not only the resolved organisation's"},
			},
		},
		help:   blurb,
		writes: scopeConfig,
		group:  "auth",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runAuthMigrate)
		},
	}
}

// runAuthMigrate copies and never moves.
//
// The whole shape of this verb is one decision: silently relocating somebody's
// secrets is not a thing a tool should do. So the copy leaves the originals
// alone, verification is a separate flag, and deletion is a third that refuses
// without the second. A migration that went wrong has to be survivable by doing
// nothing, and it is: the originals are still there and reads fall back to them.
func runAuthMigrate(env *Env, spec Spec, flags flagLookup, args []string) error {
	v, err := env.vault()
	if err != nil {
		return err
	}
	dryRun, verify, prune := flags.Bool("dry-run"), flags.Bool("verify"), flags.Bool("prune")
	if prune && !verify {
		return fmt.Errorf("--prune deletes the only other copy of every credential, so it requires --verify " +
			"in the same run.\n  antler auth migrate --verify --prune")
	}
	if prune && dryRun {
		return fmt.Errorf("--dry-run and --prune contradict each other")
	}

	svcs := authServices(env, flags.Bool("all"))
	if len(svcs) == 0 {
		return authScopeEmptyErr(env, flags.Bool("all"), "migrate", "migrate")
	}

	copied, skipped, already := 0, 0, 0
	migrated := make([]authService, 0, len(svcs))
	for _, s := range svcs {
		if v.InVault(s.Key) {
			fmt.Fprintf(env.Stdout, "%-12s already in the vault\n", s.Source)
			already++
			migrated = append(migrated, s)
			continue
		}
		tok, err := v.LegacyGet(s.Key)
		if err != nil {
			// Absent is reported and skipped, never invented.
			fmt.Fprintf(env.Stdout, "%-12s no credential in the OS store, skipped\n", s.Source)
			skipped++
			continue
		}
		if dryRun {
			fmt.Fprintf(env.Stdout, "%-12s would copy into the vault (%s)\n", s.Source, s.Key)
			copied++
			continue
		}
		cred := transport.Credential{Token: tok, Account: s.Account, Kind: transport.SchemeFor(s.Kind, s.Deployment)}
		// Bound only where the configuration the environment cannot
		// redirect vouches for the host: nobody typed this token, so the
		// configuration loaded now -- which $XDG_CONFIG_HOME or
		// $ANTLER_PROFILE_PATH may have supplied -- is no reason to aim it
		// anywhere. Left unbound, the next use judges it the same way.
		if v.Inherits(s.Key, s.Host) {
			cred.Host = transport.Origin(s.Host)
		}
		if err := v.Put(s.Key, cred); err != nil {
			return fmt.Errorf("%s: %w", s.Source, err)
		}
		fmt.Fprintf(env.Stdout, "%-12s copied into the vault\n", s.Source)
		copied++
		migrated = append(migrated, s)
	}

	if dryRun {
		fmt.Fprintf(env.Stdout, "\n%d would be copied, %d skipped, %d already there. Nothing was changed.\n",
			copied, skipped, already)
		return nil
	}
	fmt.Fprintf(env.Stdout, "\n%d copied, %d skipped, %d already there. The originals were left alone.\n",
		copied, skipped, already)

	if !verify {
		return nil
	}
	fmt.Fprintln(env.Stdout, "\nverifying:")
	bad := 0
	for _, s := range migrated {
		inVault, err := v.Get(s.Key)
		if err != nil {
			fmt.Fprintf(env.Stdout, "%-12s FAIL  not readable from the vault: %s\n", s.Source, firstLine(err.Error()))
			bad++
			continue
		}
		legacy, err := v.LegacyGet(s.Key)
		if err != nil {
			fmt.Fprintf(env.Stdout, "%-12s ok    in the vault; no original left to compare\n", s.Source)
			continue
		}
		// Digests, so a mismatch is reportable without either value being
		// formatted into a message that might end up in a log.
		if digest(inVault.Token) != digest(legacy) {
			fmt.Fprintf(env.Stdout, "%-12s FAIL  the vault copy differs from the original\n", s.Source)
			bad++
			continue
		}
		fmt.Fprintf(env.Stdout, "%-12s ok    matches the original\n", s.Source)
	}
	if bad > 0 {
		return fmt.Errorf("%d credential(s) did not verify; nothing was pruned", bad)
	}

	if !prune {
		return nil
	}
	fmt.Fprintln(env.Stdout, "\npruning the originals:")
	for _, s := range migrated {
		if err := v.LegacyRemove(s.Key); err != nil {
			fmt.Fprintf(env.Stdout, "%-12s FAIL  %s\n", s.Source, firstLine(err.Error()))
			continue
		}
		fmt.Fprintf(env.Stdout, "%-12s removed from the OS credential store\n", s.Source)
	}
	return nil
}

// ------------------------------------------------------------------ setup ---

func authSetupRegistration() registration {
	const blurb = "prompt for whichever credentials are missing"
	return registration{
		spec: Spec{
			Name: "setup",
			Flags: []Flag{
				{Long: "--force", Kind: Bool, Help: "re-prompt for every credential, replacing what is stored"},
				{Long: "--all", Kind: Bool, Help: "prompt for every profile's credentials, not only the resolved organisation's"},
			},
		},
		help:   blurb,
		writes: scopeConfig,
		group:  "auth",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runAuthSetup)
		},
	}
}

// runAuthSetup is what setup-tokens.sh did, minus the shell. It is
// profile-driven for the same reason that script was: a credential key is
// written down in one place, and a second organisation's tokens must have
// somewhere to live without anybody editing code.
func runAuthSetup(env *Env, spec Spec, flags flagLookup, args []string) error {
	v, err := env.vault()
	if err != nil {
		return err
	}
	all := flags.Bool("all")
	svcs := authServices(env, all)
	if len(svcs) == 0 {
		return authScopeEmptyErr(env, all, "setup", "store")
	}
	force := flags.Bool("force")
	stored, kept, skipped := 0, 0, 0
	for _, s := range svcs {
		// Before the vault is even asked: nothing about a placeholder's
		// credential is a question, so it is skipped with the step that
		// replaces it, and the rest carry on.
		if err := env.refusePlaceholder(s); err != nil {
			fmt.Fprintln(env.Stdout, err)
			skipped++
			continue
		}
		if !force && v.InVault(s.Key) {
			if usableAt(v, s) {
				fmt.Fprintf(env.Stdout, "%-12s kept, already in the vault (--force to replace)\n", s.Source)
				kept++
				continue
			}
			// Bound to another host, it is left alone without --force. The
			// host this run would bind it to comes from the configuration
			// loaded now, which $XDG_CONFIG_HOME or $ANTLER_PROFILE_PATH may
			// have redirected (#289): offering to replace it there is how a
			// token typed for the real server would be rebound to the
			// redirected one. Rebinding stays possible, but only as a
			// deliberate act the person names.
			if bound := boundElsewhere(v, s); bound != "" {
				fmt.Fprintf(env.Stdout, "%-12s bound to %s, not %s; left alone. To rebind it there:  antler auth setup --force  or  antler auth add %s\n",
					s.Source, bound, transport.Origin(s.Host), s.Source)
				kept++
				continue
			}
			// Unbound, and nothing the environment cannot redirect vouches
			// for this host: kept, it would be refused here (#289), so setup
			// asks for it -- what the refusal tells the person to run. Said
			// first, because the token typed next replaces the stored one.
			fmt.Fprintf(env.Stdout, "%-12s in the vault, but not for %s; storing it again binds it there\n",
				s.Source, transport.Origin(s.Host))
		}
		printServiceHeader(env, s)
		account, err := accountFor(env, v, s, "")
		var tok string
		if err == nil {
			tok, err = promptForToken(env, s)
		}
		if errors.Is(err, errNothingEntered) {
			reason := "nothing entered"
			if err != errNothingEntered {
				reason = strings.TrimSuffix(err.Error(), ": "+errNothingEntered.Error())
			}
			fmt.Fprintf(env.Stdout, "%-12s skipped, %s\n", s.Source, reason)
			skipped++
			continue
		}
		if errors.Is(err, io.EOF) {
			// Ctrl-D, or the terminal went away: the run stops. Worded
			// unlike Enter's "skipped, nothing entered" on purpose, since
			// the outcomes are opposite, and saying what was already stored
			// tells the person what a rerun will find kept.
			return inputClosedError{fmt.Sprintf("input closed; stopped after %d stored, %d kept, %d skipped", stored, kept, skipped)}
		}
		if err != nil {
			return err
		}
		cred := transport.Credential{Token: tok, Account: account, Kind: transport.SchemeFor(s.Kind, s.Deployment),
			Host: transport.Origin(s.Host)}
		if err := v.Put(s.Key, cred); err != nil {
			return err
		}
		fmt.Fprintf(env.Stdout, "%-12s stored, bound to %s\n", s.Source, cred.Host)
		stored++
	}
	fmt.Fprintf(env.Stdout, "\n%d stored, %d kept, %d skipped.\n", stored, kept, skipped)
	if dropped := scopeDroppedCount(env, all); dropped > 0 {
		fmt.Fprintf(env.Stdout, "%d credential(s) outside the resolved organisation or project skipped; --all includes them.\n", dropped)
	}
	return nil
}

// usableAt is whether the stored credential for s would be sent to s's host:
// bound there, or unbound with the configuration the environment cannot
// redirect vouching for it (secret.CheckHost's rule, asked without binding).
func usableAt(v vaultStore, s authService) bool {
	c, err := v.Get(s.Key)
	if err != nil {
		return false
	}
	if c.Host != "" {
		return c.Host == transport.Origin(s.Host)
	}
	return v.Inherits(s.Key, s.Host)
}

// vaultHolds is whether the vault itself holds a credential under key, and
// the origin it is bound to ("" for one stored before the binding). It asks
// InVault first and never answers from the legacy OS store Get falls back to:
// `antler setup` asks this of keys it is about to name, and a key it has
// never used must not set off a keychain lookup per key.
func vaultHolds(v vaultStore, key string) (host string, held bool) {
	if !v.InVault(key) {
		return "", false
	}
	c, err := v.Get(key)
	if err != nil {
		return "", true
	}
	return c.Host, true
}

// boundElsewhere is the origin the stored credential for s is bound to when
// that is not s's host, and "" for one bound there, unbound, or unreadable.
func boundElsewhere(v vaultStore, s authService) string {
	c, err := v.Get(s.Key)
	if err != nil || c.Host == "" || c.Host == transport.Origin(s.Host) {
		return ""
	}
	return c.Host
}

// --------------------------------------------------- export and import ---

func authExportRegistration() registration {
	const blurb = "write a passphrase-wrapped copy of the vault to a file"
	return registration{
		spec: Spec{
			Name: "export",
			Flags: []Flag{
				{Long: "--output", Short: "-o", Kind: String, Required: true,
					Help: "the file to write"},
			},
		},
		help: blurb,
		// Local rather than config: it writes a file the user named and
		// changes how nothing later behaves -- the same reading `fields
		// export -o` already has.
		writes: scopeLocal,
		group:  "auth",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runAuthExport)
		},
	}
}

func runAuthExport(env *Env, spec Spec, flags flagLookup, args []string) error {
	v, err := env.vault()
	if err != nil {
		return err
	}
	ex, ok := v.(interface {
		Export(string) ([]byte, error)
	})
	if !ok {
		return fmt.Errorf("this credential store cannot be exported")
	}
	path := flags.String("output")
	// There is no --passphrase flag for the same reason there is no --token
	// one, and the confirmation exists because a mistyped passphrase on an
	// export is only discovered on the machine that can no longer open it.
	pass, err := promptForPassphrase(env, "passphrase for the export: ")
	if err != nil {
		return err
	}
	again, err := promptForPassphrase(env, "passphrase again: ")
	if err != nil {
		return err
	}
	if pass != again {
		return fmt.Errorf("the two passphrases differ; nothing was written")
	}
	blob, err := ex.Export(pass)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, blob, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "wrote %s (%d bytes, passphrase-wrapped)\n", path, len(blob))
	return nil
}

func authImportRegistration() registration {
	const blurb = "merge a passphrase-wrapped export into this machine's vault"
	return registration{
		spec: Spec{
			Name: "import",
			Args: []Arg{{Name: "path", Help: "the file written by antler auth export"}},
		},
		help:   blurb,
		writes: scopeConfig,
		group:  "auth",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runAuthImport)
		},
	}
}

func runAuthImport(env *Env, spec Spec, flags flagLookup, args []string) error {
	v, err := env.vault()
	if err != nil {
		return err
	}
	im, ok := v.(interface {
		Import([]byte, string) ([]string, error)
	})
	if !ok {
		return fmt.Errorf("this credential store cannot be imported into")
	}
	blob, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}
	pass, err := promptForPassphrase(env, "passphrase for the export: ")
	if err != nil {
		return err
	}
	names, err := im.Import(blob, pass)
	if err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "merged %d credential(s) into the vault: %s\n",
		len(names), strings.Join(names, ", "))
	return nil
}

func promptForPassphrase(env *Env, prompt string) (string, error) {
	stdin, ok := env.Stdin.(*os.File)
	if !ok {
		stdin = os.Stdin
	}
	return term.ReadSecret(stdin, env.Stdout, prompt)
}

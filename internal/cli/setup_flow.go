package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/internal/write"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The wizard's add flow (D3 as amended), shared by the first run, the menu's
// "Add a workspace" and "Start from an example". It only asks: every answer
// becomes the same setup.New workspace `antler setup add` builds, checked by
// the same validateWorkspaceProfile, shown as the same summary, and written
// through the same gate -- after one preview and one yes, and not a byte
// before it (the anti-goal). A token typed here is held in memory, signed in
// with, and stored in the vault only on that yes (A8).

// How many of each listing the sign-in reads: the first page, best-effort
// (the naming call: a count read from one page says "N+", never a total).
const (
	setupProjectsShown = 30
	setupReposShown    = 30
	setupSpacesCounted = 50
)

// productChoice is one of the first question's options: a product, and the
// host it is at when that is not a question (A2's github.com and gitlab.com).
type productChoice struct {
	p    setup.Product
	host string
}

func productChoices() []productChoice {
	return []productChoice{
		{setup.Jira, ""}, {setup.Confluence, ""}, {setup.GitHub, setup.GitHubHost},
		{setup.GitLab, setup.GitLabComHost}, {setup.GitLab, ""}, {setup.Bitbucket, ""},
	}
}

// setupUnsupportedNote is said under the first question (A2): the two that
// look like options and are not, named so nobody hunts for them.
const setupUnsupportedNote = "GitHub Enterprise Server and Bitbucket Cloud (bitbucket.org) are not supported yet."

// setupBuildsNextNote is said under the first question too, before the
// unsupported note: CI is the next question (C1), so a stranger who came for
// Jenkins finds it on no line here and would otherwise read it as one more
// thing antler does not connect. Jenkins alone is a workspace, and the empty
// answer is how one is chosen, which nothing else on screen says.
const setupBuildsNextNote = "Jenkins or GitHub Actions? The next question asks what runs your builds; for Jenkins alone, press Enter here."

// wizardDefaults is what an example offers the questions (A4): each
// placeholder is a value the person replaces. Its hosts are shown as hints
// and never as an answer Enter gives (see locate).
type wizardDefaults struct {
	name     string
	hosts    map[setup.Product]string
	project  string
	repos    []string
	products []productChoice
}

// defaultsFrom reads an example's model as the answers it suggests. Its
// GitHub is github.com, and a GitLab on gitlab.com is gitlab.com: neither is
// asked (A2), as the first question's own choices are not. Every other host
// is shown as a hint under the address question, a company's GitLab
// included.
//
// Only the answers are taken. The workspace written is setup.New's, as for
// any new one: the example's source names, its credential keys and its
// description ("an example to start from ... replace ...") are as much
// placeholders as its hosts, and a key such as atlassian-cloud-token kept
// for a second site would be refused as bound to the first.
func defaultsFrom(w *setup.Workspace) *wizardDefaults {
	d := &wizardDefaults{name: w.Name, hosts: map[setup.Product]string{}, project: w.JiraProject}
	for _, p := range w.Products() {
		for _, s := range w.Sources {
			if setup.ProductOf(s) != p {
				continue
			}
			d.hosts[p] = s.Host
			host := ""
			switch {
			case p == setup.GitHub:
				host = setup.GitHubHost
			case p == setup.GitLab && s.Host == setup.GitLabComHost:
				host = setup.GitLabComHost
			}
			d.products = append(d.products, productChoice{p, host})
			if repos, ok := w.Repos[string(p)]; ok && p.CodeHost() {
				for _, r := range repos {
					if p == setup.Bitbucket && w.BitbucketProject != "" {
						r = w.BitbucketProject + "/" + r
					}
					d.repos = append(d.repos, r)
				}
			}
		}
	}
	return d
}

// heldToken is one credential the person typed: the token in memory, never
// printed, stored only on the preview's yes.
type heldToken struct {
	svc     authService
	account string
	token   string
}

// signedIn is what one key's sign-in read, for the questions after it.
type signedIn struct {
	login    string
	projects []tracker.Project
	repos    []string
	// folders are the folders at a Jenkins' root, when foldersListed;
	// foldersErr is the first line of why the root could not be listed.
	folders       []string
	foldersListed bool
	foldersErr    string
}

// addFlow walks one workspace from what the person uses to a written,
// signed-in profile. start is nil for a new workspace, or an example's model
// whose values are offered as defaults (A4). After a write env.Cfg is
// assembled again, so the menu and a second add see the new workspace.
func (e *Env) addFlow(ctx context.Context, start *setup.Workspace) error {
	v, err := e.vault()
	if err != nil {
		return err
	}
	dir := config.UserProfileDir()
	if dir == "" {
		return errors.New("there is no config directory to write a workspace into")
	}
	out := e.Stdout
	var def *wizardDefaults
	var chosen []productChoice
	if start != nil {
		// An example's products are its answer to the first question; the
		// second is still asked (C7), as a first run asks it.
		def = defaultsFrom(start)
		if chosen, err = e.askBuilds(def.products); err != nil {
			return err
		}
	} else {
		if chosen, err = e.askProducts(); err != nil {
			return err
		}
	}

	// Steps 2 and 3: where each product is, and which deployment answers.
	picks, err := e.locateAll(ctx, chosen, def)
	if err != nil {
		return err
	}
	if len(picks) == 0 {
		fmt.Fprintln(out, "Nothing is left to connect, so nothing was written.")
		return nil
	}

	// Steps 4 and 5: one token per credential key, signed in with while it
	// is still only in memory. A key the vault already holds for its host is
	// kept and not asked for; one held for another host refuses here, before
	// a token is typed for nothing.
	provisional, err := setup.New(setup.SuggestName(picks[0].Host), picks, "", nil)
	if err != nil {
		return err
	}
	if _, _, err := e.credentialPlan(provisional, nil, nil); err != nil {
		return err
	}
	held, seen, err := e.askTokens(ctx, v, picks)
	if err != nil {
		return err
	}

	// Step 6: the project and the repositories, the organisation's own
	// defaults (A9).
	project, repos, err := e.askProjectAndRepos(picks, seen, def)
	if err != nil {
		return err
	}
	folders, err := e.askJenkinsFolders(picks, seen)
	if err != nil {
		return err
	}
	// C3: GitHub Actions reads with GitHub's token. One typed in this run is
	// still in memory, so it is tried on the first repository; a stored one
	// is never read to check it, and the preview names what it needs instead.
	actionsChecked := false
	if _, ok := pickOf(picks, setup.Actions); ok {
		if h, typed := held[setup.CredentialKey(setup.GitHubHost)]; typed && len(repos) > 0 {
			fmt.Fprintln(out, e.checkActions(ctx, h, repos[0]))
			actionsChecked = true
		}
	}

	// Step 7: the name, re-asked while it is taken (Review Focus 3).
	found, err := discoverWarning(e)
	if err != nil {
		return err
	}
	suggest := setup.SuggestName(picks[0].Host)
	if def != nil && def.name != "" {
		suggest = def.name
	}
	name, err := e.askName(found, dir, suggest, picks)
	if err != nil {
		return err
	}

	// Step 8: the preview, and the one yes.
	return e.previewAndWrite(v, found, dir, name, picks, project, repos, folders, held, actionsChecked)
}

// askProducts is the first two questions (A1, C1): what the person uses, then
// what runs their builds. Both are asked again while the answers are not one
// workspace. A product twice or two code hosts is said before the builds are
// asked about, since no answer there mends it; nothing chosen at all is said
// after, since Jenkins alone is a workspace.
func (e *Env) askProducts() ([]productChoice, error) {
	all := productChoices()
	for range 3 {
		picked, err := e.askManyNoted(setupProductsQuestion, setupProductOptions(), setupBuildsNextNote+"\n"+setupUnsupportedNote)
		if err != nil {
			return nil, err
		}
		var chosen []productChoice
		var products []setup.Product
		twice := ""
		for _, i := range picked {
			c := all[i]
			for _, p := range products {
				if p == c.p {
					twice = c.p.Name()
				}
			}
			chosen = append(chosen, c)
			products = append(products, c.p)
		}
		if twice != "" {
			fmt.Fprintf(e.Stdout, "  a workspace has one %s; add a second workspace for the other\n", twice)
			continue
		}
		if len(products) > 0 {
			if _, err := setup.Roles(products); err != nil {
				fmt.Fprintf(e.Stdout, "  %s\n", err)
				continue
			}
		}
		if chosen, err = e.askBuilds(chosen); err != nil {
			return nil, err
		}
		products = products[:0]
		for _, c := range chosen {
			products = append(products, c.p)
		}
		if _, err := setup.Roles(products); err != nil {
			fmt.Fprintf(e.Stdout, "  %s\n", err)
			continue
		}
		return chosen, nil
	}
	return nil, errNoAnswer("choice of products")
}

// askBuilds is C1's question: Jenkins, GitHub Actions where GitHub was
// chosen, or Enter for neither. The answer goes after the products, so GitHub
// is located before Actions is placed beside it. A CI already among them --
// an example's -- is left to the answer, not kept beside it: a workspace has
// one, and a person who answers neither connects none.
func (e *Env) askBuilds(chosen []productChoice) ([]productChoice, error) {
	var out []productChoice
	github := false
	for _, c := range chosen {
		if !c.p.IsCI() {
			out = append(out, c)
		}
		github = github || c.p == setup.GitHub
	}
	i, err := e.askChoiceOrNone(setupBuildsQuestion, setupBuildsOptions(github), "neither")
	if err != nil {
		return nil, err
	}
	switch i {
	case 0:
		out = append(out, productChoice{setup.Jenkins, ""})
	case 1:
		out = append(out, productChoice{setup.Actions, setup.GitHubHost})
	}
	return out, nil
}

// pickOf is p's pick, when p was picked.
func pickOf(picks []setup.Pick, p setup.Product) (setup.Pick, bool) {
	for _, pk := range picks {
		if pk.Product == p {
			return pk, true
		}
	}
	return setup.Pick{}, false
}

// locateAll is steps 2 and 3 for every chosen product. Confluence on the
// Cloud site Jira was just found on is used, not asked (D3 step 2), and one
// the person did not choose is offered, never added unasked. GitHub Actions is
// never located: it is GitHub's own host answering builds (C3), so it is
// placed beside GitHub, and left out when GitHub is.
func (e *Env) locateAll(ctx context.Context, chosen []productChoice, def *wizardDefaults) ([]setup.Pick, error) {
	out := e.Stdout
	confluenceChosen := false
	for _, c := range chosen {
		confluenceChosen = confluenceChosen || c.p == setup.Confluence
	}
	var picks []setup.Pick
	cloudSite := ""
	for _, c := range chosen {
		if c.p == setup.Actions {
			if _, ok := pickOf(picks, setup.GitHub); !ok {
				fmt.Fprintln(out, "  GitHub Actions is left out with GitHub.")
				continue
			}
			picks = append(picks, setup.Pick{Product: setup.Actions, Host: setup.GitHubHost, Contract: setup.ActionsContract})
			continue
		}
		if c.p == setup.Confluence && cloudSite != "" {
			fmt.Fprintf(out, "  Confluence answers on %s too, so it is connected there.\n", render.Line(cloudSite))
			picks = append(picks, setup.Pick{Product: setup.Confluence, Host: cloudSite, Contract: "confluence-cloud"})
			continue
		}
		defHost := ""
		if def != nil {
			defHost = def.hosts[c.p]
		}
		pk, d, ok, err := e.locate(ctx, c, defHost, "")
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		picks = append(picks, pk)
		if pk.Product != setup.Jira || !d.ConfluenceOnSite {
			continue
		}
		cloudSite = pk.Host
		if !confluenceChosen {
			yes, err := e.askYes(fmt.Sprintf("Confluence answers on %s too. Add it?", render.Line(pk.Host)), true)
			if err != nil {
				return nil, err
			}
			if yes {
				picks = append(picks, setup.Pick{Product: setup.Confluence, Host: pk.Host, Contract: "confluence-cloud"})
			}
		}
	}
	return picks, nil
}

// locate asks one product's address -- none for github.com and gitlab.com
// (A2) -- and detects it. Jira and Confluence found are their contract;
// detection that cannot tell asks Cloud or own server rather than guessing;
// a host that is not that product, not an API, or not answering is said and
// the address asked again, three times in all, then the product is left
// out with a sentence. A code host or Jenkins has one contract, so one
// detection does not confirm is the person's to connect anyway. ok is false
// for a product left out.
//
// current is the host an edit (the menu's "an address") is changing, "" for
// a new product. Enter keeps it -- nothing asked of any server, nothing
// written -- unless it is an example's placeholder, which is only a hint as an
// example's hosts are; an edit that ends with the address as it was says so,
// rather than that the product was left out.
func (e *Env) locate(ctx context.Context, c productChoice, def, current string) (setup.Pick, setup.Detection, bool, error) {
	out := e.Stdout
	p := c.p
	keep := ""
	if current != "" && !setup.IsPlaceholderHost(current) {
		keep = current
	}
	for range 3 {
		host := c.host
		if host == "" {
			// An example's host is only a hint (e.g. ...), never the answer
			// Enter gives: it is a placeholder, and for the Cloud example a
			// stranger's real site would be probed and then sent the token.
			hint := "as in your browser"
			if def != "" && keep == "" {
				hint += ", e.g. " + render.Line(def)
			}
			addr, err := e.ask(fmt.Sprintf("Your %s address (%s)", p.Name(), hint), keep)
			if err != nil {
				return setup.Pick{}, setup.Detection{}, false, err
			}
			if addr == "" {
				fmt.Fprintln(out, "  an address, please: a host, a URL, or a link copied from the browser")
				continue
			}
			if host, err = setup.HostOf(p, addr); err != nil {
				fmt.Fprintf(out, "  %s\n", err)
				continue
			}
			if keep != "" && host == keep {
				fmt.Fprintf(out, "  %s's address is unchanged (%s).\n", p.Name(), render.Line(keep))
				return setup.Pick{}, setup.Detection{}, false, nil
			}
		}
		d := setup.Detect(ctx, p, host, e.prober())
		switch {
		case d.Outcome == setup.Found:
			fmt.Fprintf(out, "  %s at %s: %s\n", p.Name(), render.Line(host), render.Line(d.Phrase()))
			return setup.Pick{Product: p, Host: host, Contract: d.Contract}, d, true, nil
		case d.Outcome == setup.Ask && !p.SingleContract():
			fmt.Fprintf(out, "  %s at %s: %s\n", p.Name(), render.Line(host), render.Line(d.Why))
			i, err := e.askChoice(fmt.Sprintf("Is %s Atlassian Cloud or your company's own server?", render.Line(host)),
				[]string{"Atlassian Cloud", "Our own server"})
			if err != nil {
				return setup.Pick{}, d, false, err
			}
			contract, _ := setup.ContractFor(p, []string{"cloud", "dc"}[i])
			return setup.Pick{Product: p, Host: host, Contract: contract}, d, true, nil
		case p.SingleContract():
			fmt.Fprintf(out, "Could not confirm %s answers at %s: %s.\n", p.Name(), render.Line(host), render.Line(d.Why))
			yes, err := e.askYes("Connect anyway?", false)
			if err != nil {
				return setup.Pick{}, d, false, err
			}
			if yes {
				contract, _ := setup.ContractFor(p, "")
				return setup.Pick{Product: p, Host: host, Contract: contract}, d, true, nil
			}
		default:
			fmt.Fprintf(out, "  %s at %s: %s (%s)\n", p.Name(), render.Line(host), render.Line(d.Phrase()), render.Line(d.Why))
		}
		if c.host != "" {
			// No address to ask again: the host is the product's own.
			break
		}
	}
	if current != "" {
		fmt.Fprintf(out, "  %s's address is unchanged.\n", p.Name())
		return setup.Pick{}, setup.Detection{}, false, nil
	}
	fmt.Fprintf(out, "  %s is left out; add it later from antler setup's menu.\n", p.Name())
	return setup.Pick{}, setup.Detection{}, false, nil
}

// askTokens is steps 4 and 5: per credential key, the email where the scheme
// needs one, the token with echo off, and a sign-in with it held in memory.
// A refused token is one sentence and another try (D3 step 4); Enter at
// either prompt skips that key, said, leaving it for `antler auth add`.
func (e *Env) askTokens(ctx context.Context, v vaultStore, picks []setup.Pick) (map[string]heldToken, map[string]signedIn, error) {
	out := e.Stdout
	held := map[string]heldToken{}
	seen := map[string]signedIn{}
	var keys []string
	byKey := map[string][]setup.Pick{}
	for _, pk := range picks {
		k := setup.CredentialKey(pk.Host)
		if _, ok := byKey[k]; !ok {
			keys = append(keys, k)
		}
		byKey[k] = append(byKey[k], pk)
	}
	for _, key := range keys {
		first := byKey[key][0]
		deployment, _ := contractDeployment(first.Contract)
		// The host is the label: a source's name is the model's word (D2),
		// and the workspace has no name yet.
		svc := authService{Source: first.Host, Kind: string(first.Product), Host: first.Host, Deployment: deployment, Key: key}
		// Typed from an example's hint, an address can be its placeholder
		// (I1): no token is asked for it, and the summary's next step is the
		// edit that replaces it, under the name this workspace has by then.
		if setup.IsPlaceholderHost(first.Host) {
			fmt.Fprintf(out, "\n  %s is the example's placeholder, not your server, so no token is asked for it.\n", render.Line(first.Host))
			continue
		}
		origin := transport.Origin(first.Host)
		if h, ok := vaultHolds(v, key); ok && (h == origin || (h == "" && v.Inherits(key, first.Host))) {
			fmt.Fprintf(out, "\nThe token for %s is already stored (%s), and is kept.\n", render.Line(first.Host), key)
			continue
		}
		fmt.Fprintln(out)
		printServiceHeader(e, svc)
		// C4: Actions sends this same token, so what it needs is said before
		// the token is typed, while it can still be issued with it.
		if _, ok := pickOf(byKey[key], setup.Actions); ok {
			fmt.Fprintln(out, "  GitHub Actions reads with this token too: give it Actions (read), Contents (read), Pull requests (read) "+
				"and Metadata (read) on the repositories antler covers; Actions (write) only for re-run, dispatch and cancel")
		}
		account, err := accountFor(e, v, svc, "")
		if errors.Is(err, errNothingEntered) {
			fmt.Fprintf(out, "  skipped, %s\n", skipReason(err))
			continue
		}
		if err != nil {
			return nil, nil, setupStopped(err)
		}
		src := setup.Source{Name: first.Host, Kind: svc.Kind, Host: first.Host, CredentialKey: key, Contract: first.Contract}
		tok := ""
		for {
			if tok == "" {
				t, err := promptForToken(e, svc)
				if errors.Is(err, errNothingEntered) {
					fmt.Fprintln(out, "  skipped, nothing entered")
					break
				}
				if err != nil {
					return nil, nil, setupStopped(err)
				}
				tok = t
			}
			s, line, err := e.signIn(ctx, src, credentialFor(svc, account, tok), byKey[key])
			if err == nil {
				fmt.Fprintln(out, line)
				held[key] = heldToken{svc: svc, account: account, token: tok}
				seen[key] = s
				break
			}
			// A token the server refused is asked for again; a server
			// that could not be asked is asked again with the same token,
			// since nothing says the token is wrong.
			refused := tokenRefused(err)
			fmt.Fprintf(out, "  %s\n", signInRefusal(first.Host, err))
			question := "Try again?"
			if refused {
				question = "Try another token?"
			}
			again, err := e.askYes(question, true)
			if err != nil {
				return nil, nil, err
			}
			if !again {
				// Only a token that signed in is stored: one that could not
				// be checked is left for antler auth add, as a skip is.
				fmt.Fprintf(out, "  skipped: no token for %s will be stored\n", render.Line(first.Host))
				break
			}
			if refused {
				tok = ""
			}
		}
	}
	return held, seen, nil
}

// skipReason is errNothingEntered's reason in words, as auth setup says it.
func skipReason(err error) string {
	if err == errNothingEntered {
		return "nothing entered"
	}
	return strings.TrimSuffix(err.Error(), ": "+errNothingEntered.Error())
}

// tokenRefused is whether a failed sign-in was the server refusing the
// token, rather than not answering as its API.
func tokenRefused(err error) bool {
	return errors.Is(err, transport.ErrBadToken) || transport.StatusOf(err) == 403
}

// signInRefusal is a failed sign-in in one sentence: a token the server
// refused, or a server that could not be asked.
func signInRefusal(host string, err error) string {
	first := render.Line(firstLine(err.Error()))
	if tokenRefused(err) {
		return fmt.Sprintf("✗ %s did not accept that token: %s", render.Line(host), first)
	}
	return fmt.Sprintf("✗ could not sign in to %s: %s", render.Line(host), first)
}

// signIn asks src's server who cred authenticates as, with the token still
// only in memory (A8), on the identify `antler auth test` and whoami use; then
// reads the counts the "✓ Signed in as" line reports, best-effort: a listing
// that fails drops its count, never the sign-in. Jira's projects, GitHub's
// repositories and the folders at a Jenkins' root are kept for the questions
// after it.
func (e *Env) signIn(ctx context.Context, src setup.Source, cred transport.Credential, picks []setup.Pick) (signedIn, string, error) {
	var s signedIn
	t := setupTarget(src)
	c, err := e.newHeldClient(t, cred)
	if err != nil {
		return s, "", err
	}
	login, display, err := identify(ctx, c, t)
	if err != nil {
		return s, "", err
	}
	s.login = login
	line := "✓ Signed in as " + render.Line(display)
	for _, pk := range picks {
		ct, ok := pkgclient.ContractByID(pk.Contract)
		if !ok {
			continue
		}
		deps := pkgclient.Deps{Client: c, Contract: ct, Source: config.Source{
			Name: src.Name, Kind: string(pk.Product), Host: pk.Host, CredentialKey: src.CredentialKey, Contract: pk.Contract,
		}}
		switch {
		case pk.Product == setup.Jira && ct.Issues != nil:
			if pl, ok := ct.Issues(deps).(tracker.ProjectLister); ok {
				if projects, more, err := pl.Projects(ctx, setupProjectsShown); err == nil {
					s.projects = projects
					line += " · Jira: " + counted(len(projects), more, "project")
				}
			}
		case pk.Product == setup.Confluence && ct.Wiki != nil:
			if spaces, err := ct.Wiki(deps).Spaces(ctx, setupSpacesCounted); err == nil {
				line += " · Confluence: " + counted(len(spaces), len(spaces) >= setupSpacesCounted, "space")
			}
		case pk.Product == setup.GitHub && ct.Code != nil:
			if repos, err := ct.Code(deps).Repos(ctx, login, setupReposShown); err == nil {
				for _, r := range repos {
					s.repos = append(s.repos, r.Ref.String())
				}
			}
		case pk.Product == setup.Jenkins && ciAdapters[pk.Contract].CI != nil:
			// One listing of the root and nothing under it (the anti-goal):
			// jenkins.folders names top-level folders only. A listing that
			// fails keeps its reason, which the folder question says before
			// it asks for names instead.
			jobs, err := ciAdapters[pk.Contract].CI(adapterDeps{Deps: deps}).Jobs(ctx, nil)
			if err != nil {
				s.foldersErr = firstLine(err.Error())
				break
			}
			s.foldersListed = true
			for _, j := range jobs {
				if j.Kind == "folder" {
					s.folders = append(s.folders, j.Path[len(j.Path)-1])
				}
			}
			line += " · Jenkins: " + counted(len(s.folders), false, "folder")
		}
	}
	return s, line, nil
}

// setupTarget is a setup source as a loaded source's target is built
// (pkg/client.Target): its contract decides the deployment and the base
// path, never its host.
func setupTarget(src setup.Source) config.Target {
	t := config.Target{Name: src.Name, Kind: src.Kind, Host: src.Host, CredentialKey: src.CredentialKey, Public: src.Public}
	if ct, ok := pkgclient.ContractByID(src.Contract); ok {
		t.Deployment, t.Contract, t.BasePath = ct.Deployment, ct.ID, ct.BasePath
	}
	return t
}

// counted is "1 project", "3 projects" or "30+ projects".
func counted(n int, more bool, what string) string {
	plus := ""
	if more {
		plus = "+"
	}
	if n == 1 && !more {
		return "1 " + what
	}
	return fmt.Sprintf("%d%s %ss", n, plus, what)
}

var projectKey = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*$`)

// askProjectAndRepos is step 6: the Jira project, offered by number when the
// sign-in listed some, and the code host's repositories, offered by number
// from GitHub's signed-in account. An example's values are the defaults;
// "-" clears one.
func (e *Env) askProjectAndRepos(picks []setup.Pick, seen map[string]signedIn, def *wizardDefaults) (string, []string, error) {
	var project string
	var repos []string
	for _, pk := range picks {
		s := seen[setup.CredentialKey(pk.Host)]
		var err error
		switch {
		case pk.Product == setup.Jira:
			d := ""
			if def != nil {
				d = def.project
			}
			if project, err = e.askProject(s.projects, d); err != nil {
				return "", nil, err
			}
		case pk.Product.CodeHost():
			var d []string
			if def != nil {
				d = def.repos
			}
			if repos, err = e.askRepos(pk, picks, s.repos, d); err != nil {
				return "", nil, err
			}
		}
	}
	return project, repos, nil
}

func (e *Env) askProject(listed []tracker.Project, def string) (string, error) {
	out := e.Stdout
	how := "a key"
	if len(listed) > 0 {
		for i, p := range listed {
			fmt.Fprintf(out, "  %d) %s  %s\n", i+1, render.Line(p.Key), render.Line(p.Name))
		}
		how = "a number, a key"
	}
	prompt := fmt.Sprintf("Which Jira project do you mostly work in? (%s, or Enter to skip)", how)
	if def != "" {
		prompt = fmt.Sprintf("Which Jira project do you mostly work in? (%s, - for none, or Enter to keep it)", how)
	}
	for range 3 {
		got, err := e.ask(prompt, def)
		if err != nil {
			return "", err
		}
		switch {
		case got == "" || got == "-":
			return "", nil
		case len(listed) > 0 && isNumber(got):
			if n, _ := strconv.Atoi(got); n >= 1 && n <= len(listed) {
				return listed[n-1].Key, nil
			}
			fmt.Fprintf(out, "  a number from 1 to %d, or a key\n", len(listed))
		case projectKey.MatchString(got):
			return strings.ToUpper(got), nil
		default:
			fmt.Fprintln(out, "  a project key is letters and digits, such as ABC")
		}
	}
	return "", errNoAnswer("project key")
}

func isNumber(s string) bool {
	_, err := strconv.Atoi(s)
	return err == nil
}

// askRepos asks the code host's repositories, checked as setup add checks
// them -- a path setup.New refuses is said and asked again.
func (e *Env) askRepos(code setup.Pick, picks []setup.Pick, listed, def []string) ([]string, error) {
	out := e.Stdout
	form := repoForms[string(code.Product)]
	how := form
	if len(listed) > 0 {
		for i, r := range listed {
			fmt.Fprintf(out, "  %d) %s\n", i+1, render.Line(r))
		}
		how = "numbers or " + form
	}
	// On GitHub and GitLab both roles read the repositories, so skipping is a
	// workspace whose first commands have nothing to read (I2): said here,
	// before the Enter that does it.
	skip := "Enter to skip"
	if code.Product == setup.GitHub || code.Product == setup.GitLab {
		skip = "Enter to skip, which leaves antler mine and antler pr list nothing to read"
	}
	prompt := fmt.Sprintf("Which repositories should antler cover? (%s, separated by spaces; %s)", how, skip)
	shown := strings.Join(def, " ")
	if shown != "" {
		prompt = fmt.Sprintf("Which repositories should antler cover? (%s, separated by spaces; - for none, or Enter to keep them)", how)
	}
	for range 3 {
		got, err := e.ask(prompt, shown)
		if err != nil {
			return nil, err
		}
		if got == "" || got == "-" {
			return nil, nil
		}
		var repos []string
		bad := ""
		for _, f := range strings.FieldsFunc(got, func(r rune) bool { return r == ' ' || r == ',' || r == '\t' }) {
			if n, err := strconv.Atoi(f); err == nil {
				if n < 1 || n > len(listed) {
					bad = fmt.Sprintf("%d is not one of the numbers listed", n)
					break
				}
				f = listed[n-1]
			}
			repos = append(repos, f)
		}
		if bad == "" {
			_, err := setup.New("check", picks, "", repos)
			if err == nil {
				return repos, nil
			}
			bad = err.Error()
		}
		fmt.Fprintf(out, "  %s\n", bad)
	}
	return nil, errNoAnswer("list of repositories")
}

// askJenkinsFolders is step 6 for Jenkins (C2.4): the folders its root holds,
// offered by number when the sign-in listed them and typed otherwise. A root
// the sign-in found no folder in is said, and nothing asked: a typed name
// could only be one the server does not have.
func (e *Env) askJenkinsFolders(picks []setup.Pick, seen map[string]signedIn) ([]string, error) {
	pk, ok := pickOf(picks, setup.Jenkins)
	if !ok {
		return nil, nil
	}
	s := seen[setup.CredentialKey(pk.Host)]
	if s.foldersListed && len(s.folders) == 0 {
		fmt.Fprintf(e.Stdout, "  Jenkins at %s has no folders at its root, so none is set; list its jobs with antler ci jobs --all\n",
			render.Line(pk.Host))
		return nil, nil
	}
	return e.askFolders(s.folders, nil, s.foldersErr)
}

// askFolders asks the Jenkins folders antler lists: numbers from listed, or
// names. Names are split on commas alone, since a folder's name may hold a
// space, and each is written exactly as typed or listed. def is the folders
// a workspace has, which Enter keeps and "-" clears; with none, Enter and "-"
// are both no folders. why, when the listing failed, is said first.
func (e *Env) askFolders(listed, def []string, why string) ([]string, error) {
	out := e.Stdout
	if why != "" {
		fmt.Fprintf(out, "  could not list Jenkins' folders (%s); type their names instead\n", render.Line(why))
	}
	how := "names"
	if len(listed) > 0 {
		for i, f := range listed {
			fmt.Fprintf(out, "  %d) %s\n", i+1, render.Line(f))
		}
		how = "numbers or names"
	}
	prompt := fmt.Sprintf("Which Jenkins folders should antler list? (%s, separated by commas; Enter to skip)", how)
	shown := strings.Join(def, ", ")
	if len(def) > 0 {
		prompt = fmt.Sprintf("Which Jenkins folders should antler list? (%s, separated by commas; - for none, or Enter to keep them)", how)
	}
	for range 3 {
		got, err := e.ask(prompt, shown)
		if err != nil {
			return nil, err
		}
		switch {
		case len(def) > 0 && got == shown:
			// Kept as they were, not split again: a name may hold a comma.
			return def, nil
		case got == "", got == "-" && len(def) == 0:
			return nil, nil
		case got == "-":
			return []string{}, nil
		}
		var folders []string
		bad := ""
		for _, f := range strings.Split(got, ",") {
			f = strings.TrimSpace(f)
			if f == "" {
				continue
			}
			if n, err := strconv.Atoi(f); err == nil && len(listed) > 0 {
				if n < 1 || n > len(listed) {
					bad = fmt.Sprintf("%d is not one of the numbers listed", n)
					break
				}
				f = listed[n-1]
			}
			folders = append(folders, f)
		}
		if bad == "" {
			// Checked by the rule the write applies, on a workspace that has
			// a Jenkins to hold them.
			check := &setup.Workspace{Name: "check", Sources: []setup.Source{{Kind: string(setup.Jenkins)}}}
			err := check.SetFolders(folders)
			if err == nil {
				return folders, nil
			}
			bad = err.Error()
		}
		fmt.Fprintf(out, "  %s\n", bad)
	}
	return nil, errNoAnswer("list of Jenkins folders")
}

// checkActions reads repo's workflows with h, the GitHub token typed in this
// run and still only in memory, as GitHub Actions will read them (C3). It
// returns the line to say either way: a check never blocks the write, since
// the token signed in already and can be widened later without setup.
func (e *Env) checkActions(ctx context.Context, h heldToken, repo string) string {
	src := setup.Source{Name: h.svc.Source, Kind: h.svc.Kind, Host: h.svc.Host, CredentialKey: h.svc.Key, Contract: setup.ActionsContract}
	t := setupTarget(src)
	c, err := e.newHeldClient(t, credentialFor(h.svc, h.account, h.token))
	if err == nil {
		ct, _ := pkgclient.ContractByID(setup.ActionsContract)
		deps := pkgclient.Deps{Client: c, Contract: ct, Source: config.Source{
			Name: src.Name, Kind: src.Kind, Host: src.Host, CredentialKey: src.CredentialKey, Contract: src.Contract,
		}}
		owner, name, _ := strings.Cut(repo, "/")
		var jobs []ci.Job
		jobs, err = ciAdapters[setup.ActionsContract].CI(adapterDeps{Deps: deps}).Jobs(ctx, ci.JobPath{owner, name})
		if err == nil {
			return fmt.Sprintf("✓ GitHub Actions: %s in %s", counted(len(jobs), false, "workflow"), render.Line(repo))
		}
	}
	// The server's answer ends this sentence, so its own full stop is dropped.
	why := strings.TrimSuffix(firstLine(err.Error()), ".")
	return fmt.Sprintf("! GitHub Actions could not read %s's workflows: %s. The GitHub token needs Actions: read and Contents: read "+
		"(https://github.com/settings/tokens); GitHub Actions is connected anyway.", render.Line(repo), render.Line(why))
}

// askName is step 7: the workspace's name, its suggestion the site's (or the
// example's). A name any installed document uses -- as a profile, an
// organisation, a source or a project, the sources this workspace would
// declare included -- is said and asked again, never suffixed: a suffixed
// name is one the person did not choose.
func (e *Env) askName(found *config.Discovery, dir, suggest string, picks []setup.Pick) (string, error) {
	out := e.Stdout
	for range 3 {
		name, err := e.ask("Name this workspace", suggest)
		if err != nil {
			return "", err
		}
		if err := checkProfileName(name); err != nil {
			fmt.Fprintf(out, "  %s\n", err)
			continue
		}
		names := []string{name}
		for _, pk := range picks {
			names = append(names, setup.SourceName(name, pk.Product))
		}
		taken := ""
		for _, n := range names {
			if what, file, used := nameInUse(found, n); used {
				taken = fmt.Sprintf("%q is already used by %s in %s; pick another name.", n, what, config.ShowValue(render.Tilde(file)))
				break
			}
		}
		if dest := filepath.Join(dir, name+".json"); taken == "" && fileExists(dest) {
			taken = fmt.Sprintf("%q is already used by %s; pick another name.", name, render.Tilde(dest))
		}
		if taken != "" {
			fmt.Fprintf(out, "  %s\n", taken)
			continue
		}
		return name, nil
	}
	return "", errNoAnswer("name that is free")
}

// wizardGate is the gate for a write the person has just said yes to at the
// wizard's own preview. The wizard's door refuses without a terminal, and
// "Write these?" is the question Confirm would have asked, so the answer is
// given as --yes gives it; Confirm still mints the Approval and write.Local
// still requires it, so the wizard writes through the funnel every flag
// command does. The summary Confirm prints again goes nowhere: it has just
// been shown.
func wizardGate() write.Gate {
	return write.Gate{Yes: true, StdinIsTTY: true, Stdout: io.Discard}
}

// previewAndWrite is steps 8 and 9: the workspace as setup add would write
// it, the summary, the tokens it would store, and one yes -- then the
// profile and (for the first workspace) defaultOrganisation through the
// setup engine, and each held token through auth add's storeCredential.
// actionsChecked is whether GitHub Actions' check was said already; when it
// was not, the preview says what GitHub's token needs for it.
func (e *Env) previewAndWrite(v vaultStore, found *config.Discovery, dir, name string, picks []setup.Pick,
	project string, repos, folders []string, held map[string]heldToken, actionsChecked bool) error {
	out := e.Stdout
	w, err := setup.New(name, picks, project, repos)
	if err != nil {
		return err
	}
	if err := w.SetFolders(folders); err != nil {
		return err
	}
	raw := w.Render()
	dest := filepath.Join(dir, name+".json")
	doc, err := validateWorkspaceProfile(raw, dest)
	if err != nil {
		return err
	}
	notes, next, err := e.credentialPlan(w, nil, nil)
	if err != nil {
		return err
	}
	// A key typed here is stored by this write, so it is not a next step.
	var later []string
	for _, n := range next {
		stored := false
		for _, s := range w.Sources {
			if _, ok := held[s.CredentialKey]; ok && n == authAddLine(s, false) {
				stored = true
			}
		}
		if !stored {
			later = append(later, n)
		}
	}
	if n := noRepoNote(w); n != "" {
		notes = append(notes, n)
	}
	if n := actionsNote(w); n != "" && !actionsChecked {
		notes = append(notes, n)
	}
	// The default moves only on the first workspace (the anti-goal); the
	// menu's "Make default" is the way to move it after that.
	var defOrg *string
	if !anyOrganisation(found) {
		defOrg = &name
		if n := defaultProjectNote(); n != "" {
			notes = append(notes, n)
		}
	}
	c := setupChange{Title: "SETUP ADD " + name, ProfilePath: dest, Profile: raw, Default: defOrg, Notes: notes, Next: later}
	summary := c.summary(doc)
	var stores []heldToken
	for _, s := range w.Sources {
		if h, ok := held[s.CredentialKey]; ok {
			delete(held, s.CredentialKey)
			stores = append(stores, h)
			summary += fmt.Sprintf("\n  store   the token for %s in the vault (%s)", render.Line(h.svc.Host), h.svc.Key)
		}
	}
	fmt.Fprintf(out, "\n%s\n", summary)
	yes, err := e.askYes("Write these?", false)
	if err != nil {
		return err
	}
	if !yes {
		fmt.Fprintln(out, "nothing was written")
		return nil
	}
	g := wizardGate()
	a, err := e.writeSetupChange(g, c, doc)
	if err != nil {
		return err
	}
	if err := write.Local(a, g, func() error {
		for _, h := range stores {
			if err := storeCredential(e, v, h.svc, h.account, h.token); err != nil {
				return fmt.Errorf("%s was written, but its token was not stored: %w; store it with antler auth add %s",
					render.Tilde(dest), err, h.svc.Key)
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := e.reassemble(); err != nil {
		return err
	}
	// D7: offered, never assumed, and never run -- the plugin's own
	// install is the person's, through Claude Code. Not to somebody who
	// has it already (phase 3 review M5).
	if _, err := exec.LookPath("claude"); err == nil && !claudePluginInstalled() {
		fmt.Fprintln(out, `Claude Code: antler is also a Claude Code plugin; README's "With Claude Code" says how to add it.`)
	}
	for _, l := range tryLines(w, defOrg != nil) {
		fmt.Fprintln(out, l)
	}
	return nil
}

// claudePluginInstalled is whether Claude Code's own bookkeeping lists the
// antler plugin as installed: a key `antler` or `antler@<marketplace>` in
// installed_plugins.json under $CLAUDE_PLUGINS_DIR, else ~/.claude/plugins --
// the file and the override install.sh and doctor.sh read. Read, never asked
// of `claude`: `claude plugin list` may reach a marketplace, and setup runs
// no program it does not need. The file carries no contract, so anything
// that cannot be read is "not installed": what this gates is an offer, and
// one made to somebody who has the plugin costs a line.
func claudePluginInstalled() bool {
	dir := os.Getenv("CLAUDE_PLUGINS_DIR")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return false
		}
		dir = filepath.Join(home, ".claude", "plugins")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "installed_plugins.json"))
	if err != nil {
		return false
	}
	var doc struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return false
	}
	for key := range doc.Plugins {
		if key == "antler" || strings.HasPrefix(key, "antler@") {
			return true
		}
	}
	return false
}

// reassemble reads the configuration again after a write, so what the
// wizard shows next is what is installed now.
func (e *Env) reassemble() error {
	c, err := config.Assemble(config.ResolveInput{})
	if err != nil {
		return err
	}
	e.Cfg = c
	return nil
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/internal/write"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// The menu (D8 as amended), for when something is installed: the workspaces
// first, from what is on this machine alone -- no server is asked until "t"
// is chosen, so a VPN that is down cannot stall it (a ruling) -- then one
// action at a time, each through the same engine as the flag commands and
// each after its own preview and yes, until q.

// workspaceRow is one installed organisation as the menu lists it.
type workspaceRow struct {
	org, profile, origin string
	isDefault            bool
	products, places     string
	tokens               string
	// sources are the organisation's role sources, one per credential key.
	sources []config.Source
}

// workspaceRows is every organisation installed anywhere antler reads, in
// name order, and the default when one is set.
func (e *Env) workspaceRows() ([]workspaceRow, string) {
	def := ""
	if c, err := config.Load(config.Path()); err == nil {
		def = c.DefaultOrganisation
	}
	cat := e.Cfg.Catalog
	if cat == nil {
		return nil, def
	}
	where := map[string]string{}
	if rows, err := authRows(e, true); err == nil {
		for _, r := range rows {
			where[r.Key] = r.Where
		}
	}
	var names []string
	for n, o := range cat.Organisations {
		if o.Declares() {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var rows []workspaceRow
	for _, n := range names {
		o := cat.Organisations[n]
		row := workspaceRow{org: n, origin: cat.Origin("organisation", n), isDefault: n == def}
		for _, d := range cat.Docs {
			if d.Origin == row.origin {
				row.profile = d.Name
			}
		}
		var products, places []string
		keys := map[string]bool{}
		stored, needed := 0, 0
		for _, r := range config.AllRoles {
			src, ok := cat.Sources[o.Roles[r]]
			if !ok {
				continue
			}
			products = appendOnce(products, productWord(src.Kind, src.Contract))
			places = appendOnce(places, placeWord(src))
			if src.CredentialKey == "" || keys[src.CredentialKey] {
				continue
			}
			keys[src.CredentialKey] = true
			row.sources = append(row.sources, src)
			needed++
			if w := where[src.CredentialKey]; w == "vault" || w == "legacy" {
				stored++
			}
		}
		row.products, row.places = strings.Join(products, ", "), strings.Join(places, ", ")
		switch {
		case needed == 0:
			row.tokens = "-"
		case stored == needed && needed == 1:
			row.tokens = "token stored"
		case stored == needed:
			row.tokens = "tokens stored"
		case stored == 0:
			row.tokens = "no token"
		default:
			row.tokens = fmt.Sprintf("%d of %d tokens stored", stored, needed)
		}
		rows = append(rows, row)
	}
	return rows, def
}

func appendOnce(list []string, s string) []string {
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

// productWord is a source's kind, and its contract, as the wizard says it
// (D2): GitHub's source on the Actions contract is GitHub Actions.
func productWord(kind, contract string) string {
	if p, err := setup.ParseProduct(string(setup.ProductOf(setup.Source{Kind: kind, Contract: contract}))); err == nil {
		return p.Name()
	}
	return kind
}

// placeWord is where a source is, in the menu's words.
func placeWord(src config.Source) string {
	switch {
	case src.Host == setup.GitHubHost:
		return "github.com"
	case src.Host == setup.GitLabComHost:
		return "gitlab.com"
	}
	if ct, _, err := pkgclient.ContractFor(src); err == nil && ct.Deployment == "cloud" {
		return "Cloud"
	}
	return "own server"
}

// printWorkspaces is the menu's first screen: state before any question.
func (e *Env) printWorkspaces(rows []workspaceRow, def string) {
	out := e.Stdout
	hasDefault := false
	for _, r := range rows {
		hasDefault = hasDefault || r.isDefault
	}
	fmt.Fprintln(out)
	if !hasDefault {
		fmt.Fprintln(out, "no default workspace")
	}
	fmt.Fprintln(out, "Workspaces")
	if len(rows) == 0 {
		fmt.Fprintln(out, "  (none installed)")
	}
	nameW, prodW, placeW := 0, 0, 0
	for _, r := range rows {
		nameW = max(nameW, len(r.org))
		prodW = max(prodW, len(r.products))
		placeW = max(placeW, len(r.places))
	}
	for _, r := range rows {
		mark := ""
		if r.isDefault {
			mark = "(default)"
		}
		fmt.Fprintf(out, "  %s\n", strings.TrimRight(fmt.Sprintf("%-*s  %-9s  %-*s  %-*s  %s",
			nameW, render.Line(r.org), mark, prodW, r.products, placeW, render.Line(r.places), r.tokens), " "))
	}
	fmt.Fprintln(out)
	fmt.Fprintln(out, "a) Add a workspace   x) Start from an example   i) Import a profile file")
	fmt.Fprintln(out, "e) Edit   d) Delete   f) Make default   t) Test sign-in   q) Quit")
}

// menu shows the workspaces and runs one action at a time until q. An action
// that is refused says why and comes back here; a read that ends the dialogue
// (Ctrl-D) or a question with no usable answer ends the menu.
func (e *Env) menu(ctx context.Context) error {
	out := e.Stdout
	for {
		rows, def := e.workspaceRows()
		e.printWorkspaces(rows, def)
		got, err := e.readLine("  choose: ")
		if err != nil {
			return setupStopped(err)
		}
		var act func() error
		switch strings.ToLower(strings.TrimSpace(got)) {
		case "q", "quit":
			return nil
		case "a":
			act = func() error { return e.addFlow(ctx, nil) }
		case "x":
			act = func() error { return e.menuExample(ctx) }
		case "i":
			act = e.menuImport
		case "e":
			act = func() error { return e.withWorkspace(rows, func(r workspaceRow) error { return e.menuEdit(ctx, r) }) }
		case "d":
			act = func() error {
				return e.withWorkspace(rows, func(r workspaceRow) error { return e.menuDelete(r, rows) })
			}
		case "f":
			act = func() error { return e.withWorkspace(rows, e.menuDefault) }
		case "t":
			act = func() error { return e.withWorkspace(rows, func(r workspaceRow) error { return e.menuTest(ctx, r) }) }
		case "rename":
			fmt.Fprintln(out, renameRefusal)
			continue
		default:
			fmt.Fprintln(out, "  one of the letters above, please")
			continue
		}
		if err := act(); err != nil {
			if stoppedSetup(err) {
				return err
			}
			fmt.Fprintf(out, "  %s\n", strings.ReplaceAll(err.Error(), "\n", "\n  "))
		}
	}
}

// renameRefusal is A14: an organisation's name is referenced from places
// antler cannot all find, so renaming one in place would orphan them
// silently.
const renameRefusal = "Renaming is a new workspace and a delete: antler would not find every clone pinned to the old name."

// stoppedSetup is whether err ends the wizard rather than one action: the
// input closed, or a question went unanswered three times.
func stoppedSetup(err error) bool {
	var na noAnswerError
	return errors.Is(err, io.EOF) || errors.As(err, &na)
}

// withWorkspace asks which workspace an action is for -- by number or by
// name -- and runs it; Enter goes back to the menu.
func (e *Env) withWorkspace(rows []workspaceRow, act func(workspaceRow) error) error {
	if len(rows) == 0 {
		return errors.New("no workspace is installed yet")
	}
	for i, r := range rows {
		fmt.Fprintf(e.Stdout, "  %d) %s\n", i+1, render.Line(r.org))
	}
	for range 3 {
		got, err := e.ask("Which workspace? (a number or a name, Enter to go back)", "")
		if err != nil {
			return err
		}
		if got == "" {
			return nil
		}
		if n, err := strconv.Atoi(got); err == nil && n >= 1 && n <= len(rows) {
			return act(rows[n-1])
		}
		for _, r := range rows {
			if r.org == got {
				return act(r)
			}
		}
		fmt.Fprintln(e.Stdout, "  a number or a name from the list, please")
	}
	return errNoAnswer("workspace")
}

// menuExample is A4's "Start from an example": an example read into the
// model in memory, its values offered as the add flow's answers.
func (e *Env) menuExample(ctx context.Context) error {
	dirs := exampleDirs()
	looked := exampleCandidates()
	if e.examplesDirForTest != "" {
		dirs, looked = []string{e.examplesDirForTest}, []string{e.examplesDirForTest}
	}
	files := examplesIn(dirs)
	if len(files) == 0 {
		shown := make([]string, len(looked))
		for i, d := range looked {
			shown[i] = render.Tilde(filepath.Clean(d))
		}
		return fmt.Errorf("No examples found beside this antler (looked in %s).", strings.Join(shown, " and "))
	}
	names := make([]string, len(files))
	for i, f := range files {
		names[i] = f.name
	}
	i, err := e.askChoice("Start from which example?", names)
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(files[i].path)
	if err != nil {
		return err
	}
	w, err := setup.FromProfile(raw)
	if err != nil {
		return fmt.Errorf("%s: %w", files[i].name, err)
	}
	return e.addFlow(ctx, w)
}

// menuImport is D5's "Import a profile file": what the file declares shown
// first -- its name, organisations, and each source's host, where a token
// stored for it would go -- then profile import's own validation and write.
func (e *Env) menuImport() error {
	out := e.Stdout
	path, err := e.ask("Path to the profile file (Enter to go back)", "")
	if err != nil || path == "" {
		return err
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			path = filepath.Join(home, rest)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	d, err := config.ParseProfile(raw, path)
	if err != nil {
		return err
	}
	orgs := make([]string, 0, len(d.Organisations))
	for n := range d.Organisations {
		orgs = append(orgs, render.Line(n))
	}
	sort.Strings(orgs)
	fmt.Fprintf(out, "%s: profile %q, organisations %s\n", render.Tilde(path), render.Line(d.Name), strings.Join(orgs, ", "))
	srcs := make([]string, 0, len(d.Sources))
	for n := range d.Sources {
		srcs = append(srcs, n)
	}
	sort.Strings(srcs)
	for _, n := range srcs {
		s := d.Sources[n]
		fmt.Fprintf(out, "  %s  %s  %s\n", render.Line(n), render.Line(s.Kind), render.Line(s.Host))
	}
	// The file it writes, where profile import puts it, in the words every
	// other preview uses (the anti-goal: each file and each key, shown first).
	if dir := config.UserProfileDir(); dir != "" && checkProfileName(d.Name) == nil {
		dest := filepath.Join(dir, d.Name+".json")
		what := "new profile"
		if fileExists(dest) {
			what = "replaces profile"
		}
		fmt.Fprintf(out, "  write   %s  (%s %q)\n", render.Tilde(dest), what, render.Line(d.Name))
	}
	yes, err := e.askYes("Install it?", false)
	if err != nil || !yes {
		if err == nil {
			fmt.Fprintln(out, "nothing was written")
		}
		return err
	}
	if err := runProfileImport(e, Spec{}, flagLookup{}, []string{path}); err != nil {
		return err
	}
	return e.reassemble()
}

// menuEdit is D8's Edit, on a workspace setup can read back without loss:
// one change at a time, shown, and written on its yes. A profile from
// elsewhere, or one setup cannot hold, gets the flag command's refusal.
func (e *Env) menuEdit(ctx context.Context, r workspaceRow) error {
	path, err := userProfileFile(r.profile, "edit")
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	w, err := setup.Editable(raw)
	if err != nil {
		return notEditableRefusal(r.profile, err)
	}
	before := map[string]setup.Source{}
	for _, s := range w.Sources {
		before[s.Name] = s
	}
	change, err := e.askChange(ctx, w)
	if err != nil || change == nil {
		return err
	}
	dropNote := jenkinsDropNote(w, *change)
	if err := w.Apply(*change); err != nil {
		return err
	}
	next := w.Render()
	if sameDocument(raw, next) {
		fmt.Fprintf(e.Stdout, "nothing to change: %s already says so\n", render.Line(r.profile))
		return nil
	}
	doc, err := validateWorkspaceProfile(next, path)
	if err != nil {
		return err
	}
	var notes []string
	if old, err := config.ParseProfile(raw, path); err == nil {
		notes = movedHosts(old, doc)
	}
	credNotes, nextSteps, err := e.credentialPlan(w, before, nil)
	if err != nil {
		return err
	}
	if len(change.Set) > 0 && change.Set[0].Product == setup.Actions {
		notes = append(notes, actionsNote(w))
	}
	if dropNote != "" {
		notes = append(notes, dropNote)
	}
	return e.previewThenWrite(setupChange{
		Title: "SETUP EDIT " + r.profile, ProfilePath: path, Profile: next,
		Notes: append(notes, credNotes...), Next: nextSteps,
	}, doc, "Write these?", nil)
}

// askChange is the one change an edit makes. A rename is not one of them
// (A14), and is said when asked for.
func (e *Env) askChange(ctx context.Context, w *setup.Workspace) (*setup.Change, error) {
	out := e.Stdout
	present := w.Products()
	e.printOptions("Change which?", []string{"an address", "add a product", "drop a product", "the Jira project", "the repositories", "the Jenkins folders"})
	n := 0
	for range 3 {
		got, err := e.ask("  number (Enter to go back)", "")
		if err != nil {
			return nil, err
		}
		if got == "" {
			return nil, nil
		}
		if strings.EqualFold(got, "rename") {
			fmt.Fprintln(out, renameRefusal)
			return nil, nil
		}
		if k, err := strconv.Atoi(got); err == nil && k >= 1 && k <= 6 {
			n = k
			break
		}
		fmt.Fprintln(out, "  a number from 1 to 6, please")
	}
	if n == 0 {
		return nil, errNoAnswer("number")
	}
	var c setup.Change
	switch n {
	case 1:
		// github.com is the only GitHub (A2), and Actions is GitHub's own: neither
		// has an address to change.
		var movable []setup.Product
		for _, p := range present {
			if p != setup.GitHub && p != setup.Actions {
				movable = append(movable, p)
			}
		}
		if len(movable) == 0 {
			return nil, errors.New("nothing here has an address to change: GitHub is always github.com")
		}
		p := movable[0]
		if len(movable) > 1 {
			i, err := e.askChoice("Whose address?", productNames(movable))
			if err != nil {
				return nil, err
			}
			p = movable[i]
		}
		pk, ok, err := e.locateFor(ctx, productChoice{p: p}, w.Sources[sourceIndex(w, p)].Host)
		if err != nil || !ok {
			return nil, err
		}
		c.Set = []setup.Pick{pk}
	case 2:
		// The first question's products, then the two that fill the ci role.
		// Actions is offered only beside GitHub, as the wizard offers it; a
		// second CI is left for Apply to refuse in its own words.
		var options []productChoice
		var labels []string
		all := productChoices()
		for i, pc := range all {
			if !containsProduct(present, pc.p) {
				options = append(options, pc)
				labels = append(labels, setupProductOptions()[i])
			}
		}
		if !containsProduct(present, setup.Jenkins) {
			options = append(options, productChoice{p: setup.Jenkins})
			labels = append(labels, "Jenkins")
		}
		if containsProduct(present, setup.GitHub) && !containsProduct(present, setup.Actions) {
			options = append(options, productChoice{p: setup.Actions, host: setup.GitHubHost})
			labels = append(labels, "GitHub Actions (experimental)")
		}
		if len(options) == 0 {
			return nil, errors.New("every product is already here")
		}
		i, err := e.askChoice("Add which?", labels)
		if err != nil {
			return nil, err
		}
		if options[i].p == setup.Actions {
			// It rides on GitHub's host and token: nothing to detect or ask.
			c.Set = []setup.Pick{{Product: setup.Actions, Host: setup.GitHubHost, Contract: setup.ActionsContract}}
			break
		}
		pk, ok, err := e.locateFor(ctx, options[i], "")
		if err != nil || !ok {
			return nil, err
		}
		c.Set = []setup.Pick{pk}
		if pk.Product == setup.Jenkins {
			// Edit never holds a token, so there is no listing to offer: the
			// names are typed.
			folders, err := e.askFolders(nil, nil, "")
			if err != nil {
				return nil, err
			}
			c.Folders = folders
		}
	case 3:
		i, err := e.askChoice("Drop which?", productNames(present))
		if err != nil {
			return nil, err
		}
		c.Drop = []setup.Product{present[i]}
	case 4:
		if !containsProduct(present, setup.Jira) {
			return nil, errors.New("this workspace has no Jira, so no Jira project")
		}
		project, err := e.askProject(nil, w.JiraProject)
		if err != nil {
			return nil, err
		}
		c.Project = &project
	case 5:
		picks := picksOf(w)
		var code setup.Pick
		for _, pk := range picks {
			if pk.Product.CodeHost() {
				code = pk
			}
		}
		if code.Product == "" {
			return nil, errors.New("this workspace has no code host, so no repositories")
		}
		current := w.Repos[string(code.Product)]
		if code.Product == setup.Bitbucket && w.BitbucketProject != "" {
			withProject := make([]string, len(current))
			for i, r := range current {
				withProject[i] = w.BitbucketProject + "/" + r
			}
			current = withProject
		}
		repos, err := e.askRepos(code, picks, nil, current)
		if err != nil {
			return nil, err
		}
		c.Repos = append([]string{}, repos...)
	case 6:
		if !containsProduct(present, setup.Jenkins) {
			return nil, errors.New("this workspace has no Jenkins, so no Jenkins folders")
		}
		folders, err := e.askFolders(nil, w.JenkinsFolders, "")
		if err != nil {
			return nil, err
		}
		c.Folders = folders
	}
	return &c, nil
}

// locateFor is locate for an edit, its detection said the same way: current
// is the host being changed, shown and kept by Enter (locate), or "" for a
// product being added.
func (e *Env) locateFor(ctx context.Context, c productChoice, current string) (setup.Pick, bool, error) {
	pk, _, ok, err := e.locate(ctx, c, current, current)
	return pk, ok, err
}

func productNames(ps []setup.Product) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Name()
	}
	return out
}

func containsProduct(ps []setup.Product, p setup.Product) bool {
	for _, q := range ps {
		if q == p {
			return true
		}
	}
	return false
}

func sourceIndex(w *setup.Workspace, p setup.Product) int {
	for i, s := range w.Sources {
		if setup.ProductOf(s) == p {
			return i
		}
	}
	return -1
}

// picksOf is a workspace's sources as the picks New would take.
func picksOf(w *setup.Workspace) []setup.Pick {
	var out []setup.Pick
	for _, s := range w.Sources {
		out = append(out, setup.Pick{Product: setup.ProductOf(s), Host: s.Host, Contract: s.Contract})
	}
	return out
}

// menuDelete is D8's Delete: any profile in the person's own directory,
// editable or not. When it declares the default, what replaces it is asked
// first, so the summary shows it; the token is its own question after the
// delete's yes, offered only for keys no remaining source uses -- deleting a
// workspace never deletes a credential as a by-product (the anti-goal).
func (e *Env) menuDelete(r workspaceRow, rows []workspaceRow) error {
	path, err := userProfileFile(r.profile, "remove")
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	doc, err := config.ParseProfile(raw, path)
	if err != nil {
		return err
	}
	found, err := discoverWarning(e)
	if err != nil {
		return err
	}
	installed := found.Others("")
	var remaining []*config.Document
	for _, d := range installed {
		if filepath.Clean(d.Origin) != filepath.Clean(path) {
			remaining = append(remaining, d)
		}
	}
	if lost := orphansOf(installed, filepath.Dir(path), map[string]*config.Document{path: nil}); len(lost) > 0 {
		return fmt.Errorf("%s cannot be deleted:\n%s\nupdate or remove the organisations that extend it first",
			r.profile, strings.Join(lost, "\n"))
	}
	cfg, err := config.Load(config.Path())
	if err != nil {
		return err
	}
	var def *string
	if o, ok := doc.Organisations[cfg.DefaultOrganisation]; ok && o.Declares() {
		var others []string
		for _, row := range rows {
			if o, ok := doc.Organisations[row.org]; ok && o.Declares() {
				continue
			}
			if resolvableOrganisation(remaining, row.org) == nil {
				others = append(others, row.org)
			}
		}
		i, err := e.askChoice(fmt.Sprintf("%s is the default workspace. Which workspace becomes the default?",
			render.Line(cfg.DefaultOrganisation)), append(append([]string{}, others...), "none"))
		if err != nil {
			return err
		}
		choice := ""
		if i < len(others) {
			choice = others[i]
		}
		def = &choice
	}
	keys := e.keysLeftInTheVault(doc, remaining)
	c := setupChange{Title: "SETUP REMOVE " + r.profile, ProfilePath: path, Remove: true, Default: def}
	return e.previewThenWrite(c, doc, "Delete it?", func(c *setupChange) (func(write.Approval, write.Gate) error, error) {
		if len(keys) == 0 {
			return nil, nil
		}
		what := "its token"
		if len(keys) > 1 {
			what = "its tokens"
		}
		yes, err := e.askYes(fmt.Sprintf("Also remove %s from the vault? (%s)", what, strings.Join(keys, ", ")), false)
		if err != nil {
			return nil, err
		}
		if !yes {
			c.Next = e.leftInTheVault(doc, remaining)
			return nil, nil
		}
		v, err := e.vault()
		if err != nil {
			return nil, err
		}
		return func(a write.Approval, g write.Gate) error {
			return write.Local(a, g, func() error {
				for _, k := range keys {
					if err := removeCredential(e, v, k); err != nil {
						return err
					}
				}
				return nil
			})
		}, nil
	})
}

// menuDefault is setup default's engine: one key in config.json, shown and
// written on its yes.
func (e *Env) menuDefault(r workspaceRow) error {
	found, err := discoverWarning(e)
	if err != nil {
		return err
	}
	if err := resolvableOrganisation(found.Docs, r.org); err != nil {
		return err
	}
	if r.isDefault {
		fmt.Fprintf(e.Stdout, "nothing to change: %s is already the default\n", render.Line(r.org))
		return nil
	}
	var notes []string
	if n := defaultProjectNote(); n != "" {
		notes = append(notes, n)
	}
	name := r.org
	return e.previewThenWrite(setupChange{Title: "SETUP DEFAULT " + name, Default: &name, Notes: notes}, nil, "Write these?", nil)
}

// menuTest is "Test sign-in": each of the workspace's credentials asked who
// it authenticates as, the only action that sends a request. The target is a
// loaded source's (pkg/client.Target), so a Cloud site is asked as Cloud.
func (e *Env) menuTest(ctx context.Context, r workspaceRow) error {
	out := e.Stdout
	if len(r.sources) == 0 {
		fmt.Fprintf(out, "%s has no credential to test\n", render.Line(r.org))
		return nil
	}
	for _, src := range r.sources {
		t := pkgclient.Target(src)
		c, err := e.newClient(t)
		if err == nil {
			var who string
			if _, who, err = identify(ctx, c, t); err == nil {
				fmt.Fprintf(out, "  ✓ %s  %s\n", render.Line(src.Name), render.Line(who))
				continue
			}
		}
		fmt.Fprintf(out, "  ✗ %s  %s\n", render.Line(src.Name), render.Line(firstLine(err.Error())))
	}
	return nil
}

// previewThenWrite is the menu's preview and yes for one change: the
// summary, the question, and the write through the setup engine under the
// wizard's gate. after, when set, is asked once the yes is given and before
// anything is written -- the delete's separate question about its tokens --
// and may add to the change's next steps; the write it returns runs under
// the same approval, after the change.
func (e *Env) previewThenWrite(c setupChange, doc *config.Document, question string,
	after func(*setupChange) (func(write.Approval, write.Gate) error, error)) error {
	out := e.Stdout
	fmt.Fprintf(out, "\n%s\n", c.summary(doc))
	yes, err := e.askYes(question, false)
	if err != nil {
		return err
	}
	if !yes {
		fmt.Fprintln(out, "nothing was written")
		return nil
	}
	var then func(write.Approval, write.Gate) error
	if after != nil {
		if then, err = after(&c); err != nil {
			return err
		}
	}
	g := wizardGate()
	a, err := e.writeSetupChange(g, c, doc)
	if err != nil {
		return err
	}
	if then != nil {
		if err := then(a, g); err != nil {
			return err
		}
	}
	return e.reassemble()
}

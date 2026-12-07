package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/internal/write"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// setupChange is everything one setup command writes, built before anything
// is asked so the summary can show all of it (the design's anti-goal:
// nothing written that the person did not see). It writes only the profile at
// ProfilePath -- always under config.UserProfileDir, never a pack's or
// $ANTLER_PROFILE_PATH's -- and defaultOrganisation in config.Path; never
// defaultProject (A9), never a credential.
type setupChange struct {
	// Title is the summary's first line: "SETUP ADD acme".
	Title       string
	ProfilePath string
	// Profile is the document written to ProfilePath; nil with Remove false
	// leaves the profile alone.
	Profile []byte
	Remove  bool
	// Default nil leaves defaultOrganisation; "" unsets it.
	Default *string
	// Notes are said in the summary, before the question; Next after a real
	// write, as the step that follows.
	Notes, Next []string
	// Undecided names the sources whose deployment the write itself detects
	// (mayDetect): the summary says so where it would say the contract.
	Undecided map[string]bool
}

// summary is the lines the gate prints. It reads the sources and roles from
// the parsed document rather than from setup's model, so the removal of a
// profile setup could never model reads the same as any other; doc is nil
// when no profile is touched.
func (c setupChange) summary(doc *config.Document) string {
	var b strings.Builder
	b.WriteString(c.Title + "\n")
	if c.ProfilePath != "" && (c.Profile != nil || c.Remove) {
		shown := render.Tilde(c.ProfilePath)
		name := ""
		if doc != nil {
			name = doc.Name
		}
		switch {
		case c.Remove:
			fmt.Fprintf(&b, "  remove  %s\n", shown)
		case fileExists(c.ProfilePath):
			fmt.Fprintf(&b, "  write   %s  (replaces profile %q)\n", shown, name)
		default:
			fmt.Fprintf(&b, "  write   %s  (new profile %q)\n", shown, name)
		}
		if doc != nil {
			writeDocumentLines(&b, doc, c.Undecided)
		}
	}
	if c.Default != nil {
		cfg := render.Tilde(config.Path())
		if *c.Default == "" {
			fmt.Fprintf(&b, "  unset   %s  defaultOrganisation\n", cfg)
		} else {
			fmt.Fprintf(&b, "  set     %s  defaultOrganisation = %q\n", cfg, *c.Default)
		}
	}
	for _, n := range c.Notes {
		fmt.Fprintf(&b, "  %s\n", n)
	}
	return strings.TrimRight(b.String(), "\n")
}

// writeDocumentLines is one line per source, in name order, and one per
// organisation: its roles in the order every listing prints them, and its
// defaults as written. A source in undecided has its contract column say the
// write decides it, rather than "unpinned", which it will not be.
func writeDocumentLines(b *strings.Builder, doc *config.Document, undecided map[string]bool) {
	const indent = "          "
	names := make([]string, 0, len(doc.Sources))
	for n := range doc.Sources {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		s := doc.Sources[n]
		contract := s.Contract
		switch {
		case undecided[n]:
			contract = "detected when written"
		case contract == "":
			contract = "unpinned"
		}
		fmt.Fprintf(b, "%s%s  %s  %s  as %s, credential %s\n", indent,
			render.Line(s.Kind), render.Line(s.Host), render.Line(contract), render.Line(n), render.Line(s.CredentialKey))
	}
	orgs := make([]string, 0, len(doc.Organisations))
	for n := range doc.Organisations {
		orgs = append(orgs, n)
	}
	sort.Strings(orgs)
	for _, n := range orgs {
		o := doc.Organisations[n]
		var roles []string
		for _, r := range config.AllRoles {
			if src, ok := o.Roles[r]; ok {
				roles = append(roles, string(r)+" "+render.Line(src))
			}
		}
		line := indent + render.Line(n) + ": " + strings.Join(roles, ", ")
		var compact bytes.Buffer
		if len(o.Defaults) > 0 && json.Compact(&compact, o.Defaults) == nil && compact.String() != "{}" && compact.String() != "null" {
			line += "  defaults " + render.Line(compact.String())
		}
		fmt.Fprintln(b, line)
	}
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// applySetupChange is the gate and the write, as `pack add` has them (A12):
// the summary, write.Confirm (asks at a terminal, refuses without one unless
// --yes, writes nothing under --dry-run), then write.Local. The config edit
// is prepared and checked BEFORE the question, so a config.json antler would
// not load is refused before anything is asked or written.
func (e *Env) applySetupChange(flags flagLookup, c setupChange, doc *config.Document) error {
	g := e.gate(flags)
	g.Stdout = &opensOnText{w: g.Stdout}
	_, err := e.writeSetupChange(g, c, doc)
	return err
}

// opensOnText drops the newline its first write opens with. write.Confirm
// opens a summary with a blank line, which sets it off from whatever a shared
// write printed before it; a setup flag command prints nothing before its
// summary, so on it that line was the first thing in the output (W7).
type opensOnText struct {
	w       io.Writer
	started bool
}

func (o *opensOnText) Write(p []byte) (int, error) {
	if o.started || len(p) == 0 {
		return o.w.Write(p)
	}
	o.started = true
	if p[0] != '\n' {
		return o.w.Write(p)
	}
	n, err := o.w.Write(p[1:])
	return n + 1, err
}

// writeSetupChange is applySetupChange on a gate already built: the flag
// commands' from their flags, the wizard's from its own preview's yes
// (wizardGate). The Approval it returns is the one the change was written
// under, for a write that belongs to the same yes -- the wizard's tokens.
func (e *Env) writeSetupChange(g write.Gate, c setupChange, doc *config.Document) (write.Approval, error) {
	var cfgPath, verb string
	var oldCfg, newCfg []byte
	if c.Default != nil {
		cfgPath = config.Path()
		var err error
		if oldCfg, err = readUserConfig(cfgPath); err != nil {
			return write.Approval{}, err
		}
		if *c.Default == "" {
			verb = "unset"
			var removed bool
			if newCfg, removed, err = config.UnsetKey(oldCfg, []string{"defaultOrganisation"}); err != nil {
				return write.Approval{}, fmt.Errorf("config unset: %v", err)
			}
			if !removed {
				c.Default = nil // nothing there to unset
			}
		} else {
			verb = "set"
			val, _ := json.Marshal(*c.Default)
			if newCfg, err = config.SetKey(oldCfg, []string{"defaultOrganisation"}, val); err != nil {
				return write.Approval{}, fmt.Errorf("config set: %v", err)
			}
		}
		if c.Default != nil {
			if _, err := config.Parse(newCfg, cfgPath); err != nil {
				return write.Approval{}, fmt.Errorf("config %s: refused -- %s would not load: %v", verb, render.Tilde(cfgPath), err)
			}
		}
	}
	replacing := c.ProfilePath != "" && fileExists(c.ProfilePath)
	a, err := write.Confirm(g, c.summary(doc))
	if err != nil {
		return write.Approval{}, err
	}
	err = write.Local(a, g, func() error {
		switch {
		case c.Remove:
			if err := os.Remove(c.ProfilePath); err != nil {
				return err
			}
		case c.Profile != nil:
			if err := writeProfileAtomically(c.ProfilePath, c.Profile, replacing); err != nil {
				return err
			}
		}
		if c.Default != nil {
			return commitConfigEdit(e, verb, cfgPath, oldCfg, newCfg, "")
		}
		return nil
	})
	if err != nil {
		return write.Approval{}, err
	}
	if g.DryRun {
		// The steps a real write ends with, said here too and marked as
		// following it: the dry run is what an agent shows the person, and
		// the step after it -- the token, which is theirs -- is the part of
		// setup only they can do (M4).
		for _, n := range c.Next {
			fmt.Fprintf(g.Stdout, "  [dry-run] after the write: %s\n", n)
		}
		return a, nil
	}
	out := e.Stdout
	switch {
	case c.Remove:
		fmt.Fprintf(out, "removed %s\n", render.Tilde(c.ProfilePath))
	case c.Profile != nil:
		fmt.Fprintf(out, "wrote %s\n", render.Tilde(c.ProfilePath))
	}
	if c.Default != nil {
		if *c.Default == "" {
			fmt.Fprintf(out, "removed defaultOrganisation from %s\n", render.Tilde(cfgPath))
		} else {
			fmt.Fprintf(out, "set defaultOrganisation = %q in %s\n", *c.Default, render.Tilde(cfgPath))
		}
	}
	for _, n := range c.Next {
		fmt.Fprintln(out, n)
	}
	return a, nil
}

// writeProfileAtomically writes a profile through a temporary sibling, at
// 0600 in a 0700 directory, so discovery -- which reads only *.json -- never
// sees half a file. A new profile is linked into place, which fails rather
// than replace one that appeared since the summary was shown; a replacement
// is renamed over the old file, through a symlink to its target, as
// writeConfigFile does for config.json.
func writeProfileAtomically(path string, body []byte, replace bool) error {
	if replace {
		if target, err := filepath.EvalSymlinks(path); err == nil {
			path = target
		}
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".setup-*.partial")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // a no-op once renamed; the stray name after a link
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if replace {
		return os.Rename(tmp, path)
	}
	err = os.Link(tmp, path)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, fs.ErrExist):
		return fmt.Errorf("%s appeared after the summary was shown; nothing was written over it", render.Tilde(path))
	case fileExists(path):
		return fmt.Errorf("%s appeared after the summary was shown; nothing was written over it", render.Tilde(path))
	}
	// A filesystem without hard links: the check just above is the guard.
	return os.Rename(tmp, path)
}

// validateWorkspaceProfile is what `profile import` asks of a profile before
// installing it (D2: nothing downstream can tell the two apart): it parses,
// it has a name a file can carry, a skipped pack whose claims cannot be read
// refuses it if it declares a credential key, every name it references
// resolves, no credential key it names is another host's, and -- for a
// replacement -- no organisation another profile extends stops resolving.
// One check more: a document setup rendered must carry no key this antler
// ignores, or the written file would not say what the summary did.
func validateWorkspaceProfile(raw []byte, dest string) (*config.Document, error) {
	d, err := config.ParseProfile(raw, dest)
	if err != nil {
		return nil, err
	}
	if len(d.Warnings) > 0 {
		return nil, fmt.Errorf("the profile setup would write carries keys this antler ignores:\n  %s", strings.Join(d.Warnings, "\n  "))
	}
	if err := checkProfileName(d.Name); err != nil {
		return nil, err
	}
	found, err := config.DiscoverAll()
	if err != nil {
		return nil, err
	}
	if config.DeclaresCredentialKey(d) {
		if err := found.CheckSkippedClaims(""); err != nil {
			return nil, fmt.Errorf("%s cannot be written: %w", d.Name, err)
		}
	}
	installed := found.Others("")
	var others []*config.Document
	replaces := false
	for _, o := range installed {
		if filepath.Clean(o.Origin) == filepath.Clean(dest) {
			replaces = true
			continue
		}
		others = append(others, o)
	}
	if refs, lineages := config.SplitUnresolvedReferences(d, others); len(refs)+len(lineages) > 0 {
		return nil, fmt.Errorf("%s cannot be written:\n  %s", d.Name, strings.Join(append(refs, lineages...), "\n  "))
	}
	if bad := config.ConflictsInvolving([]*config.Document{d}, others); len(bad) > 0 {
		return nil, fmt.Errorf("%s cannot be written:\n  %s", d.Name, strings.Join(bad, "\n  "))
	}
	if replaces {
		if lost := orphansOf(installed, filepath.Dir(dest), map[string]*config.Document{dest: d}); len(lost) > 0 {
			return nil, fmt.Errorf("%s cannot be written:\n  %s\n  update or remove the organisations that extend it first",
				d.Name, strings.Join(lost, "\n  "))
		}
	}
	return d, nil
}

// nameInUse is the installed document that already uses name -- as a
// profile's name, an organisation, a source or a project, a skipped pack's
// claims and the central project configs included -- and what it uses it
// as. A name is refused, never suffixed (the naming call): a suffixed name is
// one the person did not choose and would not recognise.
func nameInUse(found *config.Discovery, name string) (what, file string, used bool) {
	for _, d := range found.Others("") {
		switch {
		case d.Name == name:
			return "a profile's name", d.Origin, true
		case hasKey(d.Organisations, name):
			return "an organisation", d.Origin, true
		case hasKey(d.Sources, name):
			return "a source", d.Origin, true
		case hasKey(d.Projects, name):
			return "a project", d.Origin, true
		}
	}
	for _, p := range found.Projects {
		if p.Name == name {
			return "a project", p.Origin, true
		}
	}
	return "", "", false
}

func hasKey[V any](m map[string]V, k string) bool {
	_, ok := m[k]
	return ok
}

// refuseNamesInUse refuses a workspace any of whose names -- its own, and its
// sources' -- an installed document already uses.
func refuseNamesInUse(found *config.Discovery, w *setup.Workspace) error {
	names := []string{w.Name}
	for _, s := range w.Sources {
		names = append(names, s.Name)
	}
	for _, n := range names {
		if what, file, used := nameInUse(found, n); used {
			return fmt.Errorf("%q is already used, as %s in %s; choose another name",
				n, what, config.ShowValue(render.Tilde(file)))
		}
	}
	return nil
}

// credentialPlan is what setup says about each credential key the workspace
// names, judged against the vault it never writes (A8). before is an edit's
// sources as they were, by name; nil for a new workspace, all of whose
// sources are new.
//
// For a source that is new or that moved: a key held for its host is kept
// and said; a key held for the host an edit moves it away from is said, with
// the step that stores one for the new host; a key held for any other host,
// or stored before antler recorded hosts with nothing vouching for this one,
// is refused by name, never re-bound. A source the change leaves where it was
// is not judged as though it were new: a key bound elsewhere is said, so an
// unrelated edit is not refused over it. A key not held is the next step,
// `antler auth add`, either way. undecided names the sources whose deployment
// the write will detect, for authAddLine.
func (e *Env) credentialPlan(w *setup.Workspace, before map[string]setup.Source, undecided map[string]bool) (notes, next []string, err error) {
	v, verr := e.vault()
	seen := map[string]bool{}
	for _, s := range w.Sources {
		// A source still on an example's placeholder gets the edit that
		// replaces its address, whatever the vault holds: no token is stored
		// or sent for it (I1), so nothing about its key is a step yet. Each
		// such source is named, not the first to name a shared key, since
		// each needs its own address.
		if setup.IsPlaceholderHost(s.Host) {
			next = append(next, "next: "+placeholderRefusal(s.Name, s.Kind, s.Host, w.Name))
			continue
		}
		if seen[s.CredentialKey] {
			continue
		}
		seen[s.CredentialKey] = true
		held, ok := "", false
		if verr == nil {
			held, ok = vaultHolds(v, s.CredentialKey)
		}
		prev, existed := before[s.Name]
		untouched := existed && prev.Host == s.Host && prev.CredentialKey == s.CredentialKey
		movedFrom := ""
		if existed && prev.Host != s.Host && prev.CredentialKey == s.CredentialKey {
			movedFrom = prev.Host
		}
		origin := transport.Origin(s.Host)
		heldHost := strings.TrimPrefix(held, "https://")
		switch {
		case !ok:
			next = append(next, authAddLine(s, undecided[s.Name]))
		case held == origin:
			if !untouched {
				notes = append(notes, fmt.Sprintf("credential %q is already stored for %s and is kept", s.CredentialKey, s.Host))
			}
		case held == "" && v.Inherits(s.CredentialKey, s.Host):
			if !untouched {
				notes = append(notes, fmt.Sprintf("credential %q is already stored, and your configuration gives it %s, so it is kept", s.CredentialKey, s.Host))
			}
		case untouched && held == "":
			notes = append(notes, fmt.Sprintf("credential %q records no host and nothing installed gives it %s, so antler does not send it there; "+
				"store one for it with antler auth add %s", s.CredentialKey, s.Host, s.Name))
		case untouched:
			notes = append(notes, fmt.Sprintf("credential %q is stored for %s, not %s, so antler does not send it there; "+
				"store one for it with antler auth add %s", s.CredentialKey, heldHost, s.Host, s.Name))
		case held == "":
			return nil, nil, fmt.Errorf("credential %q is stored but records no host, and nothing installed gives it %s; "+
				"remove it first with antler auth remove %s, or choose another address", s.CredentialKey, s.Host, s.CredentialKey)
		case movedFrom != "" && held == transport.Origin(movedFrom):
			notes = append(notes, fmt.Sprintf("credential %q is stored for %s; once this is written, store one for %s with antler auth add %s",
				s.CredentialKey, movedFrom, s.Host, s.Name))
		default:
			return nil, nil, fmt.Errorf("credential %q is stored for %s, not %s; remove it first with antler auth remove %s, or choose another address",
				s.CredentialKey, heldHost, s.Host, s.CredentialKey)
		}
	}
	return notes, next, nil
}

// authAddLine is D6's handoff: the one step setup leaves to the person, since
// a token arrives only at a prompt with echo off. A Cloud source's credential
// carries the account's email too (D9); one whose deployment the write has
// yet to detect (undecided) is said both ways.
func authAddLine(s setup.Source, undecided bool) string {
	if c, ok := contractDeployment(s.Contract); ok && c == "cloud" {
		return fmt.Sprintf("next: antler auth add %s --account <email>", s.Name)
	}
	if s.Kind == string(setup.Jenkins) {
		return fmt.Sprintf("next: antler auth add %s --account <your Jenkins user id>", s.Name)
	}
	if undecided {
		return fmt.Sprintf("next: antler auth add %s, with --account <email> if it is found on Atlassian Cloud", s.Name)
	}
	return fmt.Sprintf("next: antler auth add %s", s.Name)
}

// codeHost is w's code host and the repositories it names, or "" when it
// has none.
func codeHost(w *setup.Workspace) (setup.Product, []string) {
	for _, s := range w.Sources {
		if p := setup.ProductOf(s); p.CodeHost() {
			return p, w.Repos[s.Kind]
		}
	}
	return "", nil
}

// repoStep is the setup edit that gives w's code host a repository.
func repoStep(w *setup.Workspace, code setup.Product) string {
	return fmt.Sprintf("antler setup edit %s --repo %s", w.Name, repoForms[string(code)])
}

// noRepoNote is I2's note for a GitHub or GitLab workspace written with no
// repository: both of its roles read the repositories, so without one `antler
// mine` and `antler pr list` have nothing to read (amendment 9). "" otherwise.
// The wizard's preview and setup add's summary both say it.
func noRepoNote(w *setup.Workspace) string {
	code, repos := codeHost(w)
	if (code != setup.GitHub && code != setup.GitLab) || len(repos) > 0 {
		return ""
	}
	return "no repository, so antler mine and antler pr list have nothing to read; add one with " + repoStep(w, code)
}

// firstRead is the first read worth running in w, chosen from what it fills:
// `mine` where an issues role can answer it -- Jira, or GitHub or GitLab with
// a repository -- `pr list` for a code host with repositories, `spaces` for a
// wiki alone; "" when nothing can answer until a repository is added.
func firstRead(w *setup.Workspace) string {
	code, repos := codeHost(w)
	issues := ""
	if name, ok := w.Roles[config.RoleIssues]; ok {
		for _, s := range w.Sources {
			if s.Name == name {
				issues = s.Kind
			}
		}
	}
	switch {
	case issues == string(setup.Jira), issues != "" && len(repos) > 0:
		return "mine"
	case code != "" && len(repos) > 0:
		return "pr list"
	case code != "":
		return ""
	case w.Roles[config.RoleWiki] != "":
		return "spaces"
	case w.Roles[config.RoleCI] != "":
		// A Jenkins with folders lists them; one without lists every job
		// the account can see, which is what --all says.
		if len(w.JenkinsFolders) > 0 {
			return "ci jobs"
		}
		return "ci jobs --all"
	}
	return ""
}

// actionsNote is what a person must know about GitHub Actions' credential:
// it is GitHub's token, so reading builds needs scopes a pull-request-only
// token may lack. "" when the workspace has no Actions source.
func actionsNote(w *setup.Workspace) string {
	for _, s := range w.Sources {
		if setup.ProductOf(s) == setup.Actions {
			return fmt.Sprintf("GitHub Actions reads with the GitHub token (credential %q), which needs Actions: read and Contents: read "+
				"on these repositories; widen it at https://github.com/settings/tokens if antler ci says a repository is not found", s.CredentialKey)
		}
	}
	return ""
}

// jenkinsDropNote says, before the one yes, what dropping Jenkins takes with
// it that the summary's after-state would not show: the folders, and the
// jenkins.repos mapping a person wrote by hand, which setup never models and
// so cannot put back (spec C7). It is read from w before the change is
// applied, and is empty when the change drops no Jenkins or there is nothing
// beyond the source to lose.
func jenkinsDropNote(w *setup.Workspace, c setup.Change) string {
	if !slices.Contains(c.Drop, setup.Jenkins) || (len(w.JenkinsFolders) == 0 && w.JenkinsRepos == nil) {
		return ""
	}
	var lost []string
	if len(w.JenkinsFolders) > 0 {
		lost = append(lost, "its folders")
	}
	if w.JenkinsRepos != nil {
		var m map[string]json.RawMessage
		if json.Unmarshal(w.JenkinsRepos, &m) == nil {
			lost = append(lost, fmt.Sprintf("the jenkins.repos written by hand (%d repositories)", len(m)))
		} else {
			lost = append(lost, "the jenkins.repos written by hand")
		}
	}
	return "dropping Jenkins removes " + strings.Join(lost, " and ") + "; setup cannot restore them"
}

// tryLines is the wizard's closing step (I2, review M1), chosen from what it
// wrote rather than always `antler mine`: the first read that can answer,
// under --for when the workspace did not become the default, or the edit that
// gives it a repository when nothing can answer yet.
func tryLines(w *setup.Workspace, isDefault bool) []string {
	read := firstRead(w)
	switch {
	case read == "":
		code, _ := codeHost(w)
		out := []string{"Try: " + repoStep(w, code)}
		if !isDefault {
			out = append(out, fmt.Sprintf("  then make %s the default (antler setup default %s), or pass --for %s", w.Name, w.Name, w.Name))
		}
		return out
	case isDefault:
		return []string{"Try: antler " + read}
	}
	return []string{"Try: antler --for " + w.Name + " " + read,
		fmt.Sprintf("  or make %s the default: antler setup default %s", w.Name, w.Name)}
}

// notDefaultStep is setup add's next step for a workspace that did not
// become the default: how to act for it, or how to make it the one.
func notDefaultStep(w *setup.Workspace) string {
	if read := firstRead(w); read != "" {
		return fmt.Sprintf("next: antler --for %s %s, or make %s the default: antler setup default %s", w.Name, read, w.Name, w.Name)
	}
	return fmt.Sprintf("next: pass --for %s, or make %s the default: antler setup default %s", w.Name, w.Name, w.Name)
}

// contractDeployment is the deployment a contract id declares in the contract
// table, the one place that fact is written down.
func contractDeployment(id string) (string, bool) {
	c, ok := pkgclient.ContractByID(id)
	return c.Deployment, ok
}

// defaultProjectNote is A9's warning: defaultProject selects before
// defaultOrganisation (resolution rule 5 before rule 6), so a default
// workspace setup sets is not the one antler acts for while it is set.
func defaultProjectNote() string {
	c, err := config.Load(config.Path())
	if err != nil || c.DefaultProject == "" {
		return ""
	}
	return fmt.Sprintf("defaultProject %q is set and selects before defaultOrganisation; unset it with antler config unset defaultProject",
		config.ShowValue(c.DefaultProject))
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// setupAddressFlags are the products a flag names, in the order every list of
// them is shown. GitHub takes no address: it is github.com or it is not
// supported (A2). GitHub Actions takes none either: it is GitHub's, so it is
// a switch beside --github.
func setupAddressFlags() []Flag {
	return []Flag{
		{Long: "--jira", Kind: String, Help: "your Jira's address: a host, a URL or a link to a ticket"},
		{Long: "--confluence", Kind: String, Help: "your Confluence's address"},
		{Long: "--github", Kind: Bool, Help: "GitHub, at github.com"},
		{Long: "--gitlab", Kind: String, Help: "your GitLab's address: gitlab.com, or your company's own"},
		{Long: "--bitbucket", Kind: String, Help: "your Bitbucket Data Center's address"},
		{Long: "--jenkins", Kind: String, Help: "your Jenkins' address"},
		{Long: "--actions", Kind: Bool, Help: "GitHub Actions, beside GitHub: its builds read with the GitHub token"},
	}
}

// setupDeploymentFlag is the answer to detection's question (A6), and its
// override: given, nothing is probed.
var setupDeploymentFlag = Flag{Long: "--deployment", Kind: String, Choices: []string{"cloud", "dc"},
	Help: "whether Jira and Confluence are Atlassian Cloud or your company's own server; detection is skipped"}

// setupWriteFlags are writeFlags in words for a local write: the gate's two
// rails, with help that says what they do here -- there is no request to
// print, only the files and keys each verb changes.
func setupWriteFlags() []Flag {
	return []Flag{
		{Long: "--yes", Kind: Bool, Help: "go ahead without asking (required when stdin is not a terminal)"},
		{Long: "--dry-run", Kind: Bool, Help: "show what would change, and change nothing"},
	}
}

func setupAddRegistration() registration {
	const help = "create a workspace: a profile for your Jira, Confluence, GitHub, GitLab or Bitbucket, and Jenkins or GitHub Actions for builds, shown before it is written"
	flags := append(setupAddressFlags(),
		Flag{Long: "--project", Kind: String, Help: "the key of the Jira project antler issues lists"},
		Flag{Long: "--repo", Kind: StringSlice, Help: "a repository on the code host, repeatable: owner/repo on GitHub, " +
			"group/project on GitLab, PROJECT/slug on Bitbucket"},
		Flag{Long: "--jenkins-folder", Kind: StringSlice, Help: "a top-level Jenkins folder antler lists, repeatable"},
		setupDeploymentFlag,
		Flag{Long: "--default", Kind: Bool, Help: "make it the workspace antler acts for when nothing else selects one " +
			"(the first workspace is, without it)"},
	)
	return registration{
		spec: Spec{
			Name:  "add",
			Args:  []Arg{{Name: "name", Help: "the workspace's name, which its profile and organisation take"}},
			Flags: append(flags, setupWriteFlags()...),
		},
		help: help,
		// It changes which organisations every later command resolves
		// against and, for the first workspace, which one acts: pack add's
		// reason for scopeConfig and its gate.
		writes: scopeConfig,
		group:  "setup",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runSetupAdd)
		},
	}
}

// named is one product a flag named, and the address it was given.
type named struct {
	p       setup.Product
	address string
}

// namedProducts reads the address flags, in AllProducts order.
func namedProducts(flags flagLookup) []named {
	var out []named
	for _, p := range setup.AllProducts {
		switch {
		case p == setup.GitHub:
			if flags.Bool("github") {
				out = append(out, named{p, "github.com"})
			}
		case p == setup.Actions:
			if flags.Bool("actions") {
				out = append(out, named{p, "github.com"})
			}
		case flags.Changed(string(p)):
			out = append(out, named{p, flags.String(string(p))})
		}
	}
	return out
}

func runSetupAdd(env *Env, spec Spec, flags flagLookup, args []string) error {
	name := args[0]
	if err := checkProfileName(name); err != nil {
		return err
	}
	// Said before anything is probed: detection asks a person's servers, and
	// asking them for a write certain to be refused is a request nobody
	// should be made to send, least of all an agent's.
	if err := refuseBeforeFetching(env.gate(flags)); err != nil {
		return err
	}
	dir := config.UserProfileDir()
	if dir == "" {
		return errors.New("there is no config directory to write a workspace into")
	}
	picked := namedProducts(flags)
	if len(picked) == 0 {
		return errors.New("name what to connect: at least one of --jira, --confluence, --github, --gitlab, --bitbucket or --jenkins")
	}
	if err := checkDeploymentFlag(flags, picked); err != nil {
		return err
	}
	products := make([]setup.Product, len(picked))
	for i, n := range picked {
		products[i] = n.p
	}
	if _, err := setup.Roles(products); err != nil {
		return err
	}
	// Refused here, not by SetFolders after detection: by then another
	// product's anonymous probe has already gone to a server for a write
	// certain to be refused.
	if flags.Changed("jenkins-folder") && !slices.Contains(products, setup.Jenkins) {
		return errors.New("--jenkins-folder names folders of a Jenkins: add --jenkins with its address")
	}
	found, err := discoverWarning(env)
	if err != nil {
		return err
	}
	// The names this workspace will declare are known before any server is
	// asked, so a name in use is refused before anything is sent.
	provisional := &setup.Workspace{Name: name}
	for _, p := range products {
		provisional.Sources = append(provisional.Sources, setup.Source{Name: setup.SourceName(name, p)})
	}
	if err := refuseNamesInUse(found, provisional); err != nil {
		return err
	}
	dest := filepath.Join(dir, name+".json")
	if fileExists(dest) {
		return fmt.Errorf("%s already exists; change that workspace with antler setup edit, or choose another name", render.Tilde(dest))
	}

	picks, notes, undecided, err := env.setupPicks(picked, flags.String("deployment"), env.mayDetect(flags))
	if err != nil {
		return err
	}
	for _, pk := range picks {
		if undecided[pk.Product] {
			notes = append(notes, pendingNote(pk))
		}
	}
	w, err := setup.New(name, picks, flags.String("project"), flags.Strings("repo"))
	if err != nil {
		return err
	}
	if flags.Changed("jenkins-folder") {
		if err := w.SetFolders(nonEmpty(flags.Strings("jenkins-folder"))); err != nil {
			return err
		}
	}
	if n := actionsNote(w); n != "" {
		notes = append(notes, n)
	}
	raw := w.Render()
	doc, err := validateWorkspaceProfile(raw, dest)
	if err != nil {
		return err
	}
	pending := undecidedSources(w, undecided)
	credNotes, next, err := env.credentialPlan(w, nil, pending)
	if err != nil {
		return err
	}
	if n := noRepoNote(w); n != "" {
		notes = append(notes, n)
	}
	// The default moves only on the first workspace or when asked: adding one
	// never changes which organisation acts as a by-product (the anti-goal).
	// One that stays not the default says how to act for it (I2, W3).
	var def *string
	if flags.Bool("default") || !anyOrganisation(found) {
		def = &name
		if n := defaultProjectNote(); n != "" {
			notes = append(notes, n)
		}
	} else {
		next = append(next, notDefaultStep(w))
	}
	return env.applySetupChange(flags, setupChange{
		Title: "SETUP ADD " + name, ProfilePath: dest, Profile: raw, Default: def,
		Notes: append(notes, credNotes...), Next: next, Undecided: pending,
	}, doc)
}

// checkDeploymentFlag refuses --deployment where there is nothing for it to
// decide: it is Jira's and Confluence's, and a code host has one contract.
func checkDeploymentFlag(flags flagLookup, picked []named) error {
	if flags.String("deployment") == "" {
		return nil
	}
	for _, n := range picked {
		if !n.p.SingleContract() {
			return nil
		}
	}
	return errors.New("--deployment says whether Jira or Confluence is Atlassian Cloud or your company's own server, and this names neither")
}

// mayDetect is whether this run of setup add or setup edit may ask a server
// which deployment answers. Not for a dry run without a terminal: the write
// guard approves every --dry-run outright, and the write queue previews a
// queued write with one at queue time, so a dry run that probed would hand an
// agent the verdict on any host and port it named with nobody asked -- what
// keeping `setup detect` off the MCP server was for (amendment 13). The write
// itself (--yes, the person's approved write) still detects, and so does a
// dry run a person typed at a terminal.
func (e *Env) mayDetect(flags flagLookup) bool {
	return !flags.Bool("dry-run") || e.StdinIsTTY
}

// pendingNote is the summary's line for a product whose deployment the write
// will detect: what is decided when, and the flag that decides it now.
func pendingNote(pk setup.Pick) string {
	return fmt.Sprintf("%s at %s: the deployment is detected when this is written (a dry run without a terminal asks no server); "+
		"--deployment cloud or --deployment dc says it now", pk.Product.Name(), render.Line(pk.Host))
}

// undecidedSources is the names of w's sources whose deployment the write
// will detect: those of the products setupPicks left undecided, which carry
// no contract yet.
func undecidedSources(w *setup.Workspace, undecided map[setup.Product]bool) map[string]bool {
	out := map[string]bool{}
	for _, s := range w.Sources {
		if undecided[setup.ProductOf(s)] && s.Contract == "" {
			out[s.Name] = true
		}
	}
	return out
}

// setupPicks turns each named product into a host and a contract. A product
// with one contract (a code host, Jenkins, GitHub Actions) is not probed: it has one contract, so there is nothing to decide,
// and `setup detect` confirms one on request (A6). Jira and Confluence are
// detected unless --deployment says which they are; detection that cannot
// tell, or that finds no such product there, refuses rather than guesses.
// Jira found on Atlassian Cloud with Confluence beside it is said, never
// added: a product nobody named is not connected.
//
// detect false (mayDetect) asks nothing: a Jira or Confluence --deployment
// does not decide is picked with no contract, and is in undecided, for the
// summary to say the write decides it. An *.atlassian.net address is no
// exception: Detect itself asks rather than trusting the suffix, and a
// preview must not claim what the write may not do.
func (e *Env) setupPicks(picked []named, deployment string, detect bool) (picks []setup.Pick, notes []string,
	undecided map[setup.Product]bool, err error) {
	confluenceNamed := false
	for _, n := range picked {
		confluenceNamed = confluenceNamed || n.p == setup.Confluence
	}
	undecided = map[setup.Product]bool{}
	for _, n := range picked {
		host, err := setup.HostOf(n.p, n.address)
		if err != nil {
			return nil, nil, nil, err
		}
		var contract string
		switch {
		case n.p.SingleContract():
			contract, err = setup.ContractFor(n.p, "")
		case deployment != "":
			contract, err = setup.ContractFor(n.p, deployment)
		case !detect:
			undecided[n.p] = true
		default:
			d := setup.Detect(context.Background(), n.p, host, e.prober())
			switch d.Outcome {
			case setup.Found:
				contract = d.Contract
				if d.ConfluenceOnSite && !confluenceNamed {
					notes = append(notes, fmt.Sprintf("Confluence answers on %s too; add it with --confluence %s", host, host))
				}
			case setup.Ask:
				return nil, nil, nil, fmt.Errorf("could not tell whether %s at %s is Atlassian Cloud or your company's own server: %s. "+
					"Say which with --deployment cloud or --deployment dc", n.p.Name(), host, render.Line(d.Why))
			default:
				return nil, nil, nil, fmt.Errorf("%s at %s: %s (%s); if it is there, say which deployment with --deployment cloud or --deployment dc",
					n.p, host, render.Line(d.Phrase()), render.Line(d.Why))
			}
		}
		if err != nil {
			return nil, nil, nil, err
		}
		picks = append(picks, setup.Pick{Product: n.p, Host: host, Contract: contract})
	}
	return picks, notes, undecided, nil
}

// anyOrganisation is whether any installed document declares an organisation
// -- a skipped pack's too, since it loads again once antler is updated.
func anyOrganisation(found *config.Discovery) bool {
	for _, d := range found.Others("") {
		for _, o := range d.Organisations {
			if o.Declares() {
				return true
			}
		}
	}
	return false
}

// nonEmpty is ss without its blank entries: an empty --jenkins-folder is how an
// edit says "none", and it must not be listed as a folder named "".
func nonEmpty(ss []string) []string {
	out := []string{}
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

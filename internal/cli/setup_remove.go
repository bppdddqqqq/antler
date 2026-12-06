package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/pkg/config"
)

func setupRemoveRegistration() registration {
	const help = "delete a workspace's profile, shown first; its tokens stay in the vault until antler auth remove"
	return registration{
		spec: Spec{
			Name: "remove",
			Args: []Arg{{Name: "name", Help: "the workspace's name, as antler profile list prints it"}},
			Flags: append([]Flag{
				{Long: "--default", Kind: String, Help: "the workspace that becomes the default, when this one is"},
				{Long: "--no-default", Kind: Bool, Help: "leave no default workspace, when this one is the default"},
			}, setupWriteFlags()...),
			Mutex: [][]string{{"--default", "--no-default"}},
		},
		help:   help,
		writes: scopeConfig,
		group:  "setup",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runSetupRemove)
		},
	}
}

func setupDefaultRegistration() registration {
	const help = "make a workspace the one antler acts for when nothing else selects one"
	return registration{
		spec: Spec{
			Name:  "default",
			Args:  []Arg{{Name: "name", Help: "the workspace's name: any installed organisation"}},
			Flags: setupWriteFlags(),
		},
		help:   help,
		writes: scopeConfig,
		group:  "setup",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runSetupDefault)
		},
	}
}

// runSetupRemove deletes a workspace's profile -- any profile in the person's
// own directory, one setup could never edit included (D8) -- and nothing
// else: never a credential, and never the default as a by-product. When the
// profile declares the default organisation the person says what replaces
// it, because the anti-goal forbids choosing for them.
func runSetupRemove(env *Env, spec Spec, flags flagLookup, args []string) error {
	name := args[0]
	path, err := userProfileFile(name, "remove")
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
	found, err := discoverWarning(env)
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
	cfg, err := config.Load(config.Path())
	if err != nil {
		return err
	}
	declares := func(org string) bool {
		o, ok := doc.Organisations[org]
		return ok && o.Declares()
	}
	var def *string
	switch {
	case flags.Changed("default"):
		other := flags.String("default")
		if declares(other) {
			return fmt.Errorf("%s goes with it; --default names a workspace that stays", other)
		}
		if err := resolvableOrganisation(remaining, other); err != nil {
			return err
		}
		def = &other
	case flags.Bool("no-default"):
		none := ""
		def = &none
	case cfg.DefaultOrganisation != "" && declares(cfg.DefaultOrganisation):
		return fmt.Errorf("%s is the default workspace; say what replaces it with --default <other> or --no-default", cfg.DefaultOrganisation)
	}
	// Final review I2, the remove half, as profile remove has it: an
	// organisation another profile extends may not be taken away silently.
	if lost := orphansOf(installed, filepath.Dir(path), map[string]*config.Document{path: nil}); len(lost) > 0 {
		return fmt.Errorf("profile %q cannot be removed:\n  %s\n  update or remove the organisations that extend it first",
			name, strings.Join(lost, "\n  "))
	}
	return env.applySetupChange(flags, setupChange{
		Title: "SETUP REMOVE " + name, ProfilePath: path, Remove: true, Default: def,
		Next: env.leftInTheVault(doc, remaining),
	}, doc)
}

// leftInTheVault is the step the removal leaves: each credential key doc
// names that no remaining source uses and the vault still holds. A key
// another source still uses is not named -- removing it would break that
// source -- and the vault is never touched here: deleting a token is its own
// question (D8), answered with antler auth remove.
func (e *Env) leftInTheVault(doc *config.Document, remaining []*config.Document) []string {
	var out []string
	for _, k := range e.keysLeftInTheVault(doc, remaining) {
		out = append(out, fmt.Sprintf("still in the vault: %s; remove it with antler auth remove %s", k, k))
	}
	return out
}

// keysLeftInTheVault is leftInTheVault's keys, sorted: the ones the setup
// menu offers to remove on their own yes.
func (e *Env) keysLeftInTheVault(doc *config.Document, remaining []*config.Document) []string {
	v, err := e.vault()
	if err != nil {
		return nil
	}
	used := map[string]bool{}
	for _, d := range remaining {
		for _, s := range d.Sources {
			used[strings.ToLower(s.CredentialKey)] = true
		}
	}
	keys := map[string]bool{}
	for _, s := range doc.Sources {
		if s.CredentialKey != "" && !used[strings.ToLower(s.CredentialKey)] {
			keys[s.CredentialKey] = true
		}
	}
	sorted := make([]string, 0, len(keys))
	for k := range keys {
		sorted = append(sorted, k)
	}
	sort.Strings(sorted)
	var out []string
	for _, k := range sorted {
		if _, held := vaultHolds(v, k); held {
			out = append(out, k)
		}
	}
	return out
}

// resolvableOrganisation refuses a name that is not an organisation docs
// declare and can resolve.
func resolvableOrganisation(docs []*config.Document, name string) error {
	cat := config.BuildCatalog(docs)
	if o, ok := cat.Organisations[name]; !ok || !o.Declares() {
		return fmt.Errorf("no organisation %q is installed; antler profile list shows what is", name)
	}
	return cat.Resolvable(name)
}

// runSetupDefault sets defaultOrganisation and nothing else, through config
// set's path (A10), so every other key in config.json stays as written.
func runSetupDefault(env *Env, spec Spec, flags flagLookup, args []string) error {
	name := args[0]
	found, err := discoverWarning(env)
	if err != nil {
		return err
	}
	if err := resolvableOrganisation(found.Docs, name); err != nil {
		return err
	}
	cfg, err := config.Load(config.Path())
	if err != nil {
		return err
	}
	if cfg.DefaultOrganisation == name {
		return &exitZeroError{msg: fmt.Sprintf("nothing to change: %s is already the default", name)}
	}
	var notes []string
	if n := defaultProjectNote(); n != "" {
		notes = append(notes, n)
	}
	return env.applySetupChange(flags, setupChange{Title: "SETUP DEFAULT " + name, Default: &name, Notes: notes}, nil)
}

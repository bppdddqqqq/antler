package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/config"
)

func setupEditRegistration() registration {
	const help = "change a workspace's addresses, products, project, repositories or build folders, shown before it is written"
	flags := append(setupAddressFlags(),
		Flag{Long: "--project", Kind: String, Help: "the key of the Jira project antler issues lists"},
		Flag{Long: "--no-project", Kind: Bool, Help: "remove the Jira project"},
		Flag{Long: "--repo", Kind: StringSlice, Help: "a repository on the code host, repeatable; replaces the list, " +
			"and --repo '' empties it"},
		Flag{Long: "--drop", Kind: StringSlice, Help: "a product to disconnect, repeatable: jira, confluence, github, gitlab, bitbucket, jenkins or actions"},
		Flag{Long: "--jenkins-folder", Kind: StringSlice, Help: "a top-level Jenkins folder antler lists, repeatable; replaces the list, " +
			"and --jenkins-folder '' empties it"},
		setupDeploymentFlag,
	)
	return registration{
		spec: Spec{
			Name:  "edit",
			Args:  []Arg{{Name: "name", Help: "the workspace's name, as antler profile list prints it"}},
			Flags: append(flags, setupWriteFlags()...),
			Mutex: [][]string{{"--project", "--no-project"}},
		},
		help:   help,
		writes: scopeConfig,
		group:  "setup",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runSetupEdit)
		},
	}
}

// runSetupEdit changes a workspace setup can read back without loss (D8). A
// rename is not an edit (A14): an organisation's name is referenced from
// places antler cannot all find, so it is a new workspace and a removal.
func runSetupEdit(env *Env, spec Spec, flags flagLookup, args []string) error {
	name := args[0]
	path, err := userProfileFile(name, "edit")
	if err != nil {
		return err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	w, err := setup.Editable(raw)
	if err != nil {
		return notEditableRefusal(name, err)
	}
	change, picked, err := setupEditChange(flags)
	if err != nil {
		return err
	}
	if err := checkDeploymentFlag(flags, picked); err != nil {
		return err
	}
	// After every local refusal, before detection asks anybody's server.
	if err := refuseBeforeFetching(env.gate(flags)); err != nil {
		return err
	}
	before := map[string]setup.Source{}
	for _, s := range w.Sources {
		before[s.Name] = s
	}
	var undecided map[setup.Product]bool
	if change.Set, _, undecided, err = env.setupPicks(picked, flags.String("deployment"), env.mayDetect(flags)); err != nil {
		return err
	}
	dropNote := jenkinsDropNote(w, change)
	if err := w.Apply(change); err != nil {
		return err
	}
	next := w.Render()
	if sameDocument(raw, next) {
		return &exitZeroError{msg: fmt.Sprintf("nothing to change: %s already says so", name)}
	}
	doc, err := validateWorkspaceProfile(next, path)
	if err != nil {
		return err
	}
	// The token behind a key goes to every host that names it, so a source
	// moved to a new host is said out loud before the token is stored for
	// it, in the words profile import and the pack gate use (ruling 6).
	var notes []string
	if old, err := config.ParseProfile(raw, path); err == nil {
		notes = movedHosts(old, doc)
	}
	for _, pk := range change.Set {
		if undecided[pk.Product] {
			notes = append(notes, pendingNote(pk))
		}
	}
	pending := undecidedSources(w, undecided)
	credNotes, nextSteps, err := env.credentialPlan(w, before, pending)
	if err != nil {
		return err
	}
	if n := actionsNote(w); n != "" {
		notes = append(notes, n)
	}
	if dropNote != "" {
		notes = append(notes, dropNote)
	}
	return env.applySetupChange(flags, setupChange{
		Title: "SETUP EDIT " + name, ProfilePath: path, Profile: next,
		Notes: append(notes, credNotes...), Next: nextSteps, Undecided: pending,
	}, doc)
}

// notEditableRefusal is Review Focus 4's refusal, the flag command's and the
// menu's: the reason, and where to look instead. Any other error is itself.
func notEditableRefusal(name string, err error) error {
	var ne *setup.NotEditableError
	if errors.As(err, &ne) {
		return fmt.Errorf("%s cannot be edited here: %s.\n  see it with:  antler profile show %s\n  and edit the file by hand",
			name, ne.Reason, name)
	}
	return err
}

// setupEditChange reads the edit's flags into a change, its Set left for the
// detection to fill from picked.
func setupEditChange(flags flagLookup) (setup.Change, []named, error) {
	var c setup.Change
	picked := namedProducts(flags)
	for _, d := range flags.Strings("drop") {
		p, err := setup.ParseProduct(d)
		if err != nil {
			return c, nil, err
		}
		c.Drop = append(c.Drop, p)
	}
	switch {
	case flags.Changed("project"):
		key := flags.String("project")
		if key == "" {
			return c, nil, errors.New("--project needs a key; --no-project removes it")
		}
		c.Project = &key
	case flags.Bool("no-project"):
		none := ""
		c.Project = &none
	}
	if flags.Changed("repo") {
		c.Repos = []string{}
		for _, r := range flags.Strings("repo") {
			if r != "" {
				c.Repos = append(c.Repos, r)
			}
		}
	}
	if flags.Changed("jenkins-folder") {
		c.Folders = nonEmpty(flags.Strings("jenkins-folder"))
	}
	if len(picked) == 0 && len(c.Drop) == 0 && c.Project == nil && c.Repos == nil && c.Folders == nil {
		return c, nil, errors.New("nothing to change: pass an address, --drop, --project, --no-project, --repo or --jenkins-folder")
	}
	return c, picked, nil
}

// sameDocument is whether two documents hold the same JSON values.
func sameDocument(a, b []byte) bool {
	var x, y any
	da, db := json.NewDecoder(bytes.NewReader(a)), json.NewDecoder(bytes.NewReader(b))
	da.UseNumber()
	db.UseNumber()
	return da.Decode(&x) == nil && db.Decode(&y) == nil && reflect.DeepEqual(x, y)
}

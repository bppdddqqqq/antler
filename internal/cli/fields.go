package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/spf13/cobra"
)

// plural returns word unchanged for a count of exactly one, and with an "s"
// appended otherwise -- so "wrote 1 custom field" reads right instead of
// "wrote 1 custom fields".
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// customFieldID is what a value in an exported or imported mapping must look
// like. Anything else -- a display name, a system field, an empty string -- is
// refused rather than written, because an override with no fallback is exactly
// what issue #31 asks this command not to create.
var customFieldID = regexp.MustCompile(`^customfield_[0-9]+$`)

// fieldsFragment is a schema-2 profile document carrying nothing but one
// organisation's jira.fields block. It is deliberately not pkg/config's
// Document: that type keeps Defaults raw so `antler config` can print it in the
// document's own key order, and this command needs to WRITE the block, not
// echo it.
type fieldsFragment struct {
	Schema        int                             `json:"schema"`
	Name          string                          `json:"name"`
	Organisations map[string]fragmentOrganisation `json:"organisations"`
}

type fragmentOrganisation struct {
	Defaults fragmentDefaults `json:"defaults"`
}

type fragmentDefaults struct {
	Jira fragmentJira `json:"jira"`
}

type fragmentJira struct {
	Fields map[string]string `json:"fields"`
}

// fragmentFrom turns a server field map into the fragment.
//
// server is keyed the way jira.Fields.Map keys it: lowercased, spaces intact.
// The fragment is keyed the way jira.Fields.ID looks an override up:
// lowercased, spaces replaced by underscores. Getting that backwards produces a
// file that merges cleanly and never matches anything.
//
// Two distinct server names can collapse onto the same underscored key --
// "a b" and "a_b" both become "a_b" -- and Go's map iteration order is
// randomised, so which id survived used to vary from run to run against the
// very same deployment: a silently wrong mapping, and a different one each
// time. Visiting server names in sorted order makes the collision
// deterministic (the lexicographically last colliding name wins) rather than
// merely rare.
func fragmentFrom(server map[string]string, org, name string) fieldsFragment {
	names := make([]string, 0, len(server))
	for serverName := range server {
		names = append(names, serverName)
	}
	sort.Strings(names)

	fields := map[string]string{}
	for _, serverName := range names {
		id := server[serverName]
		if !customFieldID.MatchString(id) {
			continue
		}
		key := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(serverName)), " ", "_")
		if key == "" {
			continue
		}
		fields[key] = id
	}
	return fieldsFragment{
		Schema: 2,
		Name:   name,
		Organisations: map[string]fragmentOrganisation{
			org: {Defaults: fragmentDefaults{Jira: fragmentJira{Fields: fields}}},
		},
	}
}

// fragmentNameProblem reports why name cannot be used as a fragment's file
// name, or "" when it can. Shared by runFieldsExport (checking the name it is
// about to write) and validateFragment (checking a name someone else wrote),
// so the two commands agree on what "legal" means -- an export writing a name
// import would refuse is exactly the disagreement this function exists to
// prevent.
func fragmentNameProblem(name string) string {
	if name != filepath.Base(name) || strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return `not a bare file name: it may contain no path separator and must not be "." or ".."`
	}
	// A control character (a NUL, a newline) survives every check above and
	// would otherwise fail later, at the write, with an error that does not
	// point back here -- or, for a newline, succeed and leave a file whose own
	// name is multi-line.
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return "not usable as a file name: it contains a control character"
		}
	}
	return ""
}

func fieldsExportRegistration() registration {
	blurb := "write this deployment's custom-field name-to-id map as a profile fragment"
	return registration{
		spec: Spec{
			Name: "export",
			Flags: []Flag{
				{Long: "--org", Kind: String, Help: "organisation to write the block under (default: the resolved one)"},
				{Long: "--output", Short: "-o", Kind: String, Help: "write to a file instead of stdout"},
			},
		},
		help:   blurb,
		writes: scopeLocal,
		// Without -o this prints and changes nothing (C1 rule 3).
		writesOnlyWith: "--output",
		group:          "fields",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runFieldsExport)
		},
	}
}

func runFieldsExport(env *Env, spec Spec, flags flagLookup, args []string) error {
	org := flags.String("org")
	if org == "" {
		if env.Cfg.Resolution != nil {
			org = env.Cfg.Resolution.Org
		}
	}
	if org == "" && noProfiles(env.Cfg) {
		return resolutionFailure(env.Cfg)
	}
	if org == "" {
		return fmt.Errorf("nothing resolved to an organisation here, so there is no name to " +
			"write the block under.\n  name one with --org, or see what was discovered with:  antler context --list")
	}
	name := org + "-fields"
	if problem := fragmentNameProblem(name); problem != "" {
		return fmt.Errorf("%q would not be a legal fragment name (%s) -- "+
			"pick an --org made only of plain file-name characters", name, problem)
	}

	_, fields, err := env.jiraClient()
	if err != nil {
		return err
	}
	server, err := fields.Map(context.Background())
	if err != nil {
		return err
	}

	frag := fragmentFrom(server, org, name)
	raw, err := json.MarshalIndent(frag, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')

	if path := flags.String("output"); path != "" {
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			return err
		}
		n := len(frag.Organisations[org].Defaults.Jira.Fields)
		fmt.Fprintf(env.Stdout, "wrote %d %s for %s to %s\n", n, plural(n, "custom field"), org, path)
		return nil
	}
	_, err = env.Stdout.Write(raw)
	return err
}

// validateFragment parses an imported document and refuses everything that
// would land as an override nobody can see working.
//
// DisallowUnknownFields is what enforces "a mapping and nothing else": this
// command distributes a field map, and a document that also re-pointed a host
// would be a different and much worse thing to hand somebody.
func validateFragment(raw []byte, known map[string]bool) (fieldsFragment, error) {
	var frag fieldsFragment
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&frag); err != nil {
		return frag, fmt.Errorf("this is not a field-mapping fragment: %w", err)
	}
	// Decode reads one JSON value and stops -- a second document appended or
	// concatenated onto the first is silently ignored rather than refused.
	// Refusing the ambiguous is this command's whole ethos, so a trailing
	// document is a refusal too, not a quiet no-op on only the first one.
	if dec.More() {
		return frag, fmt.Errorf("the file has more than one JSON document in it -- " +
			"a field-mapping fragment must be exactly one")
	}
	if frag.Schema != 2 {
		return frag, fmt.Errorf("schema %d: only a schema 2 profile can be imported", frag.Schema)
	}
	if strings.TrimSpace(frag.Name) == "" {
		return frag, fmt.Errorf(`the document has no "name", so there is no file name to save it as`)
	}
	// The name becomes a file name under UserProfileDir() with nothing but a
	// ".json" appended and filepath.Join to clean it -- and Join cleans a
	// traversal rather than rejecting it. The document arrived from somebody
	// else's machine, so "name" is untrusted input: refuse anything that is
	// not a bare, printable file name in the same directory, whether or not the
	// result would actually have landed outside it.
	if problem := fragmentNameProblem(frag.Name); problem != "" {
		return frag, fmt.Errorf(`"name" %q is %s -- fix the "name" field`, frag.Name, problem)
	}
	if len(frag.Organisations) == 0 {
		return frag, fmt.Errorf("the document maps no organisation, so importing it would do nothing")
	}
	// Both loops below visit their map in sorted order so that, with several
	// invalid organisations or fields, the refusal names the same offender on
	// every run -- the same reason fragmentFrom above sorts before writing.
	orgNames := make([]string, 0, len(frag.Organisations))
	for org := range frag.Organisations {
		orgNames = append(orgNames, org)
	}
	sort.Strings(orgNames)
	for _, org := range orgNames {
		o := frag.Organisations[org]
		if !known[org] {
			return frag, fmt.Errorf("organisation %q is declared by no profile here, so this block "+
				"could never be reached.\n  see what is declared with:  antler context --list", org)
		}
		if len(o.Defaults.Jira.Fields) == 0 {
			return frag, fmt.Errorf("organisation %q maps no fields, so importing it would do nothing", org)
		}
		fieldNames := make([]string, 0, len(o.Defaults.Jira.Fields))
		for name := range o.Defaults.Jira.Fields {
			fieldNames = append(fieldNames, name)
		}
		sort.Strings(fieldNames)
		for _, name := range fieldNames {
			id := o.Defaults.Jira.Fields[name]
			if !customFieldID.MatchString(id) {
				return frag, fmt.Errorf("%s: %q is not a custom field id -- a mapping may only "+
					"point a name at customfield_<n>", name, id)
			}
			if name == "" {
				return frag, fmt.Errorf("a mapping key is empty, so it could never match a lookup " +
					"-- name the field it overrides")
			}
			if strings.Contains(name, " ") {
				return frag, fmt.Errorf("%q: a mapping key is lowercased with underscores, not "+
					"spaces, or it will never match a lookup", name)
			}
			// jira.Fields.ID lowercases the name it looks up before it ever
			// consults an override, so an uppercase letter here is the same
			// silent no-op the space check above exists to prevent.
			if name != strings.ToLower(name) {
				return frag, fmt.Errorf("%q: a mapping key is looked up lowercased -- lowercase it "+
					"or it will never match a lookup", name)
			}
		}
	}
	return frag, nil
}

func fieldsImportRegistration() registration {
	return registration{
		spec: Spec{
			Name: "import",
			Args: []Arg{{Name: "path", Help: "the fragment to import, as written by antler fields export", InputFile: true}},
			Flags: []Flag{
				{Long: "--force", Kind: Bool, Help: "replace a profile of the same name"},
			},
		},
		help: "install a field-mapping fragment so this machine resolves those names",
		// Local, like fields export -- but installing the fragment under
		// ~/.config/antler/profiles/ changes how every later --field resolves for
		// that organisation on this machine, and importing REPLACES the whole
		// mapping rather than adding to it. A consumer that gates shared-state
		// writes may reasonably want to gate this too, which is what scopeConfig
		// gives it the ability to decide.
		writes: scopeConfig,
		group:  "fields",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "install a field-mapping fragment so this machine resolves those names",
				runFieldsImport)
		},
	}
}

// runFieldsImport writes only to local disk -- never to Jira, never to
// Bitbucket -- so it takes no confirmation gate and no --yes, the same class as
// `antler context --init` and `antler log watch`.
func runFieldsImport(env *Env, spec Spec, flags flagLookup, args []string) error {
	raw, err := os.ReadFile(args[0])
	if err != nil {
		return err
	}

	known := map[string]bool{}
	if env.Cfg.Catalog != nil {
		for name := range env.Cfg.Catalog.Organisations {
			known[name] = true
		}
	}

	frag, err := validateFragment(raw, known)
	if err != nil {
		return err
	}

	dir := config.UserProfileDir()
	if dir == "" {
		return fmt.Errorf("there is no config directory to install a profile into")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	dest := filepath.Join(dir, frag.Name+".json")
	if _, err := os.Stat(dest); err == nil && !flags.Bool("force") {
		return fmt.Errorf("%s already exists.\n  replace it with:  antler fields import %s --force",
			dest, args[0])
	}

	body, err := json.MarshalIndent(frag, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(dest, append(body, '\n'), 0o600); err != nil {
		return err
	}

	total := 0
	for _, o := range frag.Organisations {
		total += len(o.Defaults.Jira.Fields)
	}
	fmt.Fprintf(env.Stdout, "installed %d %s as %s\n", total, plural(total, "field mapping"), dest)
	fmt.Fprintf(env.Stdout, "  they are overrides: a name absent from them still resolves from the server\n")
	warnAboutUserFieldOverrides(env)
	return nil
}

// warnAboutUserFieldOverrides names the one case that installs cleanly and
// then resolves nothing: config layers merge one level deep
// (Effective.mergeUnder), so a jira.fields block in the user's own config
// file -- more specific than any profile -- replaces what was just installed
// whole rather than merging into it, with no error and no sign in `antler
// config` that anything was shadowed.
//
// This reads the user config file directly rather than through env.Cfg.Eff:
// Eff is already the merged view by the time a command runs, so it cannot
// tell "the user's own file said this" apart from "a profile said this".
// Nothing in pkg/config keeps the user file's own sections around
// separately, and this warning does not need that plumbing added -- reading
// the same file config.Path() already names, the same way Load does, is
// enough to answer one question: does it declare jira.fields at all.
func warnAboutUserFieldOverrides(env *Env) {
	path := config.Path()
	raw, err := os.ReadFile(path)
	if err != nil {
		return // no user config file, or unreadable -- nothing to shadow with
	}
	var doc struct {
		Jira struct {
			Fields map[string]string `json:"fields"`
		} `json:"jira"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Jira.Fields) == 0 {
		return
	}
	keys := make([]string, 0, len(doc.Jira.Fields))
	for k := range doc.Jira.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Fprintf(env.Stderr, "antler: warning: %s already has its own jira.fields (%s) -- "+
		"a config file's own block replaces an imported one whole, not key by key, so "+
		"the map just installed will not be used until that block is removed or the "+
		"same names are added to it\n", render.Tilde(path), strings.Join(keys, ", "))
}

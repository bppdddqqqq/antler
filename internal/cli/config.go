package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/tui"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// indentBy shifts every line but the first, which is what nesting a
// pre-rendered JSON value under a key needs.
func indentBy(s, pad string) string {
	lines := strings.Split(s, "\n")
	for i := 1; i < len(lines); i++ {
		lines[i] = pad + lines[i]
	}
	return strings.Join(lines, "\n")
}

func configRegistration() registration {
	return registration{
		spec: Spec{
			Name: "config",
			Flags: []Flag{
				{Long: "--init", Kind: Bool, Mutates: true, MutatesScope: scopeConfig, Help: "write a starter config file"},
				{Long: "--force", Kind: Bool, Mutates: true, MutatesScope: scopeConfig, Help: "overwrite an existing config"},
			},
		},
		help: "show or create the user config file",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "show or create the user config file", runConfig)
		},
	}
}

func runConfig(env *Env, spec Spec, flags flagLookup, args []string) error {
	path := config.Path()
	exists := config.Exists(path)

	if flags.Bool("init") {
		if exists && !flags.Bool("force") {
			return fmt.Errorf("%s already exists (use --force to overwrite)", path)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return err
		}
		// The starter used to dump the whole effective view: every project
		// key, repo list and field override the active profile resolved,
		// written to a file a person might commit or paste into a ticket.
		// The one thing no profile can supply is which organisation is
		// active, so that is now the whole starter -- everything else stays
		// derived from the profile rather than frozen into a file.
		org := ""
		if env.Cfg.Resolution != nil {
			org = env.Cfg.Resolution.Org
		}
		// Resolution failing (an ambiguous setup, most often) leaves org
		// empty, and the starter carries nothing rather than a guess dressed
		// up as a fact -- the existing ambiguity hint still prints below.
		starter := map[string]any{}
		if org != "" {
			starter["defaultOrganisation"] = org
		}
		raw, err := json.MarshalIndent(starter, "", "  ")
		if err != nil {
			return err
		}
		body := append(raw, '\n')
		if err := os.WriteFile(path, body, 0o600); err != nil {
			return err
		}
		fmt.Fprintf(env.Stdout, "wrote %s\n", path)
		// The next step, not a dead end: with no profile that is antler
		// setup, and with several the line that settles which one.
		if org == "" && env.Cfg.ResolutionErr != nil {
			fmt.Fprintf(env.Stdout, "%s\n", resolutionFailure(env.Cfg))
		}
		return nil
	}

	c := env.Cfg
	// An organisation that is declared but does not resolve prints the same
	// empty view an unknown one does, and exits the same way; without this
	// line it would read as an organisation with no settings at all.
	var broken *config.UnresolvableError
	if errors.As(c.ResolutionErr, &broken) {
		fmt.Fprintf(env.Stderr, "antler: warning: %v\n", broken)
	}

	if env.Opts.JSON {
		// Assembled as raw bytes rather than from a map: Go sorts map keys and
		// Python emits them in insertion order, so a map here would reorder
		// both this object and every section of the effective config.
		pathJSON, err := json.Marshal(path)
		if err != nil {
			return err
		}
		var b strings.Builder
		b.WriteString("{\n  \"path\": ")
		b.Write(pathJSON)
		fmt.Fprintf(&b, ",\n  \"exists\": %t,\n  \"effective\": ", exists)
		b.WriteString(indentBy(string(c.Eff.JSON()), "  "))
		b.WriteString("\n}\n")
		fmt.Fprint(env.Stdout, b.String())
		return nil
	}

	note := ""
	if !exists {
		note = "  (not present)"
	}
	fmt.Fprintf(env.Stdout, "\n  path: %s%s\n", path, note)
	fmt.Fprintf(env.Stdout, "\n--- effective config ---\n")
	fmt.Fprintf(env.Stdout, "%s\n", c.Eff.JSON())
	if !exists {
		fmt.Fprintf(env.Stdout, "\n  create it with:  antler config --init\n")
	}
	return nil
}

// ---------- config set, get and unset ----------
//
// They edit the person's own config.json by key. set and unset refuse any
// result antler would not load, and they ask the decoder Load uses rather than
// a second one: a check that agrees with the decoder today is one that drifts
// from it tomorrow, and a config.json that does not load stops every command,
// including the one that would fix it.

var configKeyArg = Arg{Name: "key", Help: "a dotted key path, such as tui.refetchMinutes or projects.<name>.roots"}

func configSetRegistration() registration {
	const help = "set one key in your config.json, refused unless antler would load the result"
	return registration{
		spec: Spec{Name: "set", Args: []Arg{
			configKeyArg,
			{Name: "value", Help: `JSON, else text; quote it to store JSON-looking text as text: '"123"'`},
		}},
		help: help,
		// It changes how every later call behaves, which is profile import's
		// reason for scopeConfig.
		writes: scopeConfig,
		group:  "config",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runConfigSet)
		},
	}
}

func configGetRegistration() registration {
	const help = "print one key as your config.json has it (antler config shows the effective view)"
	return registration{
		spec:  Spec{Name: "get", Args: []Arg{configKeyArg}},
		help:  help,
		group: "config",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runConfigGet)
		},
	}
}

func configUnsetRegistration() registration {
	const help = "remove one key from your config.json"
	return registration{
		spec:   Spec{Name: "unset", Args: []Arg{configKeyArg}},
		help:   help,
		writes: scopeConfig,
		group:  "config",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, runConfigUnset)
		},
	}
}

// settableTopLevel is every first segment config set accepts: the Config
// struct's json tags (minus "-", "targets" and "maxChars", which are not the
// person's to set), every contract Kind in the contract table, and the
// non-kind sections the effective view is asked for: "sources", "reviewers",
// "notif", "output".
//
// It exists because the decoder alone cannot refuse a misspelt top-level key:
// the document's top level is the effective view's sections as well as the
// typed fields, so Parse accepts any name there, and a typo would be written,
// load cleanly, and do nothing.
func settableTopLevel() []string {
	seen := map[string]bool{}
	var out []string
	add := func(k string) {
		if k != "" && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	t := reflect.TypeOf(config.Config{})
	for i := 0; i < t.NumField(); i++ {
		name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ",")
		switch name {
		case "-", "targets", "maxChars":
			continue
		}
		add(name)
	}
	for _, c := range pkgclient.Contracts() {
		add(c.Kind)
	}
	for _, k := range []string{"sources", "reviewers", "notif", "output"} {
		add(k)
	}
	slices.Sort(out)
	return out
}

// readUserConfig is the user's file as written, nil when there is none.
func readUserConfig(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

func runConfigSet(env *Env, spec Spec, flags flagLookup, args []string) error {
	key, arg := args[0], args[1]
	keyPath, err := config.SplitKey(key)
	if err != nil {
		return fmt.Errorf("config set: %v", err)
	}
	if top := settableTopLevel(); !slices.Contains(top, keyPath[0]) {
		return fmt.Errorf("config set: %q is not a key antler reads in config.json; the top-level keys are %s",
			keyPath[0], strings.Join(top, ", "))
	}
	path := config.Path()
	raw, err := readUserConfig(path)
	if err != nil {
		return err
	}
	value := config.ValueOf(arg)
	next, err := config.SetKey(raw, keyPath, value)
	if err != nil {
		return fmt.Errorf("config set: %v", err)
	}
	// Quoting is the fix only for a value that was read AS JSON and not as a
	// string: text that was not JSON is already a string, and a list or an
	// object quoted would be a string holding JSON, which is not what anybody
	// typing one meant.
	//
	// And only when quoting would get past the decoder: a type error deeper
	// than the key typed -- tui.sections.0 on a file with no tui makes
	// sections an object -- is not the value's, and the quoted spelling would
	// be refused just the same. Asking the decoder is what the hint promises;
	// the error's own field path cannot say it, because a nested block's
	// UnmarshalJSON reports its fields relative to itself.
	hint := ""
	if t := bytes.TrimSpace(value); json.Valid([]byte(arg)) && len(t) > 0 && !bytes.ContainsAny(t[:1], "\"{[") {
		if quoted, err := json.Marshal(arg); err == nil {
			if alt, err := config.SetKey(raw, keyPath, quoted); err == nil {
				if _, err := config.Parse(alt, path); err == nil {
					hint = fmt.Sprintf("\n  to store it as text, quote it:  antler config set %s '\"%s\"'", key, arg)
				}
			}
		}
	}
	if err := commitConfigEdit(env, "set", path, raw, next, hint); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "set %s = %s in %s\n", key, value, render.Tilde(path))
	return nil
}

func runConfigGet(env *Env, spec Spec, flags flagLookup, args []string) error {
	key := args[0]
	keyPath, err := config.SplitKey(key)
	if err != nil {
		return fmt.Errorf("config get: %v", err)
	}
	path := config.Path()
	raw, err := readUserConfig(path)
	if err != nil {
		return err
	}
	value, found, err := config.GetKey(raw, keyPath)
	if err != nil {
		return fmt.Errorf("config get: %v", err)
	}
	if !found {
		return fmt.Errorf("%s is not set in %s; antler config shows the effective value", key, render.Tilde(path))
	}
	// --json is the value as a document, which is what the MCP tool asks for;
	// text is indented the way antler config's own view is.
	prefix := "  "
	if env.Opts.JSON {
		prefix = ""
	}
	var b bytes.Buffer
	if err := json.Indent(&b, value, prefix, "  "); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "%s%s\n", prefix, b.Bytes())
	return nil
}

func runConfigUnset(env *Env, spec Spec, flags flagLookup, args []string) error {
	key := args[0]
	keyPath, err := config.SplitKey(key)
	if err != nil {
		return fmt.Errorf("config unset: %v", err)
	}
	path := config.Path()
	raw, err := readUserConfig(path)
	if err != nil {
		return err
	}
	next, removed, err := config.UnsetKey(raw, keyPath)
	if err != nil {
		return fmt.Errorf("config unset: %v", err)
	}
	if !removed {
		return fmt.Errorf("%s is not set in %s", key, render.Tilde(path))
	}
	if err := commitConfigEdit(env, "unset", path, raw, next, ""); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "removed %s from %s\n", key, render.Tilde(path))
	return nil
}

// commitConfigEdit writes next over the user's config, refusing it unless
// antler would load it: Load's own decoder first, then the checks antler tui
// makes at start. Those run at start rather than at decode so that a bad value
// stops only the program that reads it -- which is why the decoder alone cannot
// say a refetch of one minute is wrong, and why they are asked here.
//
// Only a problem the edit INTRODUCES is refused. One the file already had is
// printed as a warning and the edit goes ahead, or a person could not set an
// unrelated key until they had found and fixed it by hand.
func commitConfigEdit(env *Env, verb, path string, old, next []byte, hint string) error {
	nc, err := config.Parse(next, path)
	if err != nil {
		if hint == "" || !isJSONTypeError(err) {
			hint = ""
		}
		return fmt.Errorf("config %s: refused -- %s would not load: %v%s", verb, render.Tilde(path), err, hint)
	}
	before := map[string]bool{}
	for _, p := range startupProblems(parsedOrBuiltin(old, path)) {
		before[p] = true
	}
	var already []string
	for _, p := range startupProblems(nc) {
		if !before[p] {
			return fmt.Errorf("config %s: refused -- antler tui would refuse it: %s", verb, p)
		}
		already = append(already, p)
	}
	// A projects entry sets every key but roots and settings aside rather than
	// refusing it -- and a settings that is not sections of objects, and a
	// tui inside one -- so the decoder above accepts one; written, it would
	// load and do nothing.
	hadIgnored := map[string]bool{}
	for _, k := range parsedOrBuiltin(old, path).IgnoredProjectKeys() {
		hadIgnored[k] = true
	}
	for _, ik := range nc.IgnoredProjectEntries() {
		k := ik.Key
		p := fmt.Sprintf("%s is ignored: a projects entry takes only %q, %q and %q, "+
			"and a project's organisation belongs in a profile or project config", k, "roots", "settings", "tui")
		if ik.Why != "" {
			p = fmt.Sprintf("%s is ignored, because %s", k, ik.Why)
		}
		if !hadIgnored[k] {
			return fmt.Errorf("config %s: refused -- %s", verb, p)
		}
		already = append(already, p)
	}
	for _, p := range already {
		fmt.Fprintf(env.Stderr, "antler: warning: %s\n", p)
	}
	return writeConfigFile(path, next)
}

// isJSONTypeError reports a value of the wrong JSON type. The theme decoder
// rewords the error it wraps rather than wrapping it with %w, so the message
// is asked as well as the type.
func isJSONTypeError(err error) bool {
	var te *json.UnmarshalTypeError
	return errors.As(err, &te) || strings.Contains(err.Error(), "cannot unmarshal")
}

// parsedOrBuiltin is the config the file held before the edit. A file that
// does not parse could not have got this far -- every command loads it first
// -- so the fallback only matters for a file that is absent.
func parsedOrBuiltin(raw []byte, path string) *config.Config {
	if len(bytes.TrimSpace(raw)) > 0 {
		if c, err := config.Parse(raw, path); err == nil {
			return c
		}
	}
	return config.Builtin()
}

// startupProblems is every refusal antler tui would make at start without a
// server: config's own checks, and the theme, which only internal/tui can
// resolve and pkg/config cannot import.
func startupProblems(c *config.Config) []string {
	var out []string
	for _, err := range c.CheckStartup() {
		out = append(out, err.Error())
	}
	if _, err := tui.ResolveTheme(c.TUI.Theme); err != nil {
		out = append(out, err.Error())
	}
	return out
}

// writeConfigFile replaces the file through a temporary sibling and a rename,
// so an interrupted write leaves the old file whole rather than half a new one.
//
// A config.json that is a symlink -- a dotfiles checkout, most often -- is
// written through: the rename lands on the link's TARGET, beside it, because a
// rename onto the link itself would replace the link with a regular file and
// quietly detach the person's config from the repository it lives in.
func writeConfigFile(path string, body []byte) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".config-*.json")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // a no-op once the rename has happened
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
	return os.Rename(tmp, path)
}

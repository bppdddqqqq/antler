// Package config resolves the effective configuration.
//
// Precedence is built-in < profile < user file < CLI flag. The merge is
// per-key, matching the Python implementation's load_config(): a user block
// updates the built-in block key by key rather than replacing it, so a user
// who sets only bitbucket.project keeps the built-in bitbucket.repos.
// json.Unmarshal into an already-populated struct has exactly that shape --
// it writes only the fields the document mentions -- which is why Load
// unmarshals over builtin() instead of merging by hand.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/envvar"
)

type Bitbucket struct {
	Project string   `json:"project"`
	Repos   []string `json:"repos"`
}

// TUI is the terminal browser's own configuration, read from the USER's file
// and from nowhere else.
type TUI struct {
	// Sections is the dashboard, or nil when the user declared none.
	//
	// nil and empty are both honoured as "nothing declared": the board is the
	// Overview and the tabs antler derives, and these sections come after
	// them. Nothing seeds a list here -- json.Unmarshal decodes a list element
	// INTO the element already at that index, so a seeded section would hand a
	// user's first section whichever fields it did not state, the
	// element-wise merge this design refuses.
	Sections []Section `json:"sections"`
	// Theme restyles the browser's existing style names (#128); nil when the
	// user wrote none, which is the built-in palette. It is not merged from any
	// other layer for Sections' reason: how somebody wants a terminal to look
	// is a fact about them.
	Theme Theme `json:"theme"`
	// RefetchMinutes is how often the dashboard's sections are fetched again
	// while antler tui is left open (#124). Zero, or absent, is no timer at all:
	// a refetch spends a shared host's request budget with nobody watching,
	// so it is something a person turns on rather than something they
	// discover. Checked by Config.RefetchInterval when antler tui starts, and not
	// here, so a bad value refuses the program that uses it and no other
	// command.
	RefetchMinutes int `json:"refetchMinutes"`
	// Hide lists tab titles to leave off the board; nil is not stated. It is
	// layered like Sections (Config.Hide), and a title naming no tab is not
	// refused here because only antler tui knows the tabs.
	Hide []string `json:"hide"`
	// Mouse turns on mouse reporting when true (#233, G-P1): the wheel
	// scrolls the pane under the pointer, and a plain drag no longer selects
	// text -- a modifier-drag does. Absent or false is off, which keeps the
	// drag; `antler tui --mouse` turns it on for one run.
	Mouse *bool `json:"mouse"`
}

// UnmarshalJSON refuses a key the tui block does not have, for Section's
// reason (#156): "sectons" would otherwise load as no sections at all, and
// the board would carry no sections where the person thinks they wrote some.
func (t *TUI) UnmarshalJSON(raw []byte) error {
	if err := tuiBlockShape(raw, globalTUITakes, globalTUIKeys); err != nil {
		return err
	}
	type tuiBlock TUI
	var p tuiBlock
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		var loose tuiBlock
		if json.Unmarshal(raw, &loose) != nil {
			return err
		}
		return fmt.Errorf("tui: %s. The keys it takes are %q, %q, %q, %q and %q",
			strings.TrimPrefix(err.Error(), "json: "), "sections", "theme", "refetchMinutes", "hide", "mouse")
	}
	*t = TUI(p)
	return nil
}

// UserProject is a projects entry in the USER's file: where this machine keeps
// a project's clones, and which of its settings this person overrides. A
// profile's roots are its author's paths, so without roots here, rule 4 never
// fires for anybody who cloned somewhere else, and install.sh never finds the
// clone to enable its organisation's skill in. Which organisation the project
// is bound to stays shared knowledge, in its profile or project config.
type UserProject struct {
	// Roots is a pointer so absent and empty stay different answers: absent
	// leaves the profile's roots alone, and [] says this machine has no clone.
	// A declared list REPLACES the profile's, for TUI.Sections' reason.
	Roots *[]string `json:"roots"`
	// Settings overrides the project's own settings key by key, below a
	// clone's marker (applyLayers). Raw so its key order survives into the
	// effective view, as a marker's does; nil when absent or null.
	Settings json.RawMessage `json:"settings"`
	// TUI is this person's board for the project: the first of antler tui's
	// four layers, above the project config's own. nil when absent, or when
	// the block was set aside as malformed (Config.BoardProblem).
	TUI *ProjectTUI `json:"-"`
	// ignored is every key the entry carried and does not use, sorted, for
	// Catalog.applyUserProjects to report under the entry's name.
	ignored []ignoredKey
}

// ignoredKey is one key a projects entry set aside. bad is why a settings
// that is not sections of objects was set aside whole; a key with neither
// bad nor a reason of its own is one the entry does not take at all.
type ignoredKey struct {
	key string
	bad error
}

// IgnoredProjectKey is one key a projects entry set aside, spelled
// projects.<name>.<key>, and why. Why is "" for a key a projects entry does
// not take at all, which the callers word themselves.
type IgnoredProjectKey struct {
	Key string
	Why string
}

// why is k's reason under entry name, "" for a key the entry does not take.
//
// A tui block's error already begins "tui: " -- ProjectTUI.UnmarshalJSON
// words every refusal that way, a value of the wrong JSON type included, so
// no Go type name reaches it -- and it is not prefixed again: the sentence
// reads "projects.p.tui ... is ignored, because tui: ..." once.
func (k ignoredKey) why(name string) string {
	switch {
	case k.bad != nil && k.key == "tui":
		return k.bad.Error()
	case k.bad != nil:
		return "projects." + showValue(name) + "." + k.bad.Error()
	case k.key == "settings.tui":
		// tui never folds into the effective view through settings, so one
		// there would fold into nothing.
		return fmt.Sprintf("a project's board is written as projects.%s.tui, beside settings rather than inside it", showValue(name))
	}
	return ""
}

// UnmarshalJSON reads roots, settings and tui and sets every other key aside. Which
// organisation a project belongs to is shared knowledge, so it lives in a
// profile or project config; reading it here would make a second, private
// definition of a project that nobody else's antler agrees with. Settings are
// the exception because an override of them is this person's, layered over
// the shared definition rather than replacing it.
//
// Set aside rather than refused, for the reason tui.refetchMinutes is checked
// when antler tui starts and not here: an error at decode stops every command,
// `antler context --list` included, which is the one you would run to find the
// mistake. The ignored keys are reported as a warning that names the entry.
// A settings that is not sections of objects is set aside whole and reported
// the same way, for the same reason: refusing it at decode stopped `antler
// config unset`, which is the fix. A tui section inside settings is set aside
// and reported too, because tui never folds into the effective view. A tui
// block that does not decode is set aside the same way, and stops antler tui
// alone, through Config.BoardProblem, where it is that project's board.
func (p *UserProject) UnmarshalJSON(raw []byte) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return err
	}
	*p = UserProject{}
	for _, k := range sortedKeys(keys) {
		switch k {
		case "roots":
			var roots []string
			if err := json.Unmarshal(keys[k], &roots); err != nil {
				return fmt.Errorf("projects: roots: %w", err)
			}
			if roots == nil {
				roots = []string{}
			}
			p.Roots = &roots
		case "settings":
			s := bytes.TrimSpace(keys[k])
			if bytes.Equal(s, []byte("null")) {
				break
			}
			if err := checkProjectSettings(s); err != nil {
				p.ignored = append(p.ignored, ignoredKey{key: k, bad: err})
				break
			}
			p.Settings = append(json.RawMessage{}, s...)
			var sections map[string]json.RawMessage
			if json.Unmarshal(s, &sections) == nil {
				if _, ok := sections["tui"]; ok {
					p.ignored = append(p.ignored, ignoredKey{key: "settings.tui"})
				}
			}
		case "tui":
			// null states nothing, as settings' null does: no board, and an
			// orphan line must not name a key that holds no value.
			if bytes.Equal(bytes.TrimSpace(keys[k]), []byte("null")) {
				break
			}
			var tb ProjectTUI
			if err := json.Unmarshal(keys[k], &tb); err != nil {
				p.ignored = append(p.ignored, ignoredKey{key: k, bad: err})
				break
			}
			p.TUI = &tb
		default:
			p.ignored = append(p.ignored, ignoredKey{key: k})
		}
	}
	return nil
}

// IgnoredProjectKeys is every key a projects entry carried and
// UserProject.UnmarshalJSON set aside, spelled projects.<name>.<key> and
// sorted. antler config set asks it so that an edit writing one is refused
// rather than exiting 0 and doing nothing.
func (c *Config) IgnoredProjectKeys() []string {
	var out []string
	for _, k := range c.IgnoredProjectEntries() {
		out = append(out, k.Key)
	}
	return out
}

// IgnoredProjectEntries is IgnoredProjectKeys with each key's reason.
func (c *Config) IgnoredProjectEntries() []IgnoredProjectKey {
	var out []IgnoredProjectKey
	for _, name := range sortedKeys(c.Projects) {
		for _, k := range c.Projects[name].ignored {
			out = append(out, IgnoredProjectKey{Key: "projects." + name + "." + k.key, Why: k.why(name)})
		}
	}
	return out
}

type Config struct {
	MaxChars  int       `json:"maxChars"`
	Bitbucket Bitbucket `json:"bitbucket"`
	Targets   []Target  `json:"targets"`

	// DefaultProject is resolution rule 5. It is the user's own preference,
	// so it lives in their config file and not in any profile.
	DefaultProject string `json:"defaultProject"`
	// DefaultOrganisation is which organisation to use when nothing else
	// selects one. It settles the case a second shipped profile creates:
	// several organisations, none of them chosen. Kept out of the profiles
	// themselves deliberately -- see Resolve's rule table.
	DefaultOrganisation string `json:"defaultOrganisation"`

	// ApprovalLog switches on hooks/antler-approval-log, which otherwise
	// records nothing: every Bash command line a person approves, in every
	// project, is more than anybody should collect by default. antler itself
	// never reads it -- the hook reads this one file directly, with no
	// profile or project layer, because whether this machine keeps that log
	// is the person's choice alone. Typed so config set refuses a value the
	// hook would not read as true.
	ApprovalLog bool `json:"approvalLog"`

	// TUI is the terminal browser's configuration: its sections, a theme
	// over its styles, and how often the sections are refetched. It is a
	// typed field rather than a section of Eff for two reasons, and the
	// second is the load-bearing one: it is a list of records where every
	// Effective accessor is shaped for a flat block, and
	// Effective's whole job is MERGING, which this design forbids here. A
	// declared tui.sections REPLACES a lower layer's list wholesale; merging
	// two lists element-wise is where configuration systems become
	// unexplainable. Keeping sections out of Eff is what makes sure
	// mergeOver/mergeUnder are never asked a question the design forbids --
	// they have no sensible answer for two lists, and the one they would
	// improvise is invisible in the file that produced it.
	//
	// Only Load unmarshals into this struct and Load reads the user's file, so
	// "a profile cannot supply sections" is true by construction rather than by
	// a rule somebody has to remember -- the same standing this key's neighbour
	// DefaultOrganisation has, for the same reason: which lists somebody wants
	// on their landing screen is a fact about them.
	TUI TUI `json:"tui"`

	// Projects overrides where a project is cloned on this machine and which
	// of its settings this person overrides. Only roots and settings, only
	// from the user's file: see UserProject.
	Projects map[string]UserProject `json:"projects"`

	// Description and AlwaysShowFields come from the profile. Neither is a Go
	// constant, because both name the organisation: the description carries
	// its name and the field list carries a field only it has.
	Description      string   `json:"-"`
	AlwaysShowFields []string `json:"-"`

	// Catalog and Resolution are what Assemble worked out: every profile it
	// discovered, and which project/organisation/sources are active. Nil when
	// the config was loaded without assembling, which only tests do.
	Catalog    *Catalog    `json:"-"`
	Resolution *Resolution `json:"-"`
	// ResolutionErr is set when no rule could pick a project or organisation.
	// Carried rather than returned so the commands that do not need a source
	// -- help, config, and above all `antler context --list` -- still run.
	ResolutionErr error `json:"-"`

	// Eff is the merged configuration as `antler config` prints it. It is kept
	// separate from the typed fields above because those are Go's own
	// conveniences: MaxChars is a CLI default on the Python side and does not
	// appear in its config at all, so putting it in the printed map would be a
	// parity failure.
	Eff *Effective `json:"-"`

	// base is the person's own configuration as Load read it, before any
	// profile or project layer merged in: what ForBound layers another
	// bound organisation over. Nil outside Assemble.
	base *Config
	// boundBuilt is each other bound organisation's configuration ForBound
	// built from this one, so a command asking about one organisation again
	// gets the one it built. copy drops it; boundBuiltMu guards it.
	boundBuilt map[string]*Config
	// boundFor is what boundBuilt was built for: this Config's address and
	// the Resolution it carried. A by-value copy (`n := *c`) keeps both
	// fields but has another address, and a Config whose Resolution was
	// replaced is a different question, so either starts a memo of its own
	// rather than reading or writing one built for something else.
	boundFor boundOwner
}

// boundOwner is what a ForBound memo answers for.
type boundOwner struct {
	cfg *Config
	res *Resolution
}

// Target is declared as an ordered slice, not a map: Go randomises map
// iteration, and whoami prints one row per target in a fixed order that the
// parity harness compares byte for byte.
type Target struct {
	Name          string `json:"name"`
	Host          string `json:"host"`
	CredentialKey string `json:"credentialKey"`
	Kind          string `json:"kind"`
	// AccountEmail is the account a Basic credential belongs to. Atlassian
	// Cloud authenticates as base64(email:token); Data Center and GitLab send
	// a token alone and leave this empty. It is an identifier rather than a
	// secret, which is why it is config and not a second thing in the
	// credential store.
	AccountEmail string `json:"accountEmail"`
	// Deployment is "dc" | "cloud" | "saas", decided by the contract the
	// source resolves to and carried here as DATA.
	//
	// It travels rather than being re-derived because the packages that need
	// it -- transport for the auth scheme, jirav2 for the user field, confluencev1
	// for the base path -- sit below the contract table and cannot import it.
	// Each used to answer "is this Cloud?" for itself from the host suffix,
	// which is three copies of one rule that a custom domain breaks at once.
	//
	// Empty means "dc": the safe default, and what every test constructing a
	// Target by hand expects.
	Deployment string `json:"deployment"`
	// Public is the source's own declaration (Source.Public): the whole host
	// is a multi-tenant service, gitlab.com or github.com. Carried for
	// Deployment's reason: transport words the hint on an unreachable host by
	// it (transport.NetworkHint), and a "saas" contract alone cannot tell
	// gitlab.com from a company's own GitLab behind a VPN.
	Public bool `json:"public,omitempty"`
	// BasePath is the path prefix this source's contract builds on, empty for
	// the adapter's own default. Carried for the same reason Deployment is:
	// `antler whoami` probes Confluence directly, because wiki.Wiki has no Me(),
	// and it must ask the same path the adapter would.
	BasePath string `json:"basePath,omitempty"`
	// RequestsPerSecond is the budget antler keeps against this source's host;
	// zero means pkg/transport's default. It is the source's declaration,
	// carried as data for Deployment's reason: transport sits below the profile
	// layer and cannot read one.
	RequestsPerSecond float64 `json:"requestsPerSecond,omitempty"`
	// Contract is the contract id the source is held to, carried so a client
	// can apply the contract's base path. Empty means unpinned.
	//
	// Version is deliberately absent. It drives nothing (D2), and a field on
	// Target is a field something will eventually branch on -- which is
	// exactly the behaviour no offline test could grade.
	Contract string `json:"contract"`
}

func builtin() *Config {
	return &Config{MaxChars: 6000, Eff: newEffective()}
}

// Path is the user config location: $ANTLER_CONFIG, else $XDG_CONFIG_HOME, else
// ~/.config -- the same resolution order the Python implementation used --
// then antler/config.json under the base.
func Path() string {
	if p := envvar.Get("CONFIG"); p != "" {
		return p
	}
	base := configBase()
	if base == "" {
		return filepath.Join(".config", DirName, "config.json")
	}
	return filepath.Join(base, DirName, "config.json")
}

// DirName is the directory this program keeps its files in, under each of the
// XDG bases.
const DirName = "antler"

// configBase is $XDG_CONFIG_HOME, else ~/.config, else "" when there is no
// home directory to put one under.
func configBase() string {
	if base := os.Getenv("XDG_CONFIG_HOME"); base != "" {
		return base
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config")
}

func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return builtin(), nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return Parse(raw, path)
}

// Parse is Load's decoder over bytes: built-in defaults, the typed decode
// (TUI's and Theme's DisallowUnknownFields included) and the effective view.
// origin names the document in an error, as Load's path does.
//
// It is exported so that antler config set validates a change with the decoder
// the file will be loaded with, rather than with a second one that agrees with
// it today and drifts tomorrow.
func Parse(raw []byte, origin string) (*Config, error) {
	c := builtin()
	if err := json.Unmarshal(raw, c); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", origin, err)
	}
	// The same document again, order intact, for the effective view.
	order, sections, err := decodeOrderedObject(raw)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", origin, err)
	}
	for _, k := range order {
		c.Eff.set(k, sections[k])
	}
	return c, nil
}

// Exists reports whether the user config file is there. whoami prints a note
// when it is not, so absent has to stay distinguishable from empty.
func Exists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// Builtin is the defaults with no user file applied, for `antler config --init`.
func Builtin() *Config { return builtin() }

// Sections is the sections somebody declared, or nil when no layer states
// any. A declared list REPLACES a lower layer's rather than merging with it;
// nil and an empty non-nil list both add nothing, because the Overview and the
// derived tabs are not in this list at all.
//
// The list is the spec's three layers, first match wins: the person's own
// projects.<name>.tui for the resolved project, the resolved project config's
// tui, the person's global tui block. refetchMinutes is chosen from the same
// layers independently (RefetchInterval), so a project stating only one key
// leaves the other to the layers below it.
func (c *Config) Sections() []Section { return c.board().sections }

// Hide is the tab titles antler tui leaves off its board: the first board
// layer that states "hide", in the order projects.<name>.tui, the project
// config's tui, the global tui. nil when none does; an empty, non-nil list is
// a layer stating "hide nothing here" and stops the layers below it.
func (c *Config) Hide() []string { return c.board().hide }

// The layers a board is read from, in the order they are asked.
const (
	boardUserProject = iota + 1
	boardProjectConfig
	boardGlobal
	boardBuiltin
)

// boardLayers is what board() chose: each key's value and the layer it came
// from, chosen independently of the others.
type boardLayers struct {
	sections      []Section
	sectionsLayer int
	refetch       *int
	refetchLayer  int
	hide          []string
	hideLayer     int
}

// board is the winning layer for sections and, separately, for refetchMinutes
// and hide. A nil refetch from the built-in layer is no timer, and a nil hide
// is nothing hidden. A nil Resolution, an empty Project or a nil project
// skips the layers it cannot read, which is how a board follows position with
// no project resolved.
func (c *Config) board() boardLayers {
	if c == nil {
		return boardLayers{sectionsLayer: boardBuiltin, refetchLayer: boardBuiltin, hideLayer: boardBuiltin}
	}
	var b boardLayers
	var layers [2]*ProjectTUI
	if r := c.Resolution; r != nil && r.Project != "" {
		layers[0] = c.Projects[r.Project].TUI
		if r.project != nil {
			layers[1] = r.project.TUI
		}
	}
	for i, l := range layers {
		if l == nil {
			continue
		}
		if b.sectionsLayer == 0 && l.Sections != nil {
			b.sections, b.sectionsLayer = l.Sections, i+1
		}
		if b.refetchLayer == 0 && l.RefetchMinutes != nil {
			b.refetch, b.refetchLayer = l.RefetchMinutes, i+1
		}
		if b.hideLayer == 0 && l.Hide != nil {
			b.hide, b.hideLayer = l.Hide, i+1
		}
	}
	if b.sectionsLayer == 0 {
		if c.TUI.Sections != nil {
			b.sections, b.sectionsLayer = c.TUI.Sections, boardGlobal
		} else {
			b.sectionsLayer = boardBuiltin
		}
	}
	if b.refetchLayer == 0 {
		// A global 0 is stated as much as any other number: the built-in
		// layer is never reached for it.
		n := c.TUI.RefetchMinutes
		b.refetch, b.refetchLayer = &n, boardGlobal
	}
	if b.hideLayer == 0 {
		if c.TUI.Hide != nil {
			b.hide, b.hideLayer = c.TUI.Hide, boardGlobal
		} else {
			b.hideLayer = boardBuiltin
		}
	}
	return b
}

// boardLayer is a project layer's block: the person's projects entry or the
// resolved project config's. Only called for a layer board() chose, so both
// are known to be there.
func (c *Config) boardLayer(layer int) *ProjectTUI {
	if layer == boardUserProject {
		return c.Projects[c.Resolution.Project].TUI
	}
	return c.Resolution.project.TUI
}

// layerOrigin names a project layer the way a refusal says where a board came
// from, and "" for the global block and when no layer states sections.
func (c *Config) layerOrigin(layer int) string {
	switch layer {
	case boardUserProject:
		return userBoardOrigin(c.Resolution.Project)
	case boardProjectConfig:
		return "project config " + showValue(c.Resolution.project.Origin)
	}
	return ""
}

// userBoardOrigin names the person's own projects entry's board for project
// name, the way a refusal says where a board came from.
func userBoardOrigin(name string) string {
	return fmt.Sprintf("projects.%s.tui in your config.json", showValue(name))
}

// BoardOrigin names the layer Sections drew the board from:
// "projects.<name>.tui in your config.json", "project config <file>", or ""
// for the person's global tui block and when no layer states sections, whose refusals have
// always needed no such note.
func (c *Config) BoardOrigin() string {
	return c.layerOrigin(c.board().sectionsLayer)
}

// WithBoardOrigin is a refusal of a board's section, saying which layer the
// board came from when that was a project layer (origin as BoardOrigin names
// it); a refusal of the person's global block is returned
// unchanged. antler tui's refusal at start and antler config set's refusal of
// an edit antler tui would refuse are both worded through here, so the same
// mistake reads the same in both places.
func WithBoardOrigin(err error, origin string) error {
	if err == nil || origin == "" {
		return err
	}
	return fmt.Errorf("%w\n  This board is from %s.", err, origin)
}

// BoardProblem is why antler tui refuses to start when the resolved project's
// own entry in the person's file had its tui set aside as malformed: drawing
// the next layer's board instead would be a board the person did not write,
// with nothing on screen to say why. Every other command only warns.
func (c *Config) BoardProblem() error {
	if c == nil || c.Resolution == nil || c.Resolution.Project == "" {
		return nil
	}
	name := c.Resolution.Project
	for _, k := range c.Projects[name].ignored {
		if k.key == "tui" && k.bad != nil {
			return fmt.Errorf("projects.%s.tui in your config.json is set aside, because %s; "+
				"antler tui refuses rather than draw a board you did not write -- fix it or remove it",
				showValue(name), k.why(name))
		}
	}
	return nil
}

// The bounds tui.refetchMinutes is held to. Below the floor, a dashboard left
// open all day becomes the steadiest spender of a shared host's budget -- every
// tick asks every section again, one request per repository a code section
// covers -- for lists that rarely change inside five minutes. The ceiling is a
// day because a larger number is not a refetch interval in any sense a person
// means, and because minutes times time.Minute overflows a Duration long before
// an int runs out: an overflowed interval is negative, and a negative tick
// fires at once and re-arms at once, which is a spin.
const (
	MinRefetchMinutes = 5
	MaxRefetchMinutes = 24 * 60
)

// RefetchInterval is how often antler tui refetches its dashboard, or zero for
// never, which is the default.
//
// A value outside the bounds is refused by name rather than clamped, as a
// section the adapters cannot express is: a clamped 1 would read in the file as
// a one-minute dashboard and behave as a five-minute one, with nothing on
// screen to say so. It is asked when antler tui starts, like ValidateSections.
//
// The value is the first of the board's layers to state one (see Sections),
// and a refusal names that layer.
func (c *Config) RefetchInterval() (time.Duration, error) {
	b := c.board()
	n, layer := b.refetch, b.refetchLayer
	if n == nil || *n == 0 {
		return 0, nil
	}
	switch layer {
	case boardUserProject:
		return projectRefetch(*n, "projects."+showValue(c.Resolution.Project)+".tui.refetchMinutes")
	case boardProjectConfig:
		return projectRefetch(*n, "tui.refetchMinutes in "+c.layerOrigin(layer))
	}
	return globalRefetch(*n)
}

// globalRefetch is the person's global tui.refetchMinutes, where 0 or absent
// is the default: no timer. RefetchInterval and CheckStartup both judge it
// here, so the sentence antler config set refuses an edit with is the one
// antler tui refuses to start with.
func globalRefetch(n int) (time.Duration, error) {
	if n == 0 {
		return 0, nil
	}
	if n < MinRefetchMinutes || n > MaxRefetchMinutes {
		return 0, fmt.Errorf("tui.refetchMinutes is %d; it takes a whole number of minutes from %d to %d, "+
			"or 0 (the default) for no timed refetch", n, MinRefetchMinutes, MaxRefetchMinutes)
	}
	return time.Duration(n) * time.Minute, nil
}

// projectRefetch is a project layer's refetchMinutes, where 0 is not a default
// but a stated "no timer here", named as what turns a global timer off.
func projectRefetch(n int, what string) (time.Duration, error) {
	if n == 0 {
		return 0, nil
	}
	if n < MinRefetchMinutes || n > MaxRefetchMinutes {
		return 0, fmt.Errorf("%s is %d; it takes a whole number of minutes from %d to %d, "+
			"or 0 for no timed refetch in this project", what, n, MinRefetchMinutes, MaxRefetchMinutes)
	}
	return time.Duration(n) * time.Minute, nil
}

// CheckStartup runs the checks antler tui makes at start that need no
// server -- RefetchInterval, and ValidateSections when sections are
// declared -- and returns their errors.
//
// It exists for antler config set, which refuses a change antler tui would
// refuse: those checks run at tui start rather than at decode on purpose, so a
// bad value stops only the program that reads it, and that leaves the decoder
// alone unable to say a value is wrong. A tab antler derives is not
// checked here, since one nobody wrote down is dropped rather than refused.
//
// It judges the person's own file and nothing else: the global block as
// written, then every projects entry's tui, whichever project resolves here
// -- not the position-aware board, which would hold a project config's
// sections against an edit of config.json.
func (c *Config) CheckStartup() []error {
	var errs []error
	if _, err := globalRefetch(c.TUI.RefetchMinutes); err != nil {
		errs = append(errs, err)
	}
	if c.TUI.Sections != nil {
		if err := ValidateSections(c.TUI.Sections); err != nil {
			errs = append(errs, err)
		}
	}
	for _, name := range sortedKeys(c.Projects) {
		tb := c.Projects[name].TUI
		if tb == nil {
			continue
		}
		if tb.RefetchMinutes != nil {
			if _, err := projectRefetch(*tb.RefetchMinutes, "projects."+showValue(name)+".tui.refetchMinutes"); err != nil {
				errs = append(errs, err)
			}
		}
		if tb.Sections != nil {
			if err := ValidateSections(tb.Sections); err != nil {
				errs = append(errs, WithBoardOrigin(err, userBoardOrigin(name)))
			}
		}
	}
	return errs
}

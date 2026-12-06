package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Where a project's definition was read from.
const (
	LocationProfile    = "profile"    // a profile's projects block (deprecated)
	LocationCentral    = "central"    // projects/<name>.json in a pack or ~/.config/antler/projects
	LocationRepository = "repository" // .antler/project.json in a clone
)

// ProjectOrganisations is the organisations a project config binds.
type ProjectOrganisations struct {
	// Primary answers every role and takes every write.
	Primary string `json:"primary"`
	// Also is always empty at 3.1 (ruling 2): a non-empty list is refused at
	// a minor this antler knows, and ignored with a warning above it.
	Also []string `json:"also"`
}

// ProjectConfig is one project config file: the same format whether it sits
// centrally or in a clone, where it sits deciding when it applies.
type ProjectConfig struct {
	Schema        SchemaVersion        `json:"-"`
	Warnings      []string             `json:"-"`
	Name          string               `json:"name"`
	Organisations ProjectOrganisations `json:"organisations"`
	Roots         []string             `json:"roots"`
	// Settings stays raw for the same reason Organisation.Defaults does.
	Settings json.RawMessage `json:"settings"`
	// TUI is the project's board, read from schema 3.4 (firstTUISchema).
	TUI *ProjectTUI `json:"tui"`
	// Skills is the project's own skill plugins, read from schema 3.5
	// (firstSkillsSchema) and from a central file only.
	Skills   []string `json:"skills"`
	Origin   string   `json:"-"` // the file
	Location string   `json:"-"`
}

// firstProjectSchema is the schema project configs start at. The document is
// new at it, so it has no legacy: an integer schema is refused, not read
// leniently as a profile's is.
var firstProjectSchema = SchemaVersion{3, 1}

// firstAlsoSchema is the schema at which a non-empty organisations.also is
// accepted. No key was added: "also" was always in the table, refused
// non-empty. A non-empty one is "a new allowed value" (D7), which is a minor
// bump (Phase 3 ruling 2), so an antler older than this ignores it with a
// warning -- the safe direction, since the primary still answers and takes
// every write.
var firstAlsoSchema = SchemaVersion{3, 3}

// firstTUISchema is the schema at which a project config carries a board,
// "tui". It is "a new optional field" (D7), so a minor bump: an antler older
// than this ignores the block with the higher-minor warning, which is the safe
// direction -- the person's own board is drawn.
var firstTUISchema = SchemaVersion{3, 4}

// firstSkillsSchema is the schema at which a central project config names
// its skill plugins, "skills": a new optional field (D7), so an older antler
// ignores it with the higher-minor warning -- the safe direction, since a
// skill not enabled is a skill missing, never one loaded where it should not be.
var firstSkillsSchema = SchemaVersion{3, 5}

// firstHideSchema is the schema at which a project's tui carries "hide": a
// new optional field, so an older antler ignores it with the higher-minor
// warning and shows the tab -- the safe direction.
var firstHideSchema = SchemaVersion{3, 7}

// projectConfigKeys is every key a project config may carry, and the schema
// that introduced it. Like profileKeys it is the decoder's tags written down
// a second time on purpose, and TestTheSchemaMinorIsBumpedWithEveryNewField
// holds the two together. The contents of "settings" are not listed: their
// keys belong to each command.
var projectConfigKeys = []profileKey{
	{"schema", SchemaVersion{3, 1}},
	{"name", SchemaVersion{3, 1}},
	{"organisations", SchemaVersion{3, 1}},
	{"organisations.primary", SchemaVersion{3, 1}},
	{"organisations.also", SchemaVersion{3, 1}},
	{"roots", SchemaVersion{3, 1}},
	{"settings", SchemaVersion{3, 1}},
	{"tui", SchemaVersion{3, 4}},
	{"tui.sections", SchemaVersion{3, 4}},
	{"tui.refetchMinutes", SchemaVersion{3, 4}},
	{"tui.hide", SchemaVersion{3, 7}},
	{"skills", SchemaVersion{3, 5}},
}

// projectConfigTable is the project config for the shared key walk:
// "organisations" is one object here, not a map of named entries.
var projectConfigTable = keyTable{
	noun:     "a project config",
	keys:     projectConfigKeys,
	sections: map[string]string{"organisations": `"organisations"`, "tui": `"tui"`},
	keyed:    map[string]bool{},
	// A clone's file is untrusted: the first of two repeated settings keys
	// is what a reviewer reads, and the last is what the decoder applies.
	// The same holds for a board: a section repeating "from" would show a
	// reviewer one organisation while the decoder reads another.
	deepDuplicates: map[string]bool{"settings": true, "tui": true},
}

// forbiddenProjectKeys may not appear anywhere in a project config (ruling
// 4). A cloned file is untrusted input: what reaches a server, with which
// credential, and whether the toolchain may leave a trace in a client's
// repository are an organisation's own profile's to say.
var forbiddenProjectKeys = []string{"sources", "host", "hosts", "credentialKey", "contract", "trace"}

// forbiddenWhy completes a forbidden-key refusal.
const forbiddenWhy = ": sources, hosts, credential keys and contracts are declared only by an organisation's profile, and trace only by the organisation itself"

// Ruling 3: each key a later phase will read is refused by name, saying what
// to do instead, because accepting it and doing nothing would lie. "tui" is
// read from firstTUISchema, so below it the refusal says which schema to write.
var tuiRefusal = fmt.Sprintf(`a project's board is read from schema %s; write "schema": "%s"`, firstTUISchema, firstTUISchema)

// skillsRefusal is "skills" below the schema that reads it.
var skillsRefusal = fmt.Sprintf(`a project's skill plugins are read from schema %s; write "schema": "%s"`, firstSkillsSchema, firstSkillsSchema)

// repoSkillsRefusal is "skills" in a repository's own project config
// (follow-up ruling 16): such a file never enters the catalog, so install.sh
// could not act on it, and a cloned repository must not choose what loads in
// it anyway.
const repoSkillsRefusal = `"skills" is read only from a central project config: a cloned repository does not choose which skills load in it. ` +
	`Under trace: tracked, commit the plugin to the repository's .claude/settings.json instead, or list it in the project's central config`

// tuiLookRefusal refuses a project's tui.theme or tui.mouse at a minor this
// antler knows: how a terminal looks stays personal and global.
const tuiLookRefusal = `how a terminal looks is a fact about you, not a project; keep it in your own config.json "tui" block`

// tuiHideRefusal is "tui.hide" below the schema that reads it.
var tuiHideRefusal = fmt.Sprintf(`a project's hidden tabs are read from schema %s; write "schema": "%s"`, firstHideSchema, firstHideSchema)

// projectKeyRefusals replace the generic hint for a key the person most
// likely meant something by: a top-level key, or a personal one under tui.
var projectKeyRefusals = map[string]string{
	"tui":          tuiRefusal,
	"tui.hide":     tuiHideRefusal,
	"tui.theme":    tuiLookRefusal,
	"tui.mouse":    tuiLookRefusal,
	"skills":       skillsRefusal,
	"organisation": `write "organisations": {"primary": ...}`,
}

// projectNamePattern is ruling 5's name: it reaches antler context,
// install.sh's |-separated lines and a pack's file paths, so no ':', '/',
// '|', whitespace, control character or leading dot is possible.
var projectNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)

// ParseProjectConfig reads one project config. location is LocationCentral
// or LocationRepository; for central, origin's base name must be <name>.json.
// Cross-document checks (is the organisation installed, trace) are the
// catalog's, not this function's.
func ParseProjectConfig(raw []byte, origin, location string) (*ProjectConfig, error) {
	// shown is origin as messages print it: a checkout's directory name is
	// whoever made it's text.
	shown := showValue(origin)
	fail := func(format string, a ...any) error {
		return fmt.Errorf("project config %s: "+format, append([]any{shown}, a...)...)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil || top == nil {
		return nil, fail("not a JSON object")
	}
	// Before anything that could be lenient: a higher minor turns an unknown
	// key into a warning, and a forbidden key must never become one.
	if bad := forbiddenPaths(raw); len(bad) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "project config %s:", shown)
		for _, p := range bad {
			fmt.Fprintf(&b, "\n  %q may not appear in a project config%s", p, forbiddenWhy)
		}
		return nil, fmt.Errorf("%s", b.String())
	}
	// Job paths steer reads on a company-wide server, so like a host they come
	// only from an organisation's profile or a central project config.
	if location == LocationRepository {
		if bad := jenkinsSettingsPaths(top); len(bad) > 0 {
			var b strings.Builder
			fmt.Fprintf(&b, "project config %s:", shown)
			for _, p := range bad {
				fmt.Fprintf(&b, "\n  %q may not appear in a project config in a repository%s", p, repoJenkinsWhy)
			}
			return nil, fmt.Errorf("%s", b.String())
		}
	}
	if dups := duplicateKeys(raw, projectConfigTable); len(dups) > 0 {
		return nil, fmt.Errorf("project config %s:\n  %s", shown, strings.Join(dups, "\n  "))
	}

	v, legacy, err := ParseSchemaVersion(top["schema"])
	if err != nil {
		return nil, fail("%w", err)
	}
	switch {
	case v.Major > CurrentSchema.Major:
		return nil, fail("schema %s is newer than this antler, which reads up to %s; update antler", v, CurrentSchema)
	case legacy || v.Less(firstProjectSchema):
		return nil, fail(`project configs start at schema %s; write "schema": "%s"`, firstProjectSchema, firstProjectSchema)
	}
	higherMinor := CurrentSchema.Less(v)

	// A case variant is decoded, so it is refused at every minor rather than
	// called ignored.
	if variants := caseVariantKeys(top, projectConfigTable); len(variants) > 0 {
		return nil, fmt.Errorf("project config %s:\n  %s", shown, strings.Join(variants, "\n  "))
	}
	// Before the unknown-key walk: below 3.5 that would tell a cloned
	// repository to write "3.5", as though its list would then count.
	if location == LocationRepository && listsSkills(top["skills"]) {
		return nil, fail("%s", repoSkillsRefusal)
	}
	var warnings []string
	known := knownKeysAt(projectConfigKeys, v)
	bad := unknownKeys(top, projectConfigTable, known)
	if len(bad) > 0 {
		if higherMinor {
			warnings = append(warnings, higherMinorWarning("project config", shown, v, bad))
		} else {
			return nil, unknownKeysError("project config", shown, v, bad, func(k string) string {
				for key, why := range projectKeyRefusals {
					if strings.EqualFold(k, key) {
						return why
					}
				}
				return knownKeysHint(k, projectConfigTable, known)
			})
		}
	}

	// A newer minor's tui keys are taken out before the typed decode, whose
	// blocks are strict. A key directly under tui changes no list, so it is
	// ignored with the warning above. A key inside a section is remembered on
	// the section, which antler tui refuses by title: drawing it without the
	// key would show a broader list under a title claiming a filter.
	var unread map[int][]string
	if higherMinor {
		var err error
		if raw, unread, err = stripHigherMinorTUI(top, raw); err != nil {
			return nil, fail("%w", showErr(err))
		}
		if len(unread) > 0 {
			var paths []string
			for i, keys := range unread {
				for _, k := range keys {
					paths = append(paths, fmt.Sprintf("tui.sections[%d].%s", i, k))
				}
			}
			sort.Strings(paths)
			warnings = append(warnings, higherMinorWarning("project config", shown, v, paths))
		}
	}

	// Before the typed decode, whose sentence for a wrong type names a Go
	// field rather than the key the person wrote. At a higher minor what
	// this antler cannot read is dropped, so the decode never sees it.
	if skills, ignored, err := checkProjectSkills(top["skills"], higherMinor); err != nil {
		return nil, fail("%w", err)
	} else if len(ignored) > 0 {
		warnings = append(warnings, higherMinorWarning("project config", shown, v, ignored))
		if skills == nil {
			delete(top, "skills")
		} else if top["skills"], err = json.Marshal(skills); err != nil {
			return nil, fail("%w", err)
		}
		if raw, err = json.Marshal(top); err != nil {
			return nil, fail("%w", err)
		}
	}

	// Every key the typed decode can fill is known at v: a case variant is
	// refused above, and an unknown key has no field to land in.
	var p ProjectConfig
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fail("%w", showErr(err))
	}
	if p.TUI != nil {
		for i, keys := range unread {
			if i < len(p.TUI.Sections) {
				p.TUI.Sections[i].unread = keys
			}
		}
	}
	p.Schema, p.Origin, p.Location = v, origin, location
	if !projectNamePattern.MatchString(p.Name) {
		return nil, fail(`name %q is not a project name: lower-case letters, digits, ".", "_" and "-", starting with a letter or digit, at most 63`, p.Name)
	}
	if location == LocationCentral {
		if base := filepath.Base(origin); base != p.Name+".json" {
			return nil, fail(`the file is named %q but declares "name": %q; a central project config is named <name>.json`, base, p.Name)
		}
	}
	if p.Organisations.Primary == "" {
		return nil, fail(`names no organisation; write "organisations": {"primary": "<name>"}`)
	}
	// primary is echoed in warnings and reaches antler context; no profile
	// rule constrains an organisation's name, so this one asks only that it
	// cannot break or disguise a line.
	if !SafeName(p.Organisations.Primary) {
		return nil, fail(`organisations.primary %q holds a character that is not printable`, p.Organisations.Primary)
	}
	// No profile may declare a name holding "|" (pipeInName), so one here
	// could only ever name nothing -- and install.sh and doctor.sh print
	// every bound organisation into a |-separated line. Refused where it is
	// written rather than left to each script to step around.
	if strings.Contains(p.Organisations.Primary, "|") {
		return nil, fail("%w", pipeInName(fmt.Sprintf("organisations.primary %q", p.Organisations.Primary)))
	}
	for _, o := range p.Organisations.Also {
		if !SafeName(o) {
			return nil, fail("%w", unprintableName("organisations.also entry", o))
		}
		if strings.Contains(o, "|") {
			return nil, fail("%w", pipeInName(fmt.Sprintf("organisations.also entry %q", o)))
		}
	}
	if len(p.Organisations.Also) > 0 {
		if v.Less(firstAlsoSchema) {
			return nil, fail(`organisations.also: binding more than one organisation needs schema %s; write "schema": "%s"`, firstAlsoSchema, firstAlsoSchema)
		}
		seen := map[string]bool{p.Organisations.Primary: true}
		for _, o := range p.Organisations.Also {
			// "also" names organisations and nothing else: a qualifier
			// would read as though a project could be bound here.
			if bare, ok := strings.CutPrefix(o, "org:"); ok || strings.HasPrefix(o, "project:") {
				if !ok {
					bare = strings.TrimPrefix(o, "project:")
				}
				return nil, fail(`organisations.also entry %q is qualified; "also" names organisations only, so write %q`, o, bare)
			}
			if o == p.Organisations.Primary {
				return nil, fail(`organisations.also names the primary %q; a project binds it once`, o)
			}
			if seen[o] {
				return nil, fail(`organisations.also names %q twice`, o)
			}
			seen[o] = true
		}
	}
	for _, r := range p.Roots {
		if strings.ContainsFunc(r, unsafeInRoot) {
			return nil, fail(`roots entry %q holds a character that is not printable, or "|"`, r)
		}
	}
	if err := checkProjectSettings(p.Settings); err != nil {
		return nil, fail("%w", err)
	}
	if bytes.Equal(bytes.TrimSpace(p.Settings), []byte("null")) {
		p.Settings = nil
	}
	p.Warnings = warnings
	return &p, nil
}

// stripHigherMinorTUI takes out of a newer minor's tui block every key this
// antler cannot read: each key directly under tui that this antler's schema
// does not name, and each unknown key inside a section. It answers
// the document to decode -- raw itself when nothing changed -- and the keys
// taken out of each section. The forbidden scan, the duplicate check and the
// case-variant check have all run on the original bytes, so re-encoding the
// document here hides nothing from them.
func stripHigherMinorTUI(top map[string]json.RawMessage, raw []byte) ([]byte, map[int][]string, error) {
	tuiRaw, ok := top["tui"]
	if !ok {
		return raw, nil, nil
	}
	changed := false
	var block map[string]json.RawMessage
	if json.Unmarshal(tuiRaw, &block) != nil || block == nil {
		return raw, nil, nil
	}
	// The block's own keys, not the walk's bad paths: a key holding a dot
	// ("a.b") reads in bad exactly like a nested path, and left in place it
	// stops the file at the strict decoder. bad still carries the warning.
	known := knownKeysAt(projectConfigKeys, CurrentSchema)
	for k := range block {
		if !known["tui."+k] {
			delete(block, k)
			changed = true
		}
	}
	if changed {
		b, err := json.Marshal(block)
		if err != nil {
			return nil, nil, err
		}
		tuiRaw = b
	}
	var unread map[int][]string
	if _, ok := block["sections"]; ok {
		out, stripped, err := stripUnreadSectionKeys(tuiRaw)
		if err != nil {
			return nil, nil, err
		}
		if len(stripped) > 0 {
			tuiRaw, unread, changed = out, stripped, true
		}
	}
	if !changed {
		return raw, nil, nil
	}
	top["tui"] = tuiRaw
	out, err := json.Marshal(top)
	if err != nil {
		return nil, nil, err
	}
	return out, unread, nil
}

// unsafeInRoot is a rune a root may not hold. A root reaches install.sh's
// |-separated lines and antler context's output: "|" splits a line, and
// unsafeRune's runes start a new one or make it read as something else.
func unsafeInRoot(r rune) bool {
	return r == '|' || unsafeRune(r)
}

// checkProjectSettings: settings, when present, are sections keyed by source
// kind, each an object.
func checkProjectSettings(raw json.RawMessage) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	const why = `settings are sections keyed by source kind, such as "jira"`
	var sections map[string]json.RawMessage
	if raw[0] != '{' || json.Unmarshal(raw, &sections) != nil {
		return fmt.Errorf("settings is not an object; %s", why)
	}
	names := make([]string, 0, len(sections))
	for k := range sections {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if s := bytes.TrimSpace(sections[k]); len(s) == 0 || s[0] != '{' {
			return fmt.Errorf("settings.%s is not an object; %s", showValue(k), why)
		}
	}
	return nil
}

// repoJenkinsWhy completes the refusal of a jenkins section in a repository's
// own project config.
const repoJenkinsWhy = ": the jenkins section (folders and job paths) is declared only by an organisation's profile or a central project config"

// jenkinsSettingsPaths names the jenkins section(s) a project config's
// settings carries, spelled as written, sorted. The comparison folds case
// because encoding/json would match "Jenkins" to the same section name.
func jenkinsSettingsPaths(top map[string]json.RawMessage) []string {
	var found []string
	for k, v := range top {
		if !strings.EqualFold(k, "settings") {
			continue
		}
		var sections map[string]json.RawMessage
		if json.Unmarshal(v, &sections) != nil {
			continue
		}
		for name := range sections {
			if strings.EqualFold(name, "jenkins") {
				found = append(found, k+"."+name)
			}
		}
	}
	sort.Strings(found)
	return found
}

// forbiddenPaths answers every object key, at any depth, that the decoder
// would match to a forbidden name -- "settings.jira.host" -- sorted, each
// once. An array's elements share their array's path.
//
// It reads tokens rather than a decoded map so that a key in the EARLIER of
// two repeated objects is seen too: a map keeps only the last. The
// comparison is strings.EqualFold, as caseVariantKeys' is, because
// encoding/json matches "credentialkey" -- and "hoſt" -- to a field it
// would otherwise refuse.
//
// Malformed JSON yields what was found before the fault: the caller has
// already decoded the document once.
func forbiddenPaths(raw []byte) []string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	found := map[string]bool{}
	var value func(path string) error
	value = func(path string) error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok {
		case json.Delim('{'):
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return err
				}
				k, _ := kt.(string)
				child := k
				if path != "" {
					child = path + "." + k
				}
				for _, f := range forbiddenProjectKeys {
					if strings.EqualFold(k, f) {
						found[child] = true
					}
				}
				if err := value(child); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		case json.Delim('['):
			for dec.More() {
				if err := value(path); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		}
		return nil
	}
	_ = value("")
	out := make([]string, 0, len(found))
	for p := range found {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// Bound is the organisations the file binds: primary, then also.
func (p *ProjectConfig) Bound() []string {
	return append([]string{p.Organisations.Primary}, p.Organisations.Also...)
}

// Project is the catalog's view of it (Location and Origin carried).
func (p *ProjectConfig) Project() Project {
	return Project{
		Name:         p.Name,
		Organisation: p.Organisations.Primary,
		Also:         append([]string(nil), p.Organisations.Also...),
		Roots:        p.Roots,
		Settings:     p.Settings,
		TUI:          p.TUI,
		Skills:       append([]string(nil), p.Skills...),
		Location:     p.Location,
		Origin:       p.Origin,
	}
}

// listsSkills is whether a "skills" value chooses anything: absent, null
// and [] do not. Anything else -- a list with entries, or a value of the
// wrong kind -- is a repository trying to say what loads in it.
func listsSkills(raw json.RawMessage) bool {
	switch {
	case raw == nil || jsonKind(raw) == "null":
		return false
	case jsonKind(raw) == "an array":
		var items []json.RawMessage
		return json.Unmarshal(raw, &items) != nil || len(items) > 0
	}
	return true
}

// checkProjectSkills reads a central project config's "skills": project-
// <project> plugin names, each once. At a known minor anything else is the
// refusal. At a higher minor (lenient) it is dropped instead, each dropped
// path in ignored, and skills is what is left -- nil when the value was not
// a list at all: a newer minor may allow a shape this one does not know,
// and a skill not enabled is the safe direction.
func checkProjectSkills(raw json.RawMessage, lenient bool) (skills, ignored []string, err error) {
	if raw == nil || jsonKind(raw) == "null" {
		return nil, nil, nil
	}
	var items []json.RawMessage
	if k := jsonKind(raw); k != "an array" {
		if lenient {
			return nil, []string{"skills"}, nil
		}
		return nil, nil, fmt.Errorf(`"skills" is %s; it is a list of project skill plugin names, each project-<project>`, k)
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, nil, fmt.Errorf(`"skills" is not a list of names: %w`, showErr(err))
	}
	skills = []string{}
	seen := map[string]bool{}
	for i, item := range items {
		var why error
		var s string
		if json.Unmarshal(item, &s) != nil {
			why = fmt.Errorf(`"skills" holds %s at position %d; each entry is a plugin name`, jsonKind(item), i+1)
		} else {
			switch name, isProject := strings.CutPrefix(s, "project-"); {
			case strings.HasPrefix(s, "org-"):
				why = fmt.Errorf(`skills entry %q is an organisation's plugin; an organisation's skills follow the organisations a project binds, never a list`, s)
			case !isProject || !projectNamePattern.MatchString(name):
				why = fmt.Errorf(`skills entry %q is not a project skill plugin; write project-<project>, as a pack names its plugins/project-<project>/`, s)
			case seen[s]:
				why = fmt.Errorf(`skills names %q twice`, s)
			}
		}
		switch {
		case why == nil:
			seen[s] = true
			skills = append(skills, s)
		case lenient:
			ignored = append(ignored, fmt.Sprintf("skills[%d]", i))
		default:
			return nil, nil, why
		}
	}
	return skills, ignored, nil
}

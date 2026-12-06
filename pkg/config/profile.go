package config

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Role is what an organisation needs filled, named neutrally.
//
// Neutral because the product behind it varies: `issues` is Jira here and
// GitLab Issues elsewhere. Naming the roles after the products would make
// every non-Atlassian source a code change instead of a config change, which
// is the whole point of the model.
type Role string

const (
	RoleIssues Role = "issues"
	RoleCode   Role = "code"
	RoleWiki   Role = "wiki"
	// RoleCI is build status, plus a rebuild, a run and an abort (Jenkins first). It
	// arrived at schema 3.6, so an older reader treats it as an unknown role --
	// see roleSince.
	RoleCI Role = "ci"
)

// Roles in the order anything printing them should print them. Go randomises
// map iteration and this order reaches `antler context`'s output.
var AllRoles = []Role{RoleIssues, RoleCode, RoleWiki, RoleCI}

// roleSince is the schema that introduced a role, for the roles added after
// 3.0. A role is "known" only at or below CurrentSchema, so a reader pinned
// at an older minor drops a newer document's role with the usual warning
// instead of refusing the whole profile.
var roleSince = map[Role]SchemaVersion{RoleCI: {3, 6}}

// roleKnown is whether this build reads r at its CurrentSchema.
func roleKnown(r Role) bool {
	for _, a := range AllRoles {
		if a == r {
			since, gated := roleSince[r]
			return !gated || !CurrentSchema.Less(since)
		}
	}
	return false
}

// RoleNotifications is the fourth role a TUI SECTION can name (#127), and it is
// deliberately not an organisation role: it is absent from AllRoles, no
// profile can fill it, and the contract table has no column for it.
//
// A notifications section is `antler log`'s report, and that report is composed
// from two roles an organisation already fills -- the issues search and the
// code host's listings and activity feed -- over the seen marks, which are
// local state rather than a source. So there is no server for a
// "notifications" role to resolve to, and listing it in AllRoles would demand
// a constructor in every contract x role cell for a thing no adapter can be.
// It lives beside the three because config.Section.Role is spelled in this
// vocabulary, and a second type for one extra word would be a second
// vocabulary for the same field.
const RoleNotifications Role = "notifications"

// SectionRoles is every role a TUI section may name: the three an organisation
// fills, then the one composed from them.
var SectionRoles = []Role{RoleIssues, RoleCode, RoleWiki, RoleCI, RoleNotifications}

// Source is one named instance of one system. It is the old Target, renamed:
// "target" described a system ("jira"), where the model now needs a named
// deployment of one ("acme-jira"), so that two can coexist.
type Source struct {
	Name          string `json:"-"`
	Kind          string `json:"kind"`
	Host          string `json:"host"`
	CredentialKey string `json:"credentialKey"`
	// Contract is the contract id this source is held to -- "jira-dc-11". It
	// selects the adapter and drives behaviour.
	//
	// Empty means UNPINNED: the source asserts no server release and resolves
	// to its kind's default contract. There is deliberately no pseudo-id for
	// that case -- unpinned is the absence of a claim, and giving it an id
	// would make doctor.sh report a mismatch where the honest report is "this
	// source asserts nothing yet". Every shipped profile is unpinned (D11).
	Contract string `json:"contract"`
	// Version is the product release -- "11.2.1" -- and drives NOTHING.
	//
	// Behaviour comes from the declaration, never from the version: nothing
	// branches on it, and doctor.sh --dev only lists it beside the source's
	// contract ("declares 11.2.1"), comparing it with nothing the server says.
	// A version that steered a request path would be behaviour no offline test
	// could grade, and `go test ./...` running with no network is not
	// negotiable.
	Version string `json:"version"`
	// Public marks a host that is, in full, a multi-tenant service rather
	// than an organisation's own machine: gitlab.com, github.com.
	//
	// It exists for the boundary test, which derives its search terms from
	// every confidential profile. A private host names the organisation and
	// must never appear in Go source; "gitlab.com" names nobody, appears in
	// perfectly ordinary comments about the GitLab adapter, and deriving a
	// term from it makes the check fire on those -- which is how a boundary
	// test gets switched off. The same reasoning the host-suffix rule already
	// applies to github.com, stated per source instead of guessed at.
	//
	// An Atlassian Cloud site is NOT Public: its host is acme.atlassian.net,
	// which names the organisation in the subdomain even though the domain
	// suffix is shared. See SharedDomain for that case.
	//
	// It says nothing about the credential key or the repositories: those name
	// the organisation whatever the host is, and stay confidential.
	//
	// Its one runtime use is the hint an unreachable host is reported with
	// (transport.NetworkHint): a public host is on the internet, so a VPN is
	// the wrong first question there. It changes no request.
	Public bool `json:"public"`
	// SharedDomain is the part of Host that is shared infrastructure rather
	// than this organisation's own name: "atlassian.net" for a Cloud site at
	// acme.atlassian.net.
	//
	// It exists for the boundary test. That test derives a forbidden term
	// from a host's domain suffix as well as from the host itself, which is
	// right for a private machine (jira.acme.invalid implies acme.invalid is
	// ours) and wrong for a multi-tenant one: deriving "atlassian.net" makes
	// the check fire on every ordinary comment about Atlassian Cloud, which
	// is how a boundary test gets switched off.
	//
	// It is NOT Public. Public says the whole host names nobody, which is
	// true of gitlab.com and false of acme.atlassian.net -- the subdomain
	// names the organisation and must stay caught.
	//
	// No shipped profile sets it: it is unreached groundwork, and the
	// derivation it guards (suffixTermsFor) behaves exactly as it did before
	// for every source that leaves it empty.
	SharedDomain string `json:"sharedDomain"`
	// RequestsPerSecond is the most requests a second antler sends this host,
	// from every antler process on the machine together (pkg/transport's
	// shared.go). Absent means the default pkg/transport keeps for
	// everybody.
	//
	// A budget and not a reading: a host's own X-RateLimit-* headers state
	// what it will tolerate from anyone, which on a shared server is far more
	// than one person's browser should spend, and some hosts send no such
	// header at all. It lives here rather than in Go source because a figure
	// agreed with one organisation's administrators is that organisation's
	// fact.
	RequestsPerSecond float64 `json:"requestsPerSecond,omitempty"`
	// AccountEmail is filled from the USER's config, never from a profile: an
	// account email names a person as well as an organisation, so a shipped
	// profile carrying one would fail the boundary test.
	//
	// Unreached groundwork too, and the design it was written for has since
	// moved -- the superseding one keeps the email with the credential rather
	// than in config. It is carried here rather than deleted because
	// Source.Target() is where a field gets forgotten if it is added back
	// later in four places instead of one; see targetsOf, which had already
	// dropped it once.
	AccountEmail string `json:"-"`
}

// Target is the client-facing view of a source.
//
// It exists so the field list is written once. Four call sites built this
// literal by hand before the Cloud email needed carrying, and a fifth field
// spread across four literals is a field that gets forgotten in one of them.
func (s Source) Target() Target {
	return Target{
		Name:          s.Name,
		Host:          s.Host,
		CredentialKey: s.CredentialKey,
		Kind:          s.Kind,
		AccountEmail:  s.AccountEmail,
		Contract:      s.Contract,
		Public:        s.Public,

		RequestsPerSecond: s.RequestsPerSecond,
	}
}

// Organisation maps a role to a source by name, and carries the settings every
// project under it inherits.
type Organisation struct {
	Name string `json:"-"`
	// Roles is role -> source name. Resolved against the catalog, not here: a
	// profile may legally name a source another profile declares.
	Roles map[Role]string `json:"roles"`
	// AlwaysShowFields sits beside Defaults rather than inside it, at
	// defaults.jira.alwaysShowFields where the design sketch put it.
	//
	// Everything in Defaults is merged into the effective view and printed
	// verbatim by `antler config`, whose output is a byte-exact contract. This
	// key is read by Go and never printed, so inside Defaults it would add a
	// line to that output -- the back-compat golden fails exactly that way.
	// Schema 1 kept the same separation, for the same reason.
	AlwaysShowFields []string `json:"alwaysShowFields"`
	// Defaults stays raw so the effective view keeps the document's key order.
	// Decoding to a map would sort it, and `antler config` prints it verbatim.
	Defaults json.RawMessage `json:"defaults"`
	// Trace is "", "none" or "tracked" as written; "" reads as none. It is
	// declared only where the roles are: an overlay may not carry it, or a
	// distributed field mapping could opt an organisation in.
	//
	// It is json:"-" and read by readOrgStrings from the exact key only.
	// Go's decoder folds case, so a tagged field would also take "Trace" or
	// "TRACE"; the key walk refuses those by name, and this is the second
	// line, so no spelling but "trace" can ever opt an organisation in.
	Trace string `json:"-"`
	// Extends is the organisation this one extends, as written; "" when it
	// extends none. It makes the entry a declaration (Declares), so an
	// overlay can never carry it.
	//
	// It is json:"-" and read by readOrgStrings from the exact key only, for
	// Trace's reason: Go's decoder folds case, so a tagged field would also
	// take "Extends" or "EXTENDS"; the key walk refuses those by name, and
	// this is the second line, so no spelling but "extends" can ever make an
	// organisation inherit another's roles and skills.
	Extends string `json:"-"`
	// Lineage is the organisations this one extends, nearest first. Filled
	// by the catalog, never by a document.
	Lineage []string `json:"-"`
	// RoleFrom is role -> the organisation that filled it, this one or an
	// ancestor. Filled by the catalog.
	RoleFrom map[Role]string `json:"-"`
	// Broken says why the lineage cannot be built; "" when it can. Filled by
	// the catalog. It is the reason alone -- Resolvable says "does not
	// resolve" around it -- and brokenLine is the same fact as the Clashes
	// line says it, which UnresolvedReferences repeats at install.
	Broken     string `json:"-"`
	brokenLine string
	// Overlays are the Defaults of later documents that declared this same
	// organisation WITHOUT roles. They are not a second way to configure: they
	// exist so an imported field mapping adds to an organisation instead of
	// replacing it, which is what assigning into the catalog would do.
	Overlays []json.RawMessage `json:"-"`

	// declared and declaredShow are Roles and AlwaysShowFields as this
	// organisation's own declaration wrote them, recorded by BuildCatalog
	// before resolveLineage replaces Roles and AlwaysShowFields with the
	// flattened values. Flattening reads these for every layer, never a
	// value already flattened, so the order organisations are visited in
	// cannot leak into the result. Unset outside the catalog.
	declared     map[Role]string
	declaredShow []string
}

// Declares is true for a declaration -- an entry with roles or extends --
// and false for an overlay, which only adds defaults to an organisation
// declared elsewhere.
func (o Organisation) Declares() bool { return len(o.Roles) > 0 || o.Extends != "" }

// Project belongs to one organisation and narrows its settings.
type Project struct {
	Name         string `json:"-"`
	Organisation string `json:"organisation"`
	// Also is a project config's organisations.also: the organisations it
	// binds beside the primary, read-only unless named. A profile's
	// deprecated projects block never carries one, which is why it is
	// json:"-" -- the profile decoder and its key table stay as they were.
	Also  []string `json:"-"`
	Roots []string `json:"roots"`
	// Settings stays raw for the same reason Organisation.Defaults does.
	Settings json.RawMessage `json:"settings"`
	// TUI is a project config's board. A profile's deprecated projects block
	// never carries one, which is why it is json:"-", as Also is.
	TUI *ProjectTUI `json:"-"`
	// Skills is a central project config's skill plugins. A profile's
	// deprecated projects block never carries one, which is why it is
	// json:"-", as Also is.
	Skills []string `json:"-"`
	// Location says where the definition was read from: LocationProfile,
	// LocationCentral or LocationRepository. Empty only on a skipped pack's
	// leniently read claim.
	Location string `json:"-"`
	// Origin is the file the definition was read from: the profile for a
	// projects block, the project config otherwise. Catalog.Origin is not
	// it: applyUserProjects appends the user's file to that one.
	Origin string `json:"-"`
}

// Bound is the organisations the project binds: its primary, then every
// "also" in file order.
func (p Project) Bound() []string {
	return append([]string{p.Organisation}, p.Also...)
}

// Document is one profile file: schema 2.0 up to CurrentSchema.
type Document struct {
	// Schema is filled by parseDocument from the raw value rather than by the
	// decoder, because it has two spellings: "3.0" and the integer 3.
	Schema SchemaVersion `json:"-"`
	// Legacy is true when the document spelled its schema as an integer,
	// which every profile written before minors existed did.
	Legacy bool `json:"-"`
	// Warnings are keys this document carries that this antler ignores: a
	// newer minor's, or any unknown key under the lenient integer spelling.
	// BuildCatalog folds them into Clashes, which is where antler context
	// and context --list already say what is wrong with the profiles.
	Warnings []string `json:"-"`
	Name     string   `json:"name"`
	// Confidential marks a profile whose values must never reach Go source.
	// TestNoCompanySpecificValueInGoSource derives its search terms only from
	// confidential profiles: a personal profile's host is github.com, which
	// appears in every import line in the repo, and deriving a term from it
	// would make the boundary test fire on everything and be switched off.
	Confidential  bool                    `json:"confidential"`
	Description   string                  `json:"description"`
	Sources       map[string]Source       `json:"sources"`
	Organisations map[string]Organisation `json:"organisations"`
	Projects      map[string]Project      `json:"projects"`

	// Origin is where this document was read from, for `antler context --list`
	// and for naming the file in a clash.
	Origin string `json:"-"`

	// Unloaded marks a skipped pack's claims (SkippedPack): what it declares,
	// read leniently, for the credential-key rule and ruling 5 -- and nothing
	// else. It is never resolved against, since nothing of it loads.
	Unloaded bool `json:"-"`
}

// ParseProfile validates one profile document the way discovery does, for a
// caller installing one (`antler profile import`). origin names it in errors.
func ParseProfile(raw []byte, origin string) (*Document, error) { return parseDocument(raw, origin) }

// parseDocument reads one profile document and validates what can be checked
// without the rest of the catalog.
//
// Cross-document references are deliberately NOT checked here: the search path
// unions several profiles, and an organisation may legally name a source that
// another document declares. Those checks belong to the catalog.
func parseDocument(raw []byte, origin string) (*Document, error) {
	// shown is origin as messages print it: a pack's file name is its
	// author's text.
	shown := showValue(origin)
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, fmt.Errorf("parsing profile %s: %w", shown, showErr(err))
	}
	if dups := duplicateKeys(raw, profileTable); len(dups) > 0 {
		return nil, fmt.Errorf("profile %s:\n  %s", shown, strings.Join(dups, "\n  "))
	}
	v, legacy, err := ParseSchemaVersion(top["schema"])
	if err != nil {
		return nil, fmt.Errorf("profile %s: %w", shown, err)
	}
	if v.Major > CurrentSchema.Major {
		// A profile is configuration a person installs, and it can come from
		// a newer antler than the one reading it (#258). Saying which is
		// newer is the difference between "fix the file" and "update the
		// tool". A higher MINOR of the current major is not refused: a minor
		// only adds optional fields, and the key walk warns about those.
		return nil, fmt.Errorf("profile %s: schema %s is newer than this antler, which reads up to %s; update antler",
			shown, v, CurrentSchema)
	}
	if v.Major < oldestSchemaMajor || (v.Major == oldestSchemaMajor && v.Minor > 0) {
		return nil, fmt.Errorf("profile %s: schema %s is not supported; this antler reads schema 2 to %s",
			shown, v, CurrentSchema)
	}
	warnings, err := checkProfileKeys(top, v, legacy, origin)
	if err != nil {
		return nil, err
	}
	var d Document
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("parsing profile %s: %w", shown, showErr(err))
	}
	d.Schema, d.Legacy, d.Warnings = v, legacy, warnings
	if d.Name == "" {
		return nil, fmt.Errorf("profile %s: missing \"name\"", shown)
	}
	d.Origin = origin
	// trace and extends are read from their exact keys, before the names
	// are checked, since extends is a name too.
	known := knownProfileKeys(v)
	traces, err := readOrgStrings(top, "trace", known["organisations.*.trace"])
	if err != nil {
		return nil, fmt.Errorf("profile %s: %w", shown, err)
	}
	extends, err := readOrgStrings(top, "extends", known["organisations.*.extends"])
	if err != nil {
		return nil, fmt.Errorf("profile %s: %w", shown, err)
	}
	// Where this schema does not read extends, which entries carried it
	// anyway: only to word the refusal of an entry it would have declared.
	ignoredExtends := map[string]bool{}
	if !known["organisations.*.extends"] {
		ignoredExtends = orgKeyPresent(top, "extends")
	}
	for name, o := range d.Organisations {
		o.Trace, o.Extends = traces[name], extends[name]
		d.Organisations[name] = o
	}
	if err := checkDeclaredNames(&d); err != nil {
		return nil, fmt.Errorf("profile %s: %w", shown, err)
	}
	// Names live in the map keys; copying them onto the values is what lets a
	// Source or Project be passed around on its own and still say what it is.
	for name, s := range d.Sources {
		if s.Kind == "" {
			return nil, fmt.Errorf("profile %s: source %q has no kind", shown, name)
		}
		if s.Host == "" {
			return nil, fmt.Errorf("profile %s: source %q has no host", shown, name)
		}
		s.Name = name
		d.Sources[name] = s
	}
	for name, o := range d.Organisations {
		// No roles and no extends is legal when the entry carries defaults:
		// that is an OVERLAY, which is what `antler fields import`
		// distributes -- a field mapping for an organisation some other
		// profile declares. The catalog merges it rather than replacing. An
		// entry with none of the three is still a mistake -- it declares
		// nothing at all.
		if !o.Declares() && len(o.Defaults) == 0 {
			if ignoredExtends[name] {
				// The Phase 1 warning says extends is ignored; the refusal
				// says that is why the entry declares nothing, rather than
				// denying the extends the reader can see in the file.
				return nil, fmt.Errorf("profile %s: organisation %q declares neither roles nor defaults, and its extends is ignored at schema %s, which predates it; declare \"schema\": %q to use extends",
					shown, name, writtenSchema(v, legacy), firstExtendsSchema.String())
			}
			return nil, fmt.Errorf("profile %s: organisation %q declares neither roles, extends nor defaults", shown, name)
		}
		for r := range o.Roles {
			if roleKnown(r) {
				continue
			}
			// A higher minor only adds allowed values: a role this build
			// does not read is dropped with the walk's warning, as an
			// unknown key is, rather than taking every command down.
			if CurrentSchema.Less(v) {
				delete(o.Roles, r)
				d.Warnings = append(d.Warnings, higherMinorWarning("profile", shown, v,
					[]string{fmt.Sprintf("organisations.%s.roles.%s", name, r)}))
				continue
			}
			return nil, fmt.Errorf("profile %s: organisation %q names unknown role %q", shown, name, r)
		}
		if err := checkTrace(o); err != nil {
			return nil, fmt.Errorf("profile %s: organisation %q: %w", shown, name, err)
		}
		// Present, even as "": an explicit empty extends is refused rather
		// than read as extending nothing.
		if _, present := extends[name]; present {
			if err := checkExtends(name, o.Extends); err != nil {
				return nil, fmt.Errorf("profile %s: organisation %q: %w", shown, name, err)
			}
		}
		o.Name = name
		d.Organisations[name] = o
	}
	for name, p := range d.Projects {
		if p.Organisation == "" {
			return nil, fmt.Errorf("profile %s: project %q names no organisation", shown, name)
		}
		p.Name, p.Location, p.Origin = name, LocationProfile, origin
		d.Projects[name] = p
	}
	return &d, nil
}

// checkDeclaredNames refuses a name the document declares -- its own, a
// source's, an organisation's, a project's -- or names -- a role's source, a
// project's organisation -- or a source's kind, host, credentialKey or
// contract, that holds a rune SafeName refuses. A name is
// printed by every listing and message about it, so refusing it here closes
// the echo at its source rather than at each printer. Walked in sorted order
// so the first refusal is the same on every run.
func checkDeclaredNames(d *Document) error {
	if !SafeName(d.Name) {
		return unprintableName("name", d.Name)
	}
	for _, n := range sortedKeys(d.Sources) {
		if !SafeName(n) {
			return unprintableName("source", n)
		}
		// A source's values are printed on every row that names it -- the
		// role rows of antler context, the sources listing -- and none of
		// them can legitimately hold an unprintable rune: a hostname, a
		// kind, a credential service name and a contract id are all plain
		// text. Refused here for the reason the names are.
		s := d.Sources[n]
		for _, f := range []struct{ key, value string }{
			{"kind", s.Kind}, {"host", s.Host}, {"credentialKey", s.CredentialKey}, {"contract", s.Contract},
		} {
			if !SafeName(f.value) {
				return unprintableName(fmt.Sprintf("source %q %s", n, f.key), f.value)
			}
		}
	}
	for _, n := range sortedKeys(d.Organisations) {
		if !SafeName(n) {
			return unprintableName("organisation", n)
		}
		if strings.Contains(n, "|") {
			return pipeInName(fmt.Sprintf("organisation %q", n))
		}
		roles := d.Organisations[n].Roles
		for _, r := range AllRoles {
			if src, ok := roles[r]; ok && !SafeName(src) {
				return unprintableName(fmt.Sprintf("organisation %q role %s names source", n, r), src)
			}
		}
		if ext := d.Organisations[n].Extends; !SafeName(ext) {
			return unprintableName(fmt.Sprintf("organisation %q extends", n), ext)
		} else if strings.Contains(ext, "|") {
			return pipeInName(fmt.Sprintf("organisation %q extends %q, which", n, ext))
		}
	}
	for _, n := range sortedKeys(d.Projects) {
		if !SafeName(n) {
			return unprintableName("project", n)
		}
		if o := d.Projects[n].Organisation; !SafeName(o) {
			return unprintableName(fmt.Sprintf("project %q names organisation", n), o)
		} else if strings.Contains(o, "|") {
			return pipeInName(fmt.Sprintf("project %q names organisation %q, which", n, o))
		}
	}
	return nil
}

// checkExtends refuses an extends value that cannot name another
// organisation: empty, qualified as a ref, or the organisation's own name.
// Whether it names an organisation that is installed is the catalog's
// question, since the parent may be declared by another profile.
func checkExtends(name, ext string) error {
	if ext == "" {
		return fmt.Errorf("extends names no organisation; remove it or name the organisation")
	}
	for _, prefix := range []string{"project:", "org:"} {
		if bare, ok := strings.CutPrefix(ext, prefix); ok {
			if bare == "" {
				// A bare qualifier names nothing, which is the empty
				// value's refusal rather than a hint to write "".
				return fmt.Errorf("extends names no organisation; remove it or name the organisation")
			}
			return fmt.Errorf("extends names an organisation; write %q", bare)
		}
	}
	if ext == name {
		return fmt.Errorf("extends itself")
	}
	return nil
}

// pipeInName is the refusal for an organisation name holding a "|". It is
// printable, so SafeName passes it, but an organisation's name is printed
// into install.sh's and doctor.sh's |-separated lines as org-<name>@<pack>,
// where it would forge a field. what ends where "holds" reads on.
func pipeInName(what string) error {
	return fmt.Errorf(`%s holds a "|", which no organisation name may: install.sh and doctor.sh split their lines on it`, what)
}

// unprintableName is the refusal for a declared name SafeName refuses, the
// name shown escaped.
func unprintableName(what, name string) error {
	return fmt.Errorf("%s %s holds a character that is not printable", what, showValue(name))
}

// sortedKeys is used wherever a map has to be walked in a stable order, which
// is anywhere the result reaches output or a merge.
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// defaultOrganisation is the one a bare profile means: the organisation named
// after the profile, else the only one there is.
//
// Temporary, and only for ApplyProfile. Once resolution lands, which
// organisation is active is the six rules' answer, not a guess made here.
func (d *Document) defaultOrganisation() (Organisation, error) {
	if o, ok := d.Organisations[d.Name]; ok {
		return o, nil
	}
	if len(d.Organisations) == 1 {
		for _, o := range d.Organisations {
			return o, nil
		}
	}
	return Organisation{}, fmt.Errorf("profile %q declares %d organisations and none named %q, so none is implied",
		d.Name, len(d.Organisations), d.Name)
}

// targetsFor flattens an organisation's roles into the target list the rest of
// the tool still expects.
//
// A target is named for its source's KIND, not the source's own name: whoami
// prints that column and the parity fixture compares it byte for byte, so
// "jira" has to keep saying "jira" until whoami is deliberately changed.
// Walked in AllRoles order because Go randomises map iteration and this order
// reaches output.
func (d *Document) targetsFor(org Organisation) []Target {
	var out []Target
	for _, role := range AllRoles {
		srcName, ok := org.Roles[role]
		if !ok {
			continue
		}
		s, ok := d.Sources[srcName]
		if !ok {
			continue // a dangling role is the catalog's to report, not this
		}
		out = append(out, Target{
			Name:          s.Kind,
			Host:          s.Host,
			CredentialKey: s.CredentialKey,
			Kind:          s.Kind,

			RequestsPerSecond: s.RequestsPerSecond,
		})
	}
	return out
}

func (c *Config) Target(name string) (Target, bool) {
	for _, t := range c.Targets {
		if t.Name == name {
			return t, true
		}
	}
	return Target{}, false
}

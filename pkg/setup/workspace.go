package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/jsonorder"
)

// Source is one source of a workspace, as setup writes it: the six keys a
// profile's source may carry that setup keeps (A7), and no other.
type Source struct {
	Name, Kind, Host, CredentialKey, Contract, SharedDomain string
	Public                                                  bool
}

// Workspace is a profile holding one organisation named like the profile
// (D2): what the wizard and the flag commands read, change and write back.
// Roles maps a role to a source name; Repos is keyed by the code host's kind
// (github, gitlab, bitbucket). The project and the repositories are the
// organisation's own defaults (A9), never a projects block.
type Workspace struct {
	Name, Schema, Description     string
	Confidential                  *bool
	Sources                       []Source
	Roles                         map[config.Role]string
	JiraProject, BitbucketProject string
	Repos                         map[string][]string

	// JenkinsFolders is defaults.jenkins.folders (nil when absent, empty when
	// written as []). JenkinsRepos is defaults.jenkins.repos exactly as the
	// profile has it, compacted: setup never asks for it, so a model of it
	// could only lose what a person wrote by hand (spec C5).
	JenkinsFolders []string
	JenkinsRepos   json.RawMessage
}

// ProductOf is the product a source is: GitHub's source pinned to the Actions
// contract is GitHub Actions, which has no kind of its own.
func ProductOf(s Source) Product {
	if s.Kind == string(GitHub) && s.Contract == ActionsContract {
		return Actions
	}
	return Product(s.Kind)
}

// NotEditableError is a profile setup cannot read back without loss (D8). The
// person is pointed at the file instead; setup never writes back what it
// could not hold.
type NotEditableError struct{ Reason string }

func (e *NotEditableError) Error() string { return "cannot be edited here: " + e.Reason }

func notEditable(format string, a ...any) error {
	return &NotEditableError{Reason: fmt.Sprintf(format, a...)}
}

// FromProfile reads a profile into a Workspace, or says why it cannot be one.
//
// It walks the raw document key by key, as config's own key walk does, rather
// than decoding into a struct: a decoder drops a key it has no field for, and
// a dropped key is exactly the loss an edit must never cause. Every key is
// one setup keeps, or the profile is not editable here, naming it.
//
// A document that is not JSON is that error, not a NotEditableError. A
// document that FromProfile accepts may still be one setup would write back
// differently -- an explicit "public": false, say -- which is what Editable's
// round trip is for.
func FromProfile(raw []byte) (*Workspace, error) {
	keys, top, err := orderedObject(raw)
	if err != nil {
		return nil, fmt.Errorf("parsing profile: %w", err)
	}
	w := &Workspace{Roles: map[config.Role]string{}, Repos: map[string][]string{}}
	if orgs, ok := top["organisations"]; ok {
		okeys, _, err := orderedObject(orgs)
		if err != nil {
			return nil, fmt.Errorf("parsing profile: organisations: %w", err)
		}
		if len(okeys) != 1 {
			return nil, notEditable("it declares %d organisations", len(okeys))
		}
	} else {
		return nil, notEditable("it declares no organisation")
	}
	var orgName string
	for _, k := range keys {
		v := top[k]
		switch k {
		case "schema":
			if json.Unmarshal(v, &w.Schema) != nil {
				return nil, notEditable("it writes its schema as a number, where setup writes a string such as %q", config.CurrentSchema.String())
			}
		case "name":
			if err := json.Unmarshal(v, &w.Name); err != nil {
				return nil, fmt.Errorf("parsing profile: name: %w", err)
			}
		case "confidential":
			var b bool
			if err := json.Unmarshal(v, &b); err != nil {
				return nil, fmt.Errorf("parsing profile: confidential: %w", err)
			}
			w.Confidential = &b
		case "description":
			if err := json.Unmarshal(v, &w.Description); err != nil {
				return nil, fmt.Errorf("parsing profile: description: %w", err)
			}
		case "sources":
			if err := w.readSources(v); err != nil {
				return nil, err
			}
		case "organisations":
			if orgName, err = w.readOrganisation(v); err != nil {
				return nil, err
			}
		case "projects":
			return nil, notEditable("it has a projects block")
		default:
			return nil, notEditable("it sets %s, which setup does not keep", k)
		}
	}
	if orgName != w.Name {
		return nil, notEditable("its organisation is named %q, not %q as the profile is", orgName, w.Name)
	}
	declared := map[string]bool{}
	for _, s := range w.Sources {
		declared[s.Name] = true
	}
	used := map[string]bool{}
	for _, r := range config.AllRoles {
		src, ok := w.Roles[r]
		if !ok {
			continue
		}
		if !declared[src] {
			return nil, notEditable("its %s role names source %q, which it does not declare", r, src)
		}
		used[src] = true
	}
	for _, s := range w.Sources {
		if !used[s.Name] {
			return nil, notEditable("source %s fills no role", s.Name)
		}
	}
	return w, nil
}

func (w *Workspace) readSources(v json.RawMessage) error {
	names, srcs, err := orderedObject(v)
	if err != nil {
		return fmt.Errorf("parsing profile: sources: %w", err)
	}
	products := map[Product]bool{}
	for _, name := range names {
		fields, f, err := orderedObject(srcs[name])
		if err != nil {
			return fmt.Errorf("parsing profile: sources.%s: %w", name, err)
		}
		s := Source{Name: name}
		for _, fk := range fields {
			var into any
			switch fk {
			case "kind":
				into = &s.Kind
			case "host":
				into = &s.Host
			case "credentialKey":
				into = &s.CredentialKey
			case "contract":
				into = &s.Contract
			case "sharedDomain":
				into = &s.SharedDomain
			case "public":
				into = &s.Public
			default:
				return notEditable("it sets sources.%s.%s, which setup does not keep", name, fk)
			}
			if err := json.Unmarshal(f[fk], into); err != nil {
				return fmt.Errorf("parsing profile: sources.%s.%s: %w", name, fk, err)
			}
		}
		// "actions" parses as a product but is never a kind: it is GitHub's
		// source on another contract.
		if p, err := ParseProduct(s.Kind); err != nil || p.Kind() != s.Kind {
			return notEditable("source %s is a %s source, which setup does not connect", name, s.Kind)
		}
		p := ProductOf(s)
		if products[p] {
			return notEditable("it has two %s sources", p)
		}
		products[p] = true
		w.Sources = append(w.Sources, s)
	}
	// Actions reads GitHub's token, so a source that points anywhere else
	// would be one setup writes back with the wrong credential.
	if i := w.source(Actions); i >= 0 {
		a := w.Sources[i]
		g := w.source(GitHub)
		if g < 0 {
			return notEditable("source %s is GitHub Actions, and this profile has no GitHub source for it to share", a.Name)
		}
		if w.Sources[g].Host != a.Host || w.Sources[g].CredentialKey != a.CredentialKey {
			return notEditable("source %s is GitHub Actions on a credential other than its GitHub source's", a.Name)
		}
	}
	return nil
}

// readOrganisation reads the one organisation FromProfile has already counted.
func (w *Workspace) readOrganisation(v json.RawMessage) (string, error) {
	okeys, orgs, _ := orderedObject(v)
	name := okeys[0]
	fields, f, err := orderedObject(orgs[name])
	if err != nil {
		return "", fmt.Errorf("parsing profile: organisations.%s: %w", name, err)
	}
	for _, fk := range fields {
		switch fk {
		case "roles":
			var roles map[string]string
			if err := json.Unmarshal(f[fk], &roles); err != nil {
				return "", fmt.Errorf("parsing profile: organisations.%s.roles: %w", name, err)
			}
			for r, src := range roles {
				switch config.Role(r) {
				case config.RoleIssues, config.RoleCode, config.RoleWiki, config.RoleCI:
					w.Roles[config.Role(r)] = src
				default:
					return "", notEditable("it fills a %q role, which setup does not know", r)
				}
			}
		case "defaults":
			if err := w.readDefaults(name, f[fk]); err != nil {
				return "", err
			}
		default:
			return "", notEditable("it sets organisations.%s.%s, which setup does not keep", name, fk)
		}
	}
	return name, nil
}

func (w *Workspace) readDefaults(org string, v json.RawMessage) error {
	kinds, sections, err := orderedObject(v)
	if err != nil {
		return fmt.Errorf("parsing profile: organisations.%s.defaults: %w", org, err)
	}
	for _, kind := range kinds {
		keys, vals, err := orderedObject(sections[kind])
		if err != nil {
			return notEditable("it sets organisations.%s.defaults.%s, which setup does not keep", org, kind)
		}
		for _, k := range keys {
			path := fmt.Sprintf("organisations.%s.defaults.%s.%s", org, kind, k)
			var err error
			switch kind + "." + k {
			case "jira.project":
				err = json.Unmarshal(vals[k], &w.JiraProject)
			case "bitbucket.project":
				err = json.Unmarshal(vals[k], &w.BitbucketProject)
			case "jenkins.folders":
				folders := []string{}
				err = json.Unmarshal(vals[k], &folders)
				if folders == nil {
					folders = []string{}
				}
				w.JenkinsFolders = folders
			case "jenkins.repos":
				// Carried raw, never modelled: see Workspace.JenkinsRepos.
				var buf bytes.Buffer
				if err = json.Compact(&buf, vals[k]); err == nil {
					w.JenkinsRepos = json.RawMessage(buf.Bytes())
				}
			case "github.repos", "gitlab.repos", "bitbucket.repos":
				repos := []string{}
				err = json.Unmarshal(vals[k], &repos)
				if repos == nil {
					repos = []string{}
				}
				w.Repos[kind] = repos
			default:
				return notEditable("it sets %s, which setup does not keep", path)
			}
			if err != nil {
				return notEditable("%s is not what setup writes there", path)
			}
		}
	}
	return nil
}

// Render is the workspace as a profile document: two-space indented JSON with
// a trailing newline, keys in a fixed order -- schema, name, confidential
// (when set), description (when set), sources, organisations -- so a file
// setup wrote reads the same every time it is written.
func (w *Workspace) Render() []byte {
	top := jsonorder.New().Set("schema", w.Schema).Set("name", w.Name)
	if w.Confidential != nil {
		top.Set("confidential", *w.Confidential)
	}
	if w.Description != "" {
		top.Set("description", w.Description)
	}
	srcs := jsonorder.New()
	for _, s := range w.Sources {
		o := jsonorder.New().Set("kind", s.Kind).Set("host", s.Host).Set("credentialKey", s.CredentialKey)
		if s.Contract != "" {
			o.Set("contract", s.Contract)
		}
		if s.SharedDomain != "" {
			o.Set("sharedDomain", s.SharedDomain)
		}
		if s.Public {
			o.Set("public", true)
		}
		srcs.Set(s.Name, o)
	}
	top.Set("sources", srcs)
	roles := jsonorder.New()
	for _, r := range config.AllRoles {
		if src, ok := w.Roles[r]; ok {
			roles.Set(string(r), src)
		}
	}
	org := jsonorder.New().Set("roles", roles)
	defaults := jsonorder.New()
	if w.JiraProject != "" {
		defaults.Set("jira", jsonorder.New().Set("project", w.JiraProject))
	}
	for _, kind := range []string{"github", "gitlab"} {
		if repos, ok := w.Repos[kind]; ok {
			defaults.Set(kind, jsonorder.New().Set("repos", nonNil(repos)))
		}
	}
	bb := jsonorder.New()
	if w.BitbucketProject != "" {
		bb.Set("project", w.BitbucketProject)
	}
	if repos, ok := w.Repos["bitbucket"]; ok {
		bb.Set("repos", nonNil(repos))
	}
	if len(bb.Keys()) > 0 {
		defaults.Set("bitbucket", bb)
	}
	if w.JenkinsFolders != nil || w.JenkinsRepos != nil {
		jk := jsonorder.New()
		if w.JenkinsFolders != nil {
			jk.Set("folders", w.JenkinsFolders)
		}
		if w.JenkinsRepos != nil {
			jk.SetRaw("repos", w.JenkinsRepos)
		}
		defaults.Set("jenkins", jk)
	}
	if len(defaults.Keys()) > 0 {
		org.Set("defaults", defaults)
	}
	top.Set("organisations", jsonorder.New().Set(w.Name, org))
	compact, _ := top.MarshalJSON()
	var out bytes.Buffer
	_ = json.Indent(&out, compact, "", "  ")
	out.WriteByte('\n')
	return out.Bytes()
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Editable is FromProfile proven by a round trip (D8): the document read into
// the model and rendered back must be the same document, compared as JSON
// values rather than bytes, so key order and spacing do not count and
// anything else does.
func Editable(raw []byte) (*Workspace, error) {
	w, err := FromProfile(raw)
	if err != nil {
		return nil, err
	}
	before, err := decodeAny(raw)
	if err != nil {
		return nil, err
	}
	after, err := decodeAny(w.Render())
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(before, after) {
		return nil, notEditable("setup would write it back differently")
	}
	return w, nil
}

func decodeAny(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	return v, dec.Decode(&v)
}

// Products is which products the workspace has a source for, in AllProducts
// order.
func (w *Workspace) Products() []Product {
	var out []Product
	for _, p := range AllProducts {
		if w.source(p) >= 0 {
			out = append(out, p)
		}
	}
	return out
}

// source is the index of p's source, or -1.
func (w *Workspace) source(p Product) int {
	for i, s := range w.Sources {
		if ProductOf(s) == p {
			return i
		}
	}
	return -1
}

// Pick is one product a person connects: where it is, and the contract the
// detection (or --deployment) chose.
type Pick struct {
	Product        Product
	Host, Contract string
}

// hostMarks is what a source's host says about it for the boundary test
// (A7): an Atlassian Cloud site's shared domain, or a whole host that names
// nobody.
func hostMarks(host string) (sharedDomain string, public bool) {
	switch {
	case strings.HasSuffix(host, ".atlassian.net"):
		return "atlassian.net", false
	case host == GitHubHost || host == GitLabComHost:
		return "", true
	}
	return "", false
}

// ProbeTarget is the target an anonymous detection probe of host goes out
// on: no credential, and only what the host itself says before anything has
// answered -- an Atlassian Cloud site, or github.com or gitlab.com. That is
// enough for a host that does not answer to be told the right first thing to
// check (transport.NetworkHint) rather than a VPN it never needed.
func ProbeTarget(host string) config.Target {
	shared, public := hostMarks(host)
	t := config.Target{Name: "setup", Host: host, Public: public}
	switch {
	case shared != "":
		t.Deployment = "cloud"
	case public:
		t.Deployment = "saas"
	}
	return t
}

func newSource(workspace string, pk Pick, key string) Source {
	shared, public := hostMarks(pk.Host)
	return Source{
		Name: SourceName(workspace, pk.Product), Kind: pk.Product.Kind(), Host: pk.Host,
		CredentialKey: key, Contract: pk.Contract, SharedDomain: shared, Public: public,
	}
}

// New is a workspace from what a person picked: one source per product, each
// pinned to its contract (A7), the roles A1 gives them, confidential, at the
// current schema. project is the Jira project key and repos the code host's
// repositories, both the organisation's own defaults (A9); a Bitbucket
// repository is PROJECT/slug, and all of them share one project.
func New(name string, picks []Pick, project string, repos []string) (*Workspace, error) {
	seen := map[Product]bool{}
	var products []Product
	for _, pk := range picks {
		if seen[pk.Product] {
			return nil, fmt.Errorf("two %s sources: a workspace has one of each product", pk.Product)
		}
		seen[pk.Product] = true
		products = append(products, pk.Product)
	}
	roles, err := Roles(products)
	if err != nil {
		return nil, err
	}
	yes := true
	w := &Workspace{
		Name: name, Schema: config.CurrentSchema.String(), Confidential: &yes,
		Description: "Made by antler setup: " + describe(picks) + ".",
		Roles:       map[config.Role]string{}, Repos: map[string][]string{},
	}
	for _, pk := range picks {
		w.Sources = append(w.Sources, newSource(name, pk, CredentialKey(pk.Host)))
	}
	for r, p := range roles {
		w.Roles[r] = SourceName(name, p)
	}
	if project != "" {
		if !seen[Jira] {
			return nil, errors.New("a project is a Jira project key, and this workspace has no Jira")
		}
		w.JiraProject = project
	}
	if len(repos) > 0 {
		code := codeHostOf(products)
		if code == "" {
			return nil, errors.New("repositories need a code host: GitHub, GitLab or Bitbucket")
		}
		bbProject, list, err := splitRepos(code, repos)
		if err != nil {
			return nil, err
		}
		w.Repos[string(code)] = list
		w.BitbucketProject = bbProject
	}
	return w, nil
}

func codeHostOf(products []Product) Product {
	for _, p := range products {
		if p.CodeHost() {
			return p
		}
	}
	return ""
}

// splitRepos checks repository paths for code and, for Bitbucket, splits
// each PROJECT/slug into the one project they share and the slugs.
func splitRepos(code Product, repos []string) (project string, list []string, err error) {
	form := map[Product]string{
		GitHub:    "owner/repository",
		GitLab:    "group/project, subgroups included",
		Bitbucket: "PROJECT/repository-slug",
	}[code]
	for _, r := range repos {
		r = strings.TrimSpace(r)
		if r == "" || strings.ContainsAny(r, " \t\n") || !strings.Contains(r, "/") || strings.HasPrefix(r, "/") || strings.HasSuffix(r, "/") {
			return "", nil, fmt.Errorf("%q is not a %s repository path: %s", r, code.Name(), form)
		}
		if code != Bitbucket {
			list = append(list, r)
			continue
		}
		p, slug, _ := strings.Cut(r, "/")
		if strings.Contains(slug, "/") {
			return "", nil, fmt.Errorf("%q is not a Bitbucket repository path: %s", r, form)
		}
		if project != "" && p != project {
			return "", nil, fmt.Errorf("Bitbucket repositories must share one project: %s and %s", project, p)
		}
		project = p
		list = append(list, slug)
	}
	return project, list, nil
}

// describe says what a workspace connects, grouped by where: "Jira and
// Confluence on Atlassian Cloud", "Jira on your own server, and GitHub on
// github.com".
func describe(picks []Pick) string {
	var places []string
	byPlace := map[string][]string{}
	for _, pk := range picks {
		place := placeOf(pk)
		if _, ok := byPlace[place]; !ok {
			places = append(places, place)
		}
		byPlace[place] = append(byPlace[place], pk.Product.Name())
	}
	var groups []string
	for _, place := range places {
		names := byPlace[place]
		if place == "your own server" && len(names) > 1 {
			place = "your own servers"
		}
		groups = append(groups, sentenceList(names, " and ")+" on "+place)
	}
	return sentenceList(groups, ", and ")
}

func placeOf(pk Pick) string {
	switch {
	case deploymentOf(pk.Contract) == "cloud":
		return "Atlassian Cloud"
	case pk.Host == GitHubHost:
		return "github.com"
	case pk.Host == GitLabComHost:
		return "gitlab.com"
	}
	return "your own server"
}

// sentenceList is "a", "a and b", "a, b and c", with last joining the last two.
func sentenceList(items []string, last string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + last + items[len(items)-1]
}

// Change is an edit (A3's setup edit): products to point at a host (Set, a
// new product added), products to Drop, the Jira project (nil leaves it, ""
// clears it) and the code host's repositories (nil leaves them, empty clears
// them).
type Change struct {
	Set     []Pick
	Drop    []Product
	Project *string
	Repos   []string
	// Folders are the Jenkins top-level folders (nil leaves them, empty
	// clears them).
	Folders []string
}

// checkFolders trims folders and refuses what is not a top-level Jenkins
// folder name, or any folder at all where there is no Jenkins to hold it.
func checkFolders(workspace string, hasJenkins bool, folders []string) ([]string, error) {
	if !hasJenkins {
		return nil, fmt.Errorf("folders are Jenkins folders, and %s has no Jenkins", workspace)
	}
	out := make([]string, 0, len(folders))
	for _, f := range folders {
		f = strings.TrimSpace(f)
		if f == "" || strings.Contains(f, "/") {
			return nil, fmt.Errorf("%q is not a top-level Jenkins folder: a name without /", f)
		}
		// A folder listed twice would be listed twice by ci jobs.
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out, nil
}

// SetFolders sets the Jenkins folders a workspace's CI listing starts from.
// nil leaves them absent.
func (w *Workspace) SetFolders(folders []string) error {
	if folders == nil {
		w.JenkinsFolders = nil
		return nil
	}
	out, err := checkFolders(w.Name, w.source(Jenkins) >= 0, folders)
	if err != nil {
		return err
	}
	w.JenkinsFolders = out
	return nil
}

// Apply makes c, or refuses it and changes nothing.
//
// A Set for a product already present changes where it is -- its host and
// contract, and the boundary marks that follow the host -- keeping its source
// name and credential key: the key names a token the person stored, and the
// vault's binding to the old host is what tells them to store one for the
// new. A Set for a new product adds its source, keyed like a source already
// on that host or else by CredentialKey, and gives it every role Roles gives
// it among the products after the change. A Drop removes the source, the
// roles it filled, and the defaults that were its own, and refills an
// emptied role from what remains. A role nothing took or emptied never moves.
func (w *Workspace) Apply(c Change) error {
	present := map[Product]bool{}
	for _, p := range w.Products() {
		present[p] = true
	}
	drop := map[Product]bool{}
	for _, p := range c.Drop {
		if !present[p] {
			return fmt.Errorf("%s has no %s to drop", w.Name, p.Name())
		}
		drop[p] = true
	}
	set := map[Product]Pick{}
	for _, pk := range c.Set {
		if drop[pk.Product] {
			return fmt.Errorf("%s is both given an address and dropped", pk.Product.Name())
		}
		if _, dup := set[pk.Product]; dup {
			return fmt.Errorf("%s is given two addresses", pk.Product.Name())
		}
		set[pk.Product] = pk
	}
	var after []Product
	for _, p := range AllProducts {
		if (present[p] && !drop[p]) || set[p].Product != "" {
			after = append(after, p)
		}
	}
	if len(after) == 0 {
		var names []string
		for _, p := range c.Drop {
			names = append(names, string(p))
		}
		return fmt.Errorf("dropping %s leaves %s with no role; remove it with antler setup remove %s",
			strings.Join(names, " and "), w.Name, w.Name)
	}
	roles, err := Roles(after)
	if err != nil {
		return err
	}
	var folders []string
	if c.Folders != nil {
		if folders, err = checkFolders(w.Name, containsProduct(after, Jenkins), c.Folders); err != nil {
			return err
		}
	}
	if c.Project != nil && *c.Project != "" && !containsProduct(after, Jira) {
		return fmt.Errorf("a project is a Jira project key, and %s would have no Jira", w.Name)
	}
	code := codeHostOf(after)
	var bbProject string
	var repoList []string
	if len(c.Repos) > 0 {
		if code == "" {
			return fmt.Errorf("repositories need a code host: GitHub, GitLab or Bitbucket, and %s would have none", w.Name)
		}
		if bbProject, repoList, err = splitRepos(code, c.Repos); err != nil {
			return err
		}
	}
	for p := range set {
		if present[p] {
			continue
		}
		name := SourceName(w.Name, p)
		for _, s := range w.Sources {
			if s.Name == name {
				return fmt.Errorf("%s already has a source named %s, of kind %s", w.Name, name, s.Kind)
			}
		}
	}

	// Nothing below refuses: w changes only once the whole change is known
	// to apply.
	added := map[Product]string{}
	for _, p := range AllProducts {
		pk, ok := set[p]
		if !ok {
			continue
		}
		if i := w.source(p); i >= 0 {
			s := &w.Sources[i]
			s.Host, s.Contract = pk.Host, pk.Contract
			s.SharedDomain, s.Public = hostMarks(pk.Host)
			// Actions rides GitHub's host and credential, so it moves with
			// it; Editable refuses a profile where the two disagree.
			if p == GitHub && !drop[Actions] {
				if j := w.source(Actions); j >= 0 {
					a := &w.Sources[j]
					a.Host = pk.Host
					a.SharedDomain, a.Public = hostMarks(pk.Host)
				}
			}
			continue
		}
		key := CredentialKey(pk.Host)
		for _, s := range w.Sources {
			if s.Host == pk.Host && !drop[ProductOf(s)] {
				key = s.CredentialKey
				break
			}
		}
		w.Sources = append(w.Sources, newSource(w.Name, pk, key))
		added[p] = SourceName(w.Name, p)
	}
	emptied := map[config.Role]bool{}
	for p := range drop {
		i := w.source(p)
		name := w.Sources[i].Name
		w.Sources = append(w.Sources[:i], w.Sources[i+1:]...)
		for r, src := range w.Roles {
			if src == name {
				delete(w.Roles, r)
				emptied[r] = true
			}
		}
		switch {
		case p == Jenkins:
			w.JenkinsFolders, w.JenkinsRepos = nil, nil
		case p == Jira:
			w.JiraProject = ""
		case p.CodeHost():
			delete(w.Repos, string(p))
			if p == Bitbucket {
				w.BitbucketProject = ""
			}
		}
	}
	for r, p := range roles {
		if name, ok := added[p]; ok {
			w.Roles[r] = name
			continue
		}
		if emptied[r] {
			w.Roles[r] = w.Sources[w.source(p)].Name
		}
	}
	if c.Project != nil {
		w.JiraProject = *c.Project
	}
	if c.Folders != nil {
		w.JenkinsFolders = folders
	}
	if c.Repos != nil && code != "" {
		if len(c.Repos) == 0 {
			delete(w.Repos, string(code))
			if code == Bitbucket {
				w.BitbucketProject = ""
			}
		} else {
			w.Repos[string(code)] = repoList
			if code == Bitbucket {
				w.BitbucketProject = bbProject
			}
		}
	}
	return nil
}

func containsProduct(ps []Product, p Product) bool {
	for _, q := range ps {
		if q == p {
			return true
		}
	}
	return false
}

// orderedObject reads a JSON object keeping its key order, which decoding
// into a map throws away.
func orderedObject(raw []byte) ([]string, map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, nil, errors.New("not a JSON object")
	}
	var keys []string
	out := map[string]json.RawMessage{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		k, _ := kt.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, nil, err
		}
		if _, seen := out[k]; !seen {
			keys = append(keys, k)
		}
		out[k] = v
	}
	if _, err := dec.Token(); err != nil {
		return nil, nil, err
	}
	return keys, out, nil
}

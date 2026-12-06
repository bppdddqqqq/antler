package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ref"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/spf13/pflag"
)

// route is the one place a typed key or ref chooses which bound organisation
// a command acts on (rulings 6-8). It runs before the command's run function,
// so no command can act on a key the ambiguity step has not seen.
//
// Which server a write reaches is THE property here. The primary takes every
// bare key; another bound organisation is reached only by a ref naming its
// source, or by --for narrowing the run to it. A bare key only another
// organisation claims is refused rather than routed there, because that is a
// write reaching a server nobody named.
//
// With one bound organisation -- every setup before Phase 5 -- or a narrowed
// run, a bare key is left exactly as typed and the Env is returned unchanged,
// so output and errors are byte-identical to before. A ref is still checked:
// one naming a source no bound organisation uses is refused by name rather
// than read from the acting source.
func (e *Env) route(spec Spec, flags flagLookup, args []string) (*Env, []string, error) {
	if len(spec.Keys) == 0 || e == nil || e.Cfg == nil || e.Cfg.Resolution == nil {
		return e, args, nil
	}
	r := e.Cfg.Resolution
	single := len(r.Bound) <= 1 || r.Narrowed
	out := append([]string(nil), args...)
	target := e
	var hits []routedKey
	var role config.Role // the first fixed-role key's: what a write here reaches
	for _, k := range spec.Keys {
		if k.Flag != "" {
			continue // routed below, once the command's organisation is known
		}
		if k.Each {
			for i := range out {
				v, err := e.routeEach(flags, out[i], single, k.Forget)
				if err != nil {
					return nil, nil, err
				}
				out[i] = v
			}
			continue
		}
		if k.Index < 0 || k.Index >= len(out) || out[k.Index] == "" {
			continue
		}
		typed := out[k.Index]
		if k.Infer {
			te, err := e.routeInfer(flags, typed, single)
			if err != nil {
				return nil, nil, err
			}
			target = te // the argument is left whole: show parses it again
			continue
		}
		te, local, err := e.routeKey(k, flags, typed, single)
		if err != nil {
			return nil, nil, err
		}
		target, out[k.Index] = te, local
		hits = append(hits, routedKey{typed: typed, org: te.Cfg.Resolution.Org})
		if role == "" {
			role = k.Role
		}
	}
	// Ruling 10: two keys on one command are one tracker's, or nothing is
	// sent. No tracker stores a link to another server's issue, and the
	// request that tried would reach one of the two servers with a key that
	// means something else there.
	for _, h := range hits {
		if h.org != hits[0].org {
			return nil, nil, fmt.Errorf("issue link joins two issues on one tracker: %s is organisation %s's, %s is %s's; "+
				"no tracker stores a link to another server's issue -- mention it in a comment instead",
				config.ShowValue(hits[0].typed), config.ShowValue(hits[0].org),
				config.ShowValue(h.typed), config.ShowValue(h.org))
		}
	}
	if err := e.routeFlagKeys(spec, flags, target, single); err != nil {
		return nil, nil, err
	}
	// The gate names the host a write reaches when it is not the primary's
	// (ruling 13), and it is this role's source that is reached. The Env is
	// this invocation's own, so setting it touches no other command.
	if role != "" {
		target.writeRole = role
	}
	return target, out, nil
}

// catalogHasSource is whether any installed document declares src.
func (e *Env) catalogHasSource(src string) bool {
	if e.Cfg == nil || e.Cfg.Catalog == nil {
		return false
	}
	_, ok := e.Cfg.Catalog.Sources[src]
	return ok
}

// routedKey is one key argument and the organisation it routed to.
type routedKey struct{ typed, org string }

// routeKey routes one key argument of a fixed role: a ref to the organisation
// whose source it names, with the ref's path set as the hint flag; a bare
// key to the primary, or refused when the primary is not its one claimant.
func (e *Env) routeKey(k KeyArg, flags flagLookup, typed string, single bool) (*Env, string, error) {
	r, isRef, err := parseTypedRef(typed)
	// A GitLab wiki slug may hold a colon (`Release:notes`), and was read as
	// one before refs existed. So for a page, and only a page, a colon whose
	// prefix the grammar refuses, or that names no source anywhere in the
	// catalog, is a slug as before: it stays on the primary, which reads it
	// or answers in its own words. Every other role keeps the strict reading,
	// since a key there never holds a colon.
	if k.Role == config.RoleWiki && (err != nil || (isRef && !e.catalogHasSource(r.Source))) {
		r, isRef, err = ref.Ref{}, false, nil
	}
	if err != nil {
		return nil, "", err
	}
	if isRef {
		local, path, err := refLocal(k.Role, typed, r)
		if err != nil {
			return nil, "", err
		}
		te, err := e.routeRef(k.Role, r.Source)
		if err != nil {
			return nil, "", err
		}
		if err := setRefHint(flags, k.Hint, path); err != nil {
			return nil, "", err
		}
		return te, local, nil
	}
	if single {
		return e, typed, nil // today's path, byte for byte
	}
	cands, err := e.candidates(k.Role, typed, flags, hintValues(flags, k.Hint))
	if err != nil {
		return nil, "", err
	}
	if err := e.refuseUnlessPrimary(k.Role, typed, cands); err != nil {
		return nil, "", err
	}
	return e, typed, nil
}

// refuseUnlessPrimary is the bare-key rule: nobody claiming it, or only the
// primary claiming it, leaves it with the primary, whose adapter answers in
// its own words; anything else is refused naming every candidate ref.
func (e *Env) refuseUnlessPrimary(role config.Role, typed string, cands []candidate) error {
	r := e.Cfg.Resolution
	switch {
	case len(cands) == 0, len(cands) == 1 && cands[0].Primary:
		return nil
	case len(cands) == 1:
		return &ambiguousKeyError{typed: typed, role: role, primary: r.Primary, cands: cands, onlyOthers: true}
	default:
		return &ambiguousKeyError{typed: typed, role: role, primary: r.Primary, cands: cands}
	}
}

// routeEach is one argument of a verb that stores refs (log watch & co.).
// The Env is never changed, because what is written is local state keyed by
// the ref: a ref is kept as typed once its source is known to be bound, and a
// bare key the run cannot settle is refused like any other.
//
// A bare key one source claims, under one ref, is replaced by that ref, so
// the stored key names the server that was meant rather than whichever one
// fills the acting role.
//
// forget is the remove direction (unwatch, unping): a well-formed ref is
// accepted whatever its source, because removing a mark reaches no server.
func (e *Env) routeEach(flags flagLookup, typed string, single, forget bool) (string, error) {
	r, isRef, err := parseTypedRef(typed)
	if err != nil {
		return "", err
	}
	if isRef {
		if forget {
			return typed, nil
		}
		if _, err := e.routeRef(e.inferRole(r), r.Source); err != nil {
			return "", err
		}
		return typed, nil
	}
	if single {
		return typed, nil
	}
	role, key, hint, ok := bareEachKey(flags, typed)
	if !ok {
		return typed, nil // notifRef's own refusal
	}
	cands, err := e.candidates(role, key, flags, hint)
	if err != nil {
		return "", err
	}
	if err := e.refuseUnlessPrimary(role, typed, cands); err != nil {
		return "", err
	}
	if len(cands) == 1 && len(cands[0].Refs) == 1 {
		return cands[0].Refs[0], nil
	}
	return typed, nil
}

// bareEachKey reads a bare argument of log watch & co. the way notifRef
// does, plus the hash issue keys a GitLab or GitHub tracker takes: a Jira or
// hash key is the issues role; <repo>/<id> and a bare id are a pull request,
// placed by the repository it names or by --repo.
//
// <path>#<n> is read as an issue. On GitLab that is what it is (a merge
// request is <path>!<n>), and on GitHub the issue ref and the pull-request
// ref are one string, so nothing is lost there.
func bareEachKey(flags flagLookup, typed string) (role config.Role, key string, hint []string, ok bool) {
	typed = strings.TrimSpace(typed)
	if jiraKeyRe.MatchString(strings.ToUpper(typed)) {
		return config.RoleIssues, typed, nil, true
	}
	if _, n := splitHashKey(typed); n != "" && strings.Contains(typed, "#") {
		return config.RoleIssues, typed, nil, true
	}
	if i := strings.LastIndex(typed, "/"); i > 0 && digitsOnly(typed[i+1:]) {
		return config.RoleCode, typed[i+1:], []string{typed[:i]}, true
	}
	if digitsOnly(typed) {
		return config.RoleCode, typed, hintValues(flags, "repo"), true
	}
	return "", "", nil, false
}

// routeInfer is show's: the role follows the ref's kind, and a bare key goes
// through the candidates of the role its shape names, read as bareEachKey
// reads one -- so no bare form two servers could hold slips past the
// ambiguity step. Anything else -- a ref the grammar refuses included -- is
// left to runShow's own refusal, which reads no server either.
func (e *Env) routeInfer(flags flagLookup, typed string, single bool) (*Env, error) {
	r, isRef, err := parseTypedRef(typed)
	if err != nil {
		return e, nil
	}
	if isRef {
		return e.routeRef(e.inferRole(r), r.Source)
	}
	if single {
		return e, nil
	}
	role, key, hint, ok := bareEachKey(flags, typed)
	if !ok {
		return e, nil
	}
	cands, err := e.candidates(role, key, flags, hint)
	if err != nil {
		return nil, err
	}
	if err := e.refuseUnlessPrimary(role, typed, cands); err != nil {
		return nil, err
	}
	return e, nil
}

// boundRoles is, per role, which bound organisation fills it with each
// source -- the FIRST in bound order, which is the one routeRef reaches --
// and each such source's kind. Built with one bound() per organisation, so
// a caller asking about many refs (an --all-orgs block of log, over every
// watch) builds it once rather than once per ref.
type boundRoles struct {
	owner map[config.Role]map[string]string
	kind  map[string]string
}

func (e *Env) boundRoles() boundRoles {
	t := boundRoles{owner: map[config.Role]map[string]string{}, kind: map[string]string{}}
	r := e.Cfg.Resolution
	if r == nil {
		return t
	}
	for _, org := range r.Bound {
		be, err := e.bound(org)
		if err != nil || be.Cfg.Resolution == nil {
			continue
		}
		for role, s := range be.Cfg.Resolution.Roles {
			if t.owner[role] == nil {
				t.owner[role] = map[string]string{}
			}
			if _, taken := t.owner[role][s.Name]; !taken {
				t.owner[role][s.Name] = org
				t.kind[s.Name] = s.Kind
			}
		}
	}
	return t
}

// fills reports whether any bound organisation fills role with src.
func (t boundRoles) fills(role config.Role, src string) bool {
	_, ok := t.owner[role][src]
	return ok
}

// inferRole is the role a parsed ref names. The grammar calls <path>#<n> a
// pull request whatever the source; on a source that fills no bound code role
// but an issues role, it is that tracker's issue.
func (e *Env) inferRole(r ref.Ref) config.Role { return e.boundRoles().inferRole(r) }

func (t boundRoles) inferRole(r ref.Ref) config.Role {
	switch r.Kind {
	case ref.Page:
		return config.RoleWiki
	case ref.MR:
		return config.RoleCode
	case ref.PR:
		if !t.fills(config.RoleCode, r.Source) && t.fills(config.RoleIssues, r.Source) {
			return config.RoleIssues
		}
		return config.RoleCode
	}
	return config.RoleIssues
}

// parseTypedRef reads typed as a <source>:<local> ref. Only a colon BEFORE
// any / or # makes a ref: no tracker's key and no repository path holds one
// there, so a bare key never reads as a ref by accident. Past that point the
// person wrote a ref, and one the grammar refuses is refused by name -- never
// handed to the primary as though it were a bare key.
func parseTypedRef(typed string) (ref.Ref, bool, error) {
	typed = strings.TrimSpace(typed)
	i := strings.Index(typed, ":")
	if i <= 0 || strings.ContainsAny(typed[:i], "/#") {
		return ref.Ref{}, false, nil
	}
	r, err := ref.Parse(typed)
	if err != nil {
		return ref.Ref{}, true, err
	}
	return r, true, nil
}

// refLocal is the part of a parsed ref a command of this role takes, and the
// path its hint flag is set from. A ref naming another kind of entity is
// refused: an issue ref handed to pr approve is not a pull request number.
//
// The grammar is source-blind and calls <path>#<n> a pull request. For the
// issues role that is a GitLab or GitHub issue key, so the key is put back
// together.
func refLocal(role config.Role, typed string, r ref.Ref) (local, path string, err error) {
	switch {
	case role == config.RoleIssues && r.Kind == ref.Issue:
		return r.ID, "", nil
	case role == config.RoleIssues && r.Kind == ref.PR:
		return r.Path + "#" + r.ID, "", nil
	case role == config.RoleCode && (r.Kind == ref.PR || r.Kind == ref.MR):
		return r.ID, r.Path, nil
	case role == config.RoleWiki && r.Kind == ref.Page:
		return r.ID, r.Path, nil
	case role == config.RoleCI:
		// A job path holds slashes the grammar reads as a page's space, and a
		// build number after # as a pull request's id; the path goes back
		// together as typed. A job named by a bare word is an "issue" to it.
		switch r.Kind {
		case ref.PR:
			return r.Path + "#" + r.ID, "", nil
		case ref.Page:
			return r.Path + "/" + r.ID, "", nil
		case ref.Issue:
			return r.ID, "", nil
		}
	}
	return "", "", fmt.Errorf("%q names %s, and this command takes %s (a <source>:%s ref)",
		strings.TrimSpace(typed), refKindNoun(r.Kind), roleNoun(role), roleRefShape(role))
}

func refKindNoun(k ref.Kind) string {
	switch k {
	case ref.PR:
		return "a pull request"
	case ref.MR:
		return "a merge request"
	case ref.Page:
		return "a page"
	}
	return "an issue"
}

func roleNoun(role config.Role) string {
	switch role {
	case config.RoleCode:
		return "a pull request"
	case config.RoleWiki:
		return "a page"
	case config.RoleCI:
		return "a job or build"
	}
	return "an issue"
}

func roleRefShape(role config.Role) string {
	switch role {
	case config.RoleCode:
		return "<repo>#<id>"
	case config.RoleWiki:
		return "<space>/<id>"
	case config.RoleCI:
		return "<job path>#<n>"
	}
	return "<key>"
}

// setRefHint puts a ref's path where the command reads it: --repo for a pull
// request, --space for a page. One the person passed already has to agree, or
// the ref and the flag name two different things and neither wins silently.
// A command with no such flag takes the id alone.
func setRefHint(flags flagLookup, hint, path string) error {
	if hint == "" || path == "" || flags.fs == nil || flags.fs.Lookup(hint) == nil {
		return nil
	}
	given := hintValues(flags, hint)
	if len(given) == 0 {
		return flags.fs.Set(hint, path)
	}
	if len(given) == 1 && strings.EqualFold(given[0], path) {
		return nil
	}
	return fmt.Errorf("--%s %s and the ref's %s disagree", hint, strings.Join(given, ","), path)
}

// routeRef is the first bound organisation, primary first, whose role is
// filled by src.
func (e *Env) routeRef(role config.Role, src string) (*Env, error) {
	r := e.Cfg.Resolution
	for _, org := range r.Bound {
		be, err := e.bound(org)
		if err != nil {
			return nil, err
		}
		if s, ok := be.Cfg.Resolution.Source(role); ok && s.Name == src {
			return be, nil
		}
	}
	// A source of an organisation the project DECLARES but does not read --
	// not installed with that source, or a lineage that does not resolve --
	// is refused with that organisation's own reason, as --for and
	// --all-orgs refuse it: "names a source of <the others>" would send the
	// person looking for a typo that is not there.
	if err := declaredButUnread(e.Cfg, r, role, src); err != nil {
		return nil, err
	}
	scope := fmt.Sprintf("organisation %q", r.Org)
	if r.Project != "" {
		scope = fmt.Sprintf("project %q", r.Project)
	}
	return nil, &unboundSourceError{source: src, role: role, scope: scope, bound: r.Bound}
}

// declaredButUnread is why src is not read, when a declared organisation
// outside the bound set fills role with it; nil otherwise.
func declaredButUnread(c *config.Config, r *config.Resolution, role config.Role, src string) *unboundSourceError {
	if c.Catalog == nil {
		return nil
	}
	for _, org := range r.Declared {
		if slices.Contains(r.Bound, org) {
			continue
		}
		for _, layer := range c.Catalog.Layers(org) {
			if layer.Roles[role] != src {
				continue
			}
			why := c.Catalog.Resolvable(org)
			if why == nil {
				why = fmt.Errorf("it is not read here")
			}
			return &unboundSourceError{source: src, role: role, declaredBy: org, why: why}
		}
	}
	return nil
}

// bound is e acting as org, one of the run's bound organisations: a shallow
// copy whose configuration is the one org acts under. The acting
// organisation is e itself, so a run that never leaves it is untouched.
func (e *Env) bound(org string) (*Env, error) {
	if r := e.Cfg.Resolution; r != nil && r.Org == org {
		return e, nil
	}
	c, err := e.Cfg.ForBound(org)
	if err != nil {
		return nil, err
	}
	be := *e
	be.Cfg = c
	return &be, nil
}

// hintValues is what a hint flag narrows a claim by: every value of a
// repeatable flag, or the one value of a plain one.
func hintValues(flags flagLookup, hint string) []string {
	if hint == "" || flags.fs == nil || flags.fs.Lookup(hint) == nil {
		return nil
	}
	if vs := flags.Strings(hint); len(vs) > 0 {
		return vs
	}
	if v := flags.String(hint); v != "" {
		return []string{v}
	}
	return nil
}

// ambiguousKeyError is a bare key refused because the primary is not the one
// tracker claiming it. It lists every candidate ref, so the person's next
// command is one of them.
type ambiguousKeyError struct {
	typed      string
	role       config.Role
	primary    string
	cands      []candidate
	onlyOthers bool
}

func (e *ambiguousKeyError) Error() string {
	var b strings.Builder
	if e.onlyOthers {
		what := map[config.Role]string{
			config.RoleCode: "a pull request the primary organisation %s's code host claims",
			config.RoleWiki: "a page the primary organisation %s's wiki claims",
		}[e.role]
		if what == "" {
			what = "an issue the primary organisation %s's tracker claims"
		}
		fmt.Fprintf(&b, "%q is not "+what+", and a bare key never reaches another organisation; name it:\n",
			e.typed, config.ShowValue(e.primary))
	} else {
		noun := map[config.Role]string{config.RoleCode: "a pull request", config.RoleWiki: "a page"}[e.role]
		if noun == "" {
			noun = "an issue"
		}
		hosts := map[config.Role]string{config.RoleCode: "code hosts", config.RoleWiki: "wikis"}[e.role]
		if hosts == "" {
			hosts = "trackers"
		}
		fmt.Fprintf(&b, "%q could be %s on more than one of this project's %s; name one:\n", e.typed, noun, hosts)
	}
	for _, c := range e.cands {
		primary := ""
		if c.Primary {
			primary = ", primary"
		}
		// One line per ref: a pull request id is a candidate in every
		// repository its code host lists.
		for _, r := range c.Refs {
			fmt.Fprintf(&b, "  %-24s (organisation %s%s)\n", config.ShowValue(r), config.ShowValue(c.Org), primary)
		}
	}
	b.WriteString("  or narrow the run with --for <organisation>")
	return b.String()
}

// unboundSourceError is a ref naming a source no bound organisation uses in
// the role. It is refused rather than read from the acting source, which is
// what a ref's source used to be ignored in favour of.
type unboundSourceError struct {
	source string
	role   config.Role
	scope  string
	bound  []string
	// declaredBy and why are set when an organisation the project declares,
	// but does not read, fills the role with the source.
	declaredBy string
	why        error
}

func (e *unboundSourceError) Unwrap() error { return e.why }

func (e *unboundSourceError) Error() string {
	if e.declaredBy != "" {
		return fmt.Sprintf("source %q is organisation %q's, which this project binds but does not read: %v",
			e.source, e.declaredBy, e.why)
	}
	shown := make([]string, len(e.bound))
	for i, b := range e.bound {
		shown[i] = config.ShowValue(b)
	}
	return fmt.Sprintf("source %q fills no %s role for %s; a ref names a source of %s",
		e.source, e.role, e.scope, strings.Join(shown, ", "))
}

// routeFlagKeys routes every key a flag carries (KeyArg.Flag) against the
// organisation the command acts as once its positionals are routed: target.
// A ref naming target's source is put back as the local key its adapter
// takes, setting a declared hint flag from its path as a positional ref
// does; a bare key takes the ambiguity step; a key any other organisation
// holds is refused naming --for. A flag key never moves the command
// (follow-up ruling 3): a create whose --related-to named another server
// would otherwise be filed there after one keystroke, and none under --yes.
func (e *Env) routeFlagKeys(spec Spec, flags flagLookup, target *Env, single bool) error {
	acting := target.Cfg.Resolution.Org
	for _, k := range spec.Keys {
		if k.Flag == "" || flags.fs == nil || flags.fs.Lookup(k.Flag) == nil {
			continue
		}
		typed := hintValues(flags, k.Flag)
		if len(typed) == 0 {
			continue
		}
		locals := make([]string, len(typed))
		changed := false
		for i, v := range typed {
			// A bare key reaches the primary or nobody. On a command a
			// positional ref moved elsewhere, that is never what was meant.
			r, isRef, perr := parseTypedRef(v)
			if !isRef && target != e {
				return &flagKeyElsewhereError{flag: k.Flag, typed: v, acting: acting, bare: true}
			}
			// Another organisation's ref is refused as that before routeKey
			// compares its path with a hint flag: "--repo and the ref
			// disagree" would send the person to fix a flag that is not the
			// problem. A ref routeRef cannot place is left to routeKey, which
			// refuses it in its own words and order.
			// So another organisation's ref is refused here, before refLocal
			// checks its kind: a wrong-kind ref of another organisation gets
			// the --for sentence, not refLocal's.
			if isRef && perr == nil {
				if te, err := e.routeRef(k.Role, r.Source); err == nil && te.Cfg.Resolution.Org != acting {
					return &flagKeyElsewhereError{flag: k.Flag, typed: v, org: te.Cfg.Resolution.Org, acting: acting}
				}
			}
			te, local, err := e.routeKey(KeyArg{Role: k.Role, Hint: k.Hint}, flags, v, single)
			if err != nil {
				return err
			}
			// Unreachable for today's flag roles; catches a wiki flag whose
			// ref routeKey re-reads as a slug.
			if org := te.Cfg.Resolution.Org; org != acting {
				return &flagKeyElsewhereError{flag: k.Flag, typed: v, org: org, acting: acting}
			}
			locals[i] = local
			changed = changed || local != v
		}
		if !changed {
			continue
		}
		f := flags.fs.Lookup(k.Flag)
		if sv, ok := f.Value.(pflag.SliceValue); ok {
			if err := sv.Replace(locals); err != nil {
				return err
			}
		} else if err := flags.fs.Set(k.Flag, locals[0]); err != nil {
			return err
		}
	}
	return nil
}

// flagKeyElsewhereError is a flag key of an organisation the command does not
// act as, or a bare one on a command a ref moved away from the primary.
type flagKeyElsewhereError struct {
	flag, typed, org, acting string
	bare                     bool
}

func (e *flagKeyElsewhereError) Error() string {
	if e.bare {
		return fmt.Sprintf("--%s %s is a bare key, and this command acts on organisation %s, which a bare key never reaches; "+
			"write it as a <source>:<key> ref naming %s's source",
			e.flag, config.ShowValue(e.typed), config.ShowValue(e.acting), config.ShowValue(e.acting))
	}
	return fmt.Sprintf("--%s %s is organisation %s's, and this command acts on organisation %s; "+
		"a key given in a flag never moves the command -- run it with --for %s",
		e.flag, config.ShowValue(e.typed), config.ShowValue(e.org), config.ShowValue(e.acting), config.ShowValue(e.org))
}

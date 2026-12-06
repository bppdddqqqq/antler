package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/jira"
	"github.com/bppdddqqqq/antler/internal/write"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
	"github.com/bppdddqqqq/antler/pkg/wiki"
)

// The three accessors every command reaches a source through.
//
// Before this, each helper asked the config for a target named "jira" /
// "bitbucket" / "confluence" -- a literal that assumes one deployment of each
// and no way to say which. They ask the resolution for a ROLE instead, and the
// resolution decides which named source fills it. That is the whole
// multi-deployment story in three functions; nothing else in internal/cli
// changed.
//
// Settings stay keyed by KIND rather than by role, which is the one
// non-obvious join in the model: e.setting(RoleCode, "repos") asks which
// source fills `code`, reads its kind (`bitbucket`), and looks up
// Eff.Strings("bitbucket", "repos") -- the same section, the same accessor,
// the same `antler config` output as before. A GitHub organisation's code
// settings land under a `github` section with no new mechanism.

// noProfilesNextSteps is the way out of a machine with no profile, in the
// order a stranger should try it. It exists once because every command that
// needs something to act on ends up here, and each used to say only "see what
// was discovered with: antler context --list" -- which then listed nothing and
// exited 0, so the first thing a new user met was a loop (E1). README's Quick
// start leads with the same command, antler setup. withList leaves the last
// line off for context --list itself, which IS where antler looked.
//
// The example is named where it is, resolved beside this binary at run time
// (exampleDirs), and the line is left out when there is none: a relative
// examples/profiles/github.json was "no such file" from any directory but the
// archive's or the checkout's, a dead end in the message about dead ends (W1).
func noProfilesNextSteps(withList bool) string {
	s := "  connect your servers, a question at a time:  antler setup\n" +
		"  or install a profile you were given:         antler profile import <file>"
	if ex := shippedExample("github.json"); ex != "" {
		s += "\n  or start from one of antler's examples:      antler profile import " + shellWord(ex)
	}
	if withList {
		s += "\n  see where antler looked:                     antler context --list"
	}
	return s
}

// shippedExample is the absolute path of the example called name beside this
// antler, "" when there is none.
func shippedExample(name string) string {
	for _, f := range examplesIn(exampleDirs()) {
		if f.name == name {
			if abs, err := filepath.Abs(f.path); err == nil {
				return abs
			}
		}
	}
	return ""
}

// shellWord is path as one word a shell reads back as path: as it is when
// every character is one no shell treats specially, single-quoted otherwise.
func shellWord(path string) string {
	if path != "" && strings.Trim(path, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789/._-+") == "" {
		return path
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// noProfiles is whether the search path held no organisation at all -- the
// one resolution failure whose fix is to connect something rather than to
// choose between what is there.
func noProfiles(c *config.Config) bool {
	return c.Catalog == nil || len(c.Catalog.Organisations) == 0
}

// resolutionFailure is a failed resolution as a command reports it: with no
// profile, the way to get one; otherwise the listing that shows what was
// found and why it did not settle. Every command that needs a resolution
// reports it through here, so the two answers cannot drift apart.
func resolutionFailure(c *config.Config) error {
	if c.ResolutionErr == nil {
		return fmt.Errorf("no configuration was resolved")
	}
	if noProfiles(c) {
		return fmt.Errorf("%w\n%s", c.ResolutionErr, noProfilesNextSteps(true))
	}
	return fmt.Errorf("%w\n  see what was discovered with:  antler context --list", c.ResolutionErr)
}

// source is the named deployment filling a role, or an error saying why not.
func (e *Env) source(role config.Role) (config.Source, error) {
	if e.Cfg.Resolution == nil {
		return config.Source{}, resolutionFailure(e.Cfg)
	}
	s, ok := e.Cfg.Resolution.Source(role)
	if !ok {
		return config.Source{}, fmt.Errorf("organisation %q fills no %q role, so there is nothing to ask.\n"+
			"  see what it does fill with:  antler context", e.Cfg.Resolution.Org, role)
	}
	return s, nil
}

// resolveFieldNames maps the field NAMES a caller asked for onto ids on
// whatever tracker fills the issues role.
//
// Resolution stays CLI policy rather than moving behind tracker.Issues.
// FieldMap, because jira.Fields does two things FieldMap does not: it honours
// the user's `jira.fields` overrides, and it caches the name-to-id map per
// source. Routing through FieldMap would silently drop both.
//
// A tracker with no custom fields answers without opening a client at all:
// jiraClient() goes through client(), which serves three Atlassian kinds and
// refuses a gitlab source by name -- so calling it here would have every
// GitLab `antler issue` fail before it reached its own adapter. That is exactly
// what it did until a live run against gitlab.com found it, which is worth
// recording: the whole Go suite was green, because no test drove a GitLab
// source through this function.
func (e *Env) resolveFieldNames(ctx context.Context, names []string) ([]jira.Resolved, []string, error) {
	s, err := e.source(config.RoleIssues)
	if err != nil {
		return nil, nil, err
	}
	if !pkgclient.KindHasCustomFields(s.Kind) {
		return nil, names, nil
	}
	_, fields, err := e.jiraClient()
	if err != nil {
		return nil, nil, err
	}
	return fields.Resolve(ctx, names)
}

// notPortedErr is the third refusal: a kind that HAS a code adapter but that
// client() itself cannot reach, because the command still takes the pre-forge
// path. It was built inline at its one call site, which left it the only one
// of the three a test could not pin without asserting a literal against
// itself. Extracted so it can be graded like the other two.
//
// It says what is true of THIS command -- that it reads the role only from
// the one product client() serves for it -- rather than that it "has not been
// ported", which read as a gap about to close and cited closed #34 as the
// place to watch (#146).
func notPortedErr(s config.Source, role config.Role) error {
	product := map[config.Role]string{
		config.RoleIssues: "Jira", config.RoleCode: "Bitbucket", config.RoleWiki: "Confluence",
	}[role]
	return fmt.Errorf("source %q is kind %q, but this command reads the %s role only from a %s source",
		s.Name, s.Kind, role, product)
}

// client opens the source filling a role.
//
// jira and confluence are the kinds transport.Client talks to directly -- neither
// has a forge adapter. bitbucket is both: it is what client() itself serves
// AND what pkgclient.Opener.Code wraps in an adapter, because bbClient() is
// the pre-forge path a code-host command still uses until it is migrated one
// command at a time (see the migrated-vs-not comment below). A kind whose
// contract does not recognise for any role is configurable and selectable but
// cannot be talked to by anything -- which is deliberate: a profile can describe a source of a
// kind this build does not serve yet and become usable when an adapter lands,
// without the profile changing.
func (e *Env) client(role config.Role) (*transport.Client, config.Source, error) {
	s, err := e.source(role)
	if err != nil {
		return nil, config.Source{}, err
	}
	switch s.Kind {
	case "jira", "bitbucket", "confluence":
	default:
		// P1 migrates the code-host commands to the forge path one at a
		// time, so during P1 some commands reach a gitlab source through
		// code()/codeWriter() and some still reach it here, through the
		// legacy bbClient() path. A kind whose contract fills the code role but this
		// function does not serve is not "unimplemented" -- a client exists,
		// this command just cannot reach it yet -- so it gets its own
		// wording rather than borrowing pkgclient.UnimplementedKindErr's, which would
		// tell a gitlab user no client exists at all.
		if ct, _, err := pkgclient.ContractFor(s); err == nil && ct.Code != nil {
			return nil, s, notPortedErr(s, role)
		}
		return nil, s, pkgclient.UnimplementedKindErr(s)
	}
	c, err := e.newClient(pkgclient.Target(s))
	if err != nil {
		return nil, s, err
	}
	return c, s, nil
}

// opener is how every adapter this package opens is built: on the Env's own
// client constructor, so each one goes through the vault's judgement and the
// test seam, and on the effective configuration for the projects a source
// addresses.
func (e *Env) opener() pkgclient.Opener {
	return pkgclient.Opener{Effective: e.Cfg.Eff, NewClient: e.newClient}
}

// code opens the read interface for whatever fills a role.
//
// This is the one place the unimplemented-kind gate lives for a code role,
// so "can this command talk to that source" has exactly one answer and one
// message.
func (e *Env) code(role config.Role) (forge.Code, config.Source, error) {
	s, err := e.source(role)
	if err != nil {
		return nil, config.Source{}, err
	}
	c, err := e.opener().Code(s)
	if err != nil {
		return nil, s, err
	}
	if c == nil {
		return nil, s, pkgclient.UnimplementedRoleErr(s, role)
	}
	return c, s, nil
}

// deps is pkgclient's Deps plus jenkins.repos, which only a ci adapter
// reads.
func (e *Env) deps(c *transport.Client, s config.Source) adapterDeps {
	d := adapterDeps{Deps: e.opener().Deps(c, s)}
	if ciAdapters[d.Contract.ID].CI != nil {
		// Only a CI adapter joins repositories to builds; the others are
		// spared decoding a section they never read.
		d.JenkinsRepos = e.Cfg.Eff.JenkinsRepos()
	}
	return d
}

// issues opens the read interface for whatever fills the issues role. This is
// the one place the unimplemented-kind gate lives for that role.
func (e *Env) issues(role config.Role) (tracker.Issues, config.Source, error) {
	s, err := e.source(role)
	if err != nil {
		return nil, config.Source{}, err
	}
	t, err := e.opener().Issues(s)
	if err != nil {
		return nil, s, err
	}
	if t == nil {
		return nil, s, pkgclient.UnimplementedRoleErr(s, role)
	}
	return t, s, nil
}

// wikiFor opens the read interface for whatever fills the wiki role. This is
// the one place the unimplemented-kind gate lives for that role.
//
// Named wikiFor rather than wiki because the package it returns from is
// imported as `wiki` -- a method of that name would shadow it inside Env's own
// methods, which is the sort of thing that compiles for a while and then does
// not.
func (e *Env) wikiFor(role config.Role) (wiki.Wiki, config.Source, error) {
	s, err := e.source(role)
	if err != nil {
		return nil, config.Source{}, err
	}
	w, err := e.opener().Wiki(s)
	if err != nil {
		return nil, s, err
	}
	if w == nil {
		return nil, s, pkgclient.UnimplementedRoleErr(s, role)
	}
	return w, s, nil
}

// newCI builds the ci adapter for a source's kind.
//
// Mirrors pkgclient.Opener.Wiki, including deciding the contract BEFORE
// newClient, so a kind nothing serves never pays for a credential read.
func (e *Env) newCI(s config.Source) (ci.CI, error) {
	ct, err := pkgclient.AdapterContract(s)
	if err != nil {
		return nil, err
	}
	newCI := ciAdapters[ct.ID].CI
	if newCI == nil {
		return nil, nil // no adapter; the caller turns this into the refusal
	}
	c, err := e.newClient(pkgclient.Target(s))
	if err != nil {
		return nil, err
	}
	return newCI(e.deps(c, s)), nil
}

// ciFor opens the read interface for whatever fills the ci role. This is the
// one place the unimplemented-kind gate lives for that role. Named ciFor
// because the package it returns from is imported as `ci`.
func (e *Env) ciFor(role config.Role) (ci.CI, config.Source, error) {
	s, err := e.source(role)
	if err != nil {
		return nil, config.Source{}, err
	}
	c, err := e.newCI(s)
	if err != nil {
		return nil, s, err
	}
	if c == nil {
		return nil, s, pkgclient.UnimplementedRoleErr(s, role)
	}
	return c, s, nil
}

// errNoRepoBuilds marks a ci source whose adapter cannot look builds up by
// repository (ci.RepoBuilds), as distinct from one that cannot be opened.
var errNoRepoBuilds = errors.New("ci source cannot look builds up by repository")

// noRepoBuildsErr is the refusal by name for a ci source without
// ci.RepoBuilds, the way a source without a stage view is refused.
func noRepoBuildsErr(s config.Source, ct pkgclient.Contract) error {
	return fmt.Errorf("source %q is kind %q under contract %q, which cannot look up the builds of a repository's "+
		"pull requests, branches or commits; name a job path instead: %w", s.Name, s.Kind, ct.ID, errNoRepoBuilds)
}

// ciJoin is the ci role's ci.RepoBuilds built WITHOUT a client, to be asked
// Join, PRJob and BranchJob alone: which repositories have CI, and where a
// pull request's builds are, are configuration, so deciding them reads no
// credential and sends no request -- an organisation whose repository has no
// CI link never pays for a credential read to find that out, which is what
// `antler pr` and antler tui did when the CLI read jenkins.repos itself. Ask
// ciRepoBuilds' adapter for anything that reads the server.
//
// It refuses as ciFor does for a role nobody fills or no adapter serves, and
// with errNoRepoBuilds for an adapter without the capability.
func (e *Env) ciJoin() (ci.RepoBuilds, error) {
	s, err := e.source(config.RoleCI)
	if err != nil {
		return nil, err
	}
	ct, err := pkgclient.AdapterContract(s)
	if err != nil {
		return nil, err
	}
	newCI := ciAdapters[ct.ID].CI
	if newCI == nil {
		return nil, pkgclient.UnimplementedRoleErr(s, config.RoleCI)
	}
	rb, ok := newCI(e.deps(nil, s)).(ci.RepoBuilds)
	if !ok {
		return nil, noRepoBuildsErr(s, ct)
	}
	return rb, nil
}

// ciRepoBuilds is ciFor's adapter asked for ci.RepoBuilds, refused by name
// where it has none.
func (e *Env) ciRepoBuilds() (ci.CI, ci.RepoBuilds, error) {
	c, s, err := e.ciFor(config.RoleCI)
	if err != nil {
		return nil, nil, err
	}
	rb, ok := c.(ci.RepoBuilds)
	if !ok {
		ct, _, _ := pkgclient.ContractFor(s)
		return nil, nil, noRepoBuildsErr(s, ct)
	}
	return c, rb, nil
}

// ciWriter opens the write interface for whatever fills the ci role: the
// ci-role sibling of issueWriter, and the same shape for the same reasons --
// one construction path, one gate, one sender, built per command because the
// Sender carries --yes and --dry-run. The refusal for a contract that reads
// but does not write comes before any credential is read.
func (e *Env) ciWriter(flags flagLookup) (ci.Writer, *gateSender, config.Source, error) {
	s, err := e.source(config.RoleCI)
	if err != nil {
		return nil, nil, config.Source{}, err
	}
	ct, err := pkgclient.AdapterContract(s)
	if err != nil {
		return nil, nil, s, err
	}
	ca := ciAdapters[ct.ID]
	if ca.CI == nil {
		return nil, nil, s, pkgclient.UnimplementedRoleErr(s, config.RoleCI)
	}
	if ca.CIWriter == nil {
		return nil, nil, s, fmt.Errorf("source %q is kind %q under contract %q, whose builds can be read but not started, rebuilt or stopped in this build",
			s.Name, s.Kind, ct.ID)
	}
	client, err := e.newClient(pkgclient.Target(s))
	if err != nil {
		return nil, nil, s, err
	}
	sender := &gateSender{client: client, gate: e.gate(flags), host: s.Host}
	return ca.CIWriter(e.deps(client, s), sender), sender, s, nil
}

// codeWriter is code() plus the assertion that this forge can write.
//
// The refusal is distinct on purpose. "No client implements this kind" and
// "this kind reads but does not write yet" send the reader to different
// places, and collapsing them would make a GitLab user think the whole source
// was unusable.
func (e *Env) codeWriter(role config.Role, flags flagLookup) (forge.CodeWriter, *gateSender, config.Source, error) {
	return e.codeWriterWithGate(role, e.gate(flags))
}

// codeWriterWithGate is codeWriter with the gate supplied rather than derived
// from flags.
//
// The TUI needs that: under bubbletea this process owns stdin, so
// write.Confirm cannot prompt and the gate's answers come from the modal
// instead of from --yes and --dry-run. Splitting here rather than copying the
// body is what keeps ONE construction path for a writer -- a second would be a
// second place for the sender, and therefore the mutation funnel, to be wired
// differently.
func (e *Env) codeWriterWithGate(role config.Role, gate write.Gate) (forge.CodeWriter, *gateSender, config.Source, error) {
	s, err := e.source(role)
	if err != nil {
		return nil, nil, config.Source{}, err
	}
	// The Sender carries the gate's answer, which is why a writer is built
	// per command invocation rather than once per source: --yes and --dry-run
	// are flags, and an adapter cached across them would be an adapter that
	// had stopped asking. It is built on the one client the opener builds,
	// and kept, because the caller reads the approval and --json-raw's body
	// back off it.
	var sender *gateSender
	w, err := e.opener().CodeWriter(s, role, func(c *transport.Client) forge.Sender {
		sender = &gateSender{client: c, gate: gate, host: s.Host}
		return sender
	})
	if err != nil {
		return nil, nil, s, err
	}
	return w, sender, s, nil
}

// host is the hostname of whatever fills a role, for building browse links.
// Empty rather than an error: a link is cosmetic, and a command that got far
// enough to print one should not fail at the last line.
func (e *Env) host(role config.Role) string {
	s, err := e.source(role)
	if err != nil {
		return ""
	}
	return s.Host
}

// settingSection is the effective-config section name for whatever fills a
// role: the source's kind, not the role. See the note at the top.
func (e *Env) settingSection(role config.Role) string {
	s, err := e.source(role)
	if err != nil {
		return ""
	}
	return s.Kind
}

// requireImplemented fails with the unimplemented-kind message before a caller
// reports something more specific and less true.
//
// `antler prs` against an unimplemented code role used to say "no repos
// configured. Add some to <path>", because the repo lookup runs before the
// client is opened and the section is empty. That sends the reader to edit a
// config file over a problem no config can fix.
//
// This asks the contract table directly rather than going through code(), and
// builds no client and reads no credential: it is the gate nearly every
// Bitbucket command calls before doing anything else, so a kind with an
// adapter (bitbucket, gitlab) must pass it for free, not at the cost of a
// keychain read whose result it immediately discards.
func (e *Env) requireImplemented(role config.Role) error {
	s, err := e.source(role)
	if err != nil {
		return err
	}
	ct, err := pkgclient.AdapterContract(s)
	if err != nil {
		return err
	}
	if ct.Code == nil {
		return pkgclient.UnimplementedRoleErr(s, role)
	}
	return nil
}

// issueWriter opens the write interface for whatever fills the issues role.
//
// The issues-role sibling of codeWriter, and deliberately the same shape: one
// construction path, one gate, one sender. A writer is built per command
// invocation rather than once per source because the Sender carries the
// gate's answer, and --yes and --dry-run are flags -- an adapter cached
// across them would be an adapter that had stopped asking.
//
// gateSender satisfies tracker.Sender with no new type: it has the method,
// and Go's interfaces are structural (spec D3).
func (e *Env) issueWriter(role config.Role, flags flagLookup) (tracker.IssueWriter, *gateSender, config.Source, error) {
	return e.issueWriterWithGate(role, e.gate(flags))
}

// issueWriterWithGate is issueWriter with the gate given, which is how the
// TUI's writer builds one: its gate answers --yes and --dry-run from the
// modal, not from flags.
func (e *Env) issueWriterWithGate(role config.Role, gate write.Gate) (tracker.IssueWriter, *gateSender, config.Source, error) {
	s, err := e.source(role)
	if err != nil {
		return nil, nil, config.Source{}, err
	}
	// Unlike the code writer's, this "read but not written" refusal comes
	// before any credential is read (pkgclient.Opener.IssueWriter says why
	// the asymmetry is kept).
	var sender *gateSender
	w, err := e.opener().IssueWriter(s, role, func(c *transport.Client) tracker.Sender {
		sender = &gateSender{client: c, gate: gate, host: s.Host}
		return sender
	})
	if err != nil {
		return nil, nil, s, err
	}
	return w, sender, s, nil
}

// issueVoter and issueLinker reach the two writes that are NOT part of the
// tracker contract, and refuse by name when this source's tracker has not
// got them.
//
// A type assertion rather than a capability flag, which is the pattern
// IssueWithFields and PagesTitled already use: a thing only one kind offers
// is not part of the shared interface, so the question "does this adapter
// have it" is asked of the adapter itself. Two mechanisms for one fact is
// how they drift, and a capability constant for something absent from the
// interface would be exactly that.
//
// Both refuse BEFORE anything is opened. Reaching them through the Jira-only
// client first produced "this command cannot read yet -- it has not been
// ported to the forge path", which names the wrong problem entirely.
func (e *Env) issueVoter(flags flagLookup) (tracker.IssueVoter, *gateSender, error) {
	w, sender, s, err := e.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return nil, nil, err
	}
	v, ok := w.(tracker.IssueVoter)
	if !ok {
		return nil, nil, fmt.Errorf("voting on an issue is Jira-specific, and source %q is kind %q.\n"+
			"  GitLab and GitHub have emoji reactions instead, which count a thumbs-up among "+
			"several and cannot say whether YOU reacted -- so `antler issue vote` is not the same "+
			"thing there and is not offered", s.Name, s.Kind)
	}
	return v, sender, nil
}

func (e *Env) issueLinker(flags flagLookup) (tracker.IssueLinker, *gateSender, error) {
	w, sender, s, err := e.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return nil, nil, err
	}
	l, ok := w.(tracker.IssueLinker)
	if !ok {
		return nil, nil, fmt.Errorf("typed issue links are Jira-specific, and source %q is kind %q.\n"+
			"  GitLab's related issues are a paid-tier feature with a different vocabulary, and "+
			"GitHub has no such endpoint at all -- so `antler issue link` is not offered there",
			s.Name, s.Kind)
	}
	return l, sender, nil
}

func (e *Env) issueAttacher(flags flagLookup) (tracker.IssueAttacher, *gateSender, error) {
	w, sender, s, err := e.issueWriter(config.RoleIssues, flags)
	if err != nil {
		return nil, nil, err
	}
	a, ok := w.(tracker.IssueAttacher)
	if !ok {
		return nil, nil, fmt.Errorf("source %q is kind %q, which has no issue upload in its API.\n"+
			"  GitHub's web UI can attach a file by drag-and-drop, but that needs a browser session "+
			"rather than a token -- so `antler issue attach` is not offered there; attach it in the web UI",
			s.Name, s.Kind)
	}
	return a, sender, nil
}

// issueForWrite reads the issue a write is about to change, for the
// confirmation line.
//
// Through the adapter, never through jiraClient(). That is not a
// preference: every write command used to read its summary through the
// Jira-only client, so all ten failed against a GitLab source inside a read
// that had nothing to do with what was asked -- the third appearance of that
// defect, after `antler issue`'s --field resolution and `antler show`'s ref
// dispatch. The confirmation itself stays in internal/cli (spec D6); only
// the fetch moves.
func (e *Env) issueForWrite(ctx context.Context, key string) (*tracker.Issue, error) {
	issues, _, err := e.issues(config.RoleIssues)
	if err != nil {
		return nil, err
	}
	return issues.Issue(ctx, key, nil)
}

// issueMe is the login the credential belongs to, through the adapter.
func (e *Env) issueMe(ctx context.Context) (string, error) {
	issues, _, err := e.issues(config.RoleIssues)
	if err != nil {
		return "", err
	}
	u, err := issues.Me(ctx)
	if err != nil {
		return "", err
	}
	return u.ID, nil
}

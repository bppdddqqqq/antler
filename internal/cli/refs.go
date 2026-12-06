package cli

import (
	"fmt"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ref"
	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// The state key is minted HERE and nowhere else.
//
// It used to be four fmt.Sprintf calls in four files, which is four spellings
// of one fact -- and the on-disk contract, so respelling it in one of them
// silently re-announces every entity that key named. Going through
// internal/ref makes a key minted by a listing and a key minted by a read the
// same key by construction rather than by review.

// codeRefKind is the sigil a source's vendor uses for a change request: GitLab
// calls it a merge request and writes `!`, everyone else writes `#`. It follows
// the SOURCE's kind rather than a build-time constant, because one organisation
// can have both.
func codeRefKind(kind string) ref.Kind {
	if kind == "gitlab" {
		return ref.MR
	}
	return ref.PR
}

// prRefKey is the state key for one change request on one source.
func prRefKey(s config.Source, repoPath string, id int64) string {
	return ref.Ref{
		Source: s.Name,
		Kind:   codeRefKind(s.Kind),
		Path:   repoPath,
		ID:     fmt.Sprint(id),
	}.String()
}

// pageRefKey is the ref naming one wiki page on one source.
func pageRefKey(s config.Source, space, id string) string {
	return ref.Ref{Source: s.Name, Kind: ref.Page, Path: space, ID: id}.String()
}

// issueRefKey is the state key for one ticket on one source.
//
// The key is upper-cased only when it is JIRA-SHAPED. That used to be
// unconditional, which was harmless while every tracker was Jira -- ToUpper on
// "ACME-355" is ToUpper on "ACME-355" -- and became a real defect the moment a
// GitLab source could fill the issues role: a GitLab key is
// <group>/<project>#<iid>, and upper-casing it mints a key no other spelling
// of the same entity produces. `antler log watch <ref>` stores what was typed,
// `antler issue` would then mark something else, and the watch never clears --
// which is the "written under one name and read under another" failure
// internal/ref's own round-trip test exists to prevent, arriving through the
// one function that mints the key rather than through the grammar.
func issueRefKey(s config.Source, key string) string {
	key = strings.TrimSpace(key)
	if jiraKeyRe.MatchString(strings.ToUpper(key)) {
		key = strings.ToUpper(key)
	}
	return ref.Ref{Source: s.Name, Kind: ref.Issue, ID: key}.String()
}

// issueRefOnGitLab reports whether a parsed ref that LOOKS like a change
// request is really an issue, because its source is GitLab.
//
// internal/ref is source-blind by design -- it imports nothing, which is what
// lets internal/state migrate a key without the profile layer -- so it maps
// "#" to a change request for everyone. On GitLab that is exactly backwards,
// and not by a little: GitLab's own notation writes an issue "group/project#42"
// and a merge request "group/project!42". codeRefKind already encodes half of
// that, returning ref.MR for a gitlab source, which is what guarantees "#" is
// never a change-request key there.
//
// So the disambiguation is not a heuristic, it is the vendor's own convention
// applied at the one layer that knows which source answered. Without it `antler
// show acme-gitlab:group/project#1` prints MERGE REQUEST 1 -- a different
// entity, silently, which is how this was found.
func (e *Env) issueRefOnGitLab(r ref.Ref) bool {
	if r.Kind != ref.PR || r.Path == "" {
		return false
	}
	s, err := e.issuesSource()
	return err == nil && s.Kind == "gitlab" && s.Name == r.Source
}

// codeSource is the source filling the code role, or the zero value when none
// is resolvable.
//
// A zero source mints a key with an empty name, which is wrong -- so every
// caller that can fail should. The ones that cannot (a badge loop over a
// listing that already read from that source) have it to hand already.
func (e *Env) codeSource() (config.Source, error) { return e.source(config.RoleCode) }

// issuesSource is codeSource's sibling for the issues role.
func (e *Env) issuesSource() (config.Source, error) { return e.source(config.RoleIssues) }

// issueRefKeyOrFallback is issueRefKey for a caller that cannot fail: a
// listing has other rows to badge and an interactive `antler issue` has already
// printed the whole ticket, so neither should error out over a role that
// will not resolve just to mint one state key. It falls back to the
// pre-migration spelling instead -- inert (nothing else will spell a key
// that way once a source resolves) rather than silently skipped, which is
// what "badge against nothing" or "mark nothing" would otherwise be.
//
// This is the one place "jira:" may still be spelled in internal/cli outside
// state migration's own callers -- see TestEveryStateKeyIsMintedThroughTheGrammar.
func (e *Env) issueRefKeyOrFallback(key string) string {
	if src, err := e.issuesSource(); err == nil {
		return issueRefKey(src, key)
	}
	return "jira:" + key
}

// markSeen advances one entity's mark -- but only for an interactive human,
// the same isatty gate state.MarkSeen used to enforce over a plain
// state.Load. It moved here, wrapping loadState instead, because a mark
// writer needs the same migrating read a mark or badge READER does: writing
// through state.Load would save a fresh v1-spelled key beside marks
// loadState had already rewritten to v2 in memory, forking the ledger the
// next time anything reads it. Every reader and writer of the seen marks
// goes through loadState (reads) or markSeen (writes) now; see CLAUDE.md's
// "seen-mark isatty gate" rail.
func (e *Env) markSeen(key string, updated any) {
	if !e.IsTTY {
		return
	}
	when := state.Epoch(updated)
	if when == 0 {
		return
	}
	path := state.Path()
	st := e.loadState(path)
	if st.Seen()[key] >= when {
		return
	}
	st.SetSeen(key, when)
	st.Save(path, e.Stderr)
}

// loadState reads the state file and migrates any v1 keys it holds.
//
// Migration lives here rather than in internal/state because it needs
// resolution -- which source fills which role -- and that is internal/cli's
// alone. It is the reason internal/ref imports nothing: state can rewrite a
// key without importing the profile layer, and this function supplies the two
// names it cannot know.
//
// A source that will not resolve is passed as an empty string, and Migrate
// leaves those keys alone rather than guessing. The change is in memory and
// reaches disk on the next save, so a read that never saves leaves the file
// exactly as it found it.
//
// The names are the PRIMARY's sources, not the acting organisation's
// (ruling 15). A v1 key carries no source, and the one it was written
// against is whatever answered unqualified commands then -- the primary.
// Migrating against the acting sources would let a first run under --for
// <another bound organisation>, or one routed there by a ref, rewrite every
// pre-ref "jira:" key onto that organisation's server for good. Outside a
// project, and in every run the primary acts in, the two are the same, so
// a single-organisation machine migrates exactly as before.
func (e *Env) loadState(path string) *state.State {
	st := state.Load(path, e.Stderr)
	issues, code := "", ""
	codeKind := ""
	if s, ok := e.primarySource(config.RoleIssues); ok {
		issues = s.Name
	}
	if s, ok := e.primarySource(config.RoleCode); ok {
		code, codeKind = s.Name, s.Kind
	}
	state.Migrate(st, issues, code, codeKind)
	return st
}

// primarySource is the source filling role for the run's primary: the
// acting one's own when the primary acts, and Config.PrimarySource's answer
// when another bound organisation does.
func (e *Env) primarySource(role config.Role) (config.Source, bool) {
	if r := e.Cfg.Resolution; r != nil && r.Primary != "" && r.Org != r.Primary {
		return e.Cfg.PrimarySource(role)
	}
	s, err := e.source(role)
	return s, err == nil
}

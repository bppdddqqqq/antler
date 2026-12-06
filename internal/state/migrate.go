package state

import (
	"encoding/json"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ref"
)

// Migration from v1 keys to refs.
//
// A v1 key names a KIND -- "jira:ACME-1", "pr:PROJ/repo/823" -- and a kind
// cannot say which server it meant. So the answer is the organisation being
// resolved at the moment the file is read, which is the only honest one
// available: a v1 key does not record its server, and the organisation whose
// command is running is the one whose marks these are.
//
// It takes plain strings rather than a config.Source, so internal/state keeps
// importing neither pkg/config nor internal/cli. Resolution is the
// caller's -- it is the only layer that has any.

// migrateKey rewrites one v1 key, or returns it unchanged.
//
// Unchanged covers three cases and each matters: a key that is already a ref
// (which is what makes running this twice a no-op), a key whose source cannot
// be named (leave it readable rather than guess), and anything this function
// does not recognise at all (a hand-edited file is still that person's file).
func migrateKey(key, issuesSource, codeSource, codeKind string) string {
	if rest, ok := strings.CutPrefix(key, "jira:"); ok {
		if issuesSource == "" {
			return key
		}
		return ref.Ref{Source: issuesSource, Kind: ref.Issue, ID: rest}.String()
	}
	if rest, ok := strings.CutPrefix(key, "pr:"); ok {
		if codeSource == "" {
			return key
		}
		// A v1 PR key is <project>/<repo>/<id>: the id is the last segment,
		// and everything before it is the path. Taking the LAST slash rather
		// than counting three parts is what makes this right for a GitLab key
		// somebody hand-wrote with a longer path.
		i := strings.LastIndex(rest, "/")
		if i <= 0 || i == len(rest)-1 {
			return key
		}
		kind := ref.PR
		if codeKind == "gitlab" {
			kind = ref.MR
		}
		return ref.Ref{Source: codeSource, Kind: kind, Path: rest[:i], ID: rest[i+1:]}.String()
	}
	return key
}

// Migrate rewrites every key in the file and reports whether anything changed.
//
// It is in MEMORY. The change reaches disk on the next save, so a read command
// that never saves leaves the file exactly as it found it -- `antler pr list` does
// not rewrite state as a side effect of being run.
//
// There is no downgrade path, and the Python build some of this team still
// runs from PATH during the cutover cannot read a v2 file: it shared this
// file byte-for-byte and reads a v2 key as an entity it has never seen,
// re-announcing everything. State.Save backs up the v1 bytes the first time a
// save turns the file v2 (path+".v1.bak"), which is the one copy Python can
// still be pointed back at; see State.Save's own comment.
func Migrate(s *State, issuesSource, codeSource, codeKind string) bool {
	changed := false
	rewrite := func(k string) string {
		out := migrateKey(k, issuesSource, codeSource, codeKind)
		if out != k {
			changed = true
		}
		return out
	}

	for _, section := range []string{"seen", "ping"} {
		order, vals := s.numbersOrdered(section)
		newOrder := make([]string, 0, len(order))
		newVals := make(map[string]json.RawMessage, len(vals))
		for _, k := range order {
			nk := rewrite(k)
			newOrder = append(newOrder, nk)
			newVals[nk] = vals[k]
		}
		s.setSectionRaw(section, newOrder, newVals)
	}

	if list, ok := decodeStrings(s.raw["watch"]); ok {
		out := make([]string, 0, len(list))
		for _, k := range list {
			out = append(out, rewrite(k))
		}
		s.set("watch", out)
	}

	if changed {
		// Bumped only when something moved. A file that kept saying 1 after
		// its keys changed would be a lie a later migration would act on --
		// and one that says 2 having never held a v1 key is equally wrong.
		s.set("version", Version)
	}
	return changed
}

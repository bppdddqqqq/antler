package cli

import (
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ref"
)

// legacyNotifRef is the key notifRef minted for a bare <repo>/<pr-id> or a
// bare PR id before 10e60bd: the path's LAST segment behind the configured
// project, so a GitLab group or a GitHub owner was lost (inhouse/app/7 became
// inhouse-gitlab:/app!7, and a bare 7 on inhouse/app inhouse-gitlab:/inhouse/app!7).
// Such a key cannot be rebuilt into the current one -- the lost segment is
// gone -- so there is no migration; watch, unwatch, ping and unping drop it
// when the same input is typed again.
//
// It exists to be deleted once no state file holds the old spelling. ok is
// false for every input the old algorithm minted no such key for.
func (e *Env) legacyNotifRef(flags flagLookup, typed string) (key string, ok bool) {
	typed = strings.TrimSpace(typed)
	// Decided by the code source's KIND, not by the old key's shape. On
	// Bitbucket the old spelling is a project plus a slug, which is a current,
	// readable key naming a real pull request -- the old spelling of
	// OTHER/repo/9 is the configured project's repo#9 -- so dropping it
	// would remove a watch on an entity nobody named. Only GitLab and GitHub
	// minted keys no host can read (a group or owner lost, a leading "/"),
	// and a shape test cannot say which is which: a GitLab project setting
	// would make a lost-group key look like a readable path.
	src, err := e.codeSource()
	if err != nil || (src.Kind != "gitlab" && src.Kind != "github") {
		return "", false
	}
	if _, err := ref.Parse(typed); err == nil || jiraKeyRe.MatchString(strings.ToUpper(typed)) {
		return "", false
	}
	// And only when no project was configured. With one, the old key is the
	// project plus the path's last segment -- inhouse/app for the typed
	// inhouse/sub/app/7 -- and that is the key MR 7 on the top-level project
	// inhouse/app is stored under today: a live key, naming a different merge
	// request, that dropping would take with it. Nothing in a state file tells
	// the two apart, so the only old key provably dead is the one an empty
	// project made, whose leading "/" no host reads and no current input
	// mints. A project-bearing old key a person still holds is left in place.
	if e.bbProject(flags.String("project")) != "" {
		return "", false
	}
	var repo, pid string
	if i := strings.LastIndex(typed, "/"); i >= 0 {
		parts := strings.Split(typed[:i], "/")
		repo, pid = parts[len(parts)-1], typed[i+1:]
	} else {
		r, err := e.bbOneRepo(flags)
		if err != nil {
			return "", false
		}
		repo, pid = r, typed
	}
	id, perr := strconv.ParseInt(pid, 10, 64)
	if perr != nil || pid == "" {
		return "", false
	}
	return prRefKey(src, "/"+repo, id), true
}

// legacyRefKeys is the old key of each typed ref whose old key differs from
// the current one in keys (refKeys' answer, index for index).
func (e *Env) legacyRefKeys(flags flagLookup, refs, keys []string) []string {
	var out []string
	for i, r := range refs {
		if k, ok := e.legacyNotifRef(flags, r); ok && k != keys[i] {
			out = append(out, k)
		}
	}
	return out
}

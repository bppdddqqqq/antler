package cli

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/ref"
	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// jiraKeyRe recognises a ticket key. The "<kind>:<id>" state key shape IS the
// on-disk contract -- respelling it silently re-announces every entity once --
// so notifRef is the only place a pull-request one is minted.
var jiraKeyRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]*-\d+$`)

// notifRef turns what a person typed into a state key.
//
// Four things are accepted, and the first is new in phase 2: a full
// <source>:<local> ref, a ticket key, <repo>/<pr-id>, or a bare PR id. The
// three bare forms resolve against the organisation's roles, which is why they
// keep working -- the grammar parses what is WRITTEN, and a bare form is by
// definition not written.
//
// It touches no network.
func (e *Env) notifRef(flags flagLookup, typed string) (string, error) {
	typed = strings.TrimSpace(typed)

	// A ref a person pasted is taken as given: it already names its source,
	// and re-deriving one would be this function overruling what they wrote.
	// Only a shape the bare forms cannot produce counts, so a ticket key is
	// still a ticket key rather than a source named for the project.
	//
	// An issue ref is minted through issueRefKey rather than stored verbatim,
	// so a Jira key typed in lower case is the key `antler issue` marks. The
	// grammar needs a colon, so a bare ticket key never reaches this branch;
	// route has already refused a ref whose source the run does not bind.
	if r, err := ref.Parse(typed); err == nil {
		if r.Kind == ref.Issue {
			return issueRefKey(config.Source{Name: r.Source}, r.ID), nil
		}
		// A GitLab issue parses as a change request -- same sigil, different
		// entity (see issueRefOnGitLab). It is minted through issueRefKey so
		// the key matches the one `antler issue` marks; taking r.String() here
		// would store the ref as typed and leave the two spellings apart.
		if e.issueRefOnGitLab(r) {
			src, err := e.issuesSource()
			if err != nil {
				return "", err
			}
			return issueRefKey(src, r.Path+"#"+r.ID), nil
		}
		return r.String(), nil
	}

	if jiraKeyRe.MatchString(strings.ToUpper(typed)) {
		src, err := e.issuesSource()
		if err != nil {
			return "", err
		}
		return issueRefKey(src, typed), nil
	}

	// The whole path before the id, read as route's claim reads it
	// (codeRepoRefForRepo): a path holding a slash is taken whole, so a
	// GitLab group survives, and a bare slug joins the configured project.
	// The key a watch stores then does not depend on how many organisations
	// the run binds (follow-up ruling 5).
	var repo forge.RepoRef
	var pid string
	if i := strings.LastIndex(typed, "/"); i > 0 {
		rr, err := e.codeRepoRefForRepo(flags, typed[:i])
		if err != nil {
			return "", err
		}
		repo, pid = rr, typed[i+1:]
	} else if i < 0 {
		r, err := e.bbOneRepo(flags)
		if err != nil {
			return "", err
		}
		rr, err := e.codeRepoRefForRepo(flags, r)
		if err != nil {
			return "", err
		}
		repo, pid = rr, typed
	}
	if _, err := strconv.Atoi(pid); err != nil || pid == "" {
		return "", fmt.Errorf("cannot read %s as a ref, a ticket key or a <repo>/<pr-id>", pyRepr(typed))
	}
	src, err := e.codeSource()
	if err != nil {
		return "", err
	}
	id, _ := strconv.ParseInt(pid, 10, 64)
	return prRefKey(src, repo.String(), id), nil
}

func (e *Env) refKeys(flags flagLookup, refs []string) ([]string, error) {
	out := make([]string, 0, len(refs))
	for _, r := range refs {
		k, err := e.notifRef(flags, r)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, nil
}

// watchRegistration takes the bare verb ("watch" / "unwatch"), not a flat
// name: it lives under "notif", and the retired flat name is derived here
// rather than passed in, so the two cannot drift apart -- the same reasoning
// commentStateRegistration uses for "comment".
func watchRegistration(verb, help string, on bool) registration {
	return registration{
		spec: Spec{
			Name:  verb,
			Args:  []Arg{{Name: "ref", Nargs: "+", Help: "ticket key, or <repo>/<pr-id>, or a bare PR id"}},
			Keys:  []KeyArg{{Index: -1, Each: true, Forget: !on}},
			Flags: bbFlags(),
		},
		help:    help,
		writes:  scopeLocal,
		group:   "log",
		retired: []string{"notif-" + verb},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, func(e *Env, s Spec, f flagLookup, args []string) error {
				return runNotifWatch(e, f, args, on)
			})
		},
	}
}

func runNotifWatch(env *Env, flags flagLookup, refs []string, on bool) error {
	keys, err := env.refKeys(flags, refs)
	if err != nil {
		return err
	}
	path := state.Path()
	st := env.loadState(path)
	watch := st.Watch()
	drop := map[string]bool{}
	for _, k := range keys {
		drop[k] = true
	}
	// An old spelling of the same input is replaced, never kept beside it.
	for _, k := range env.legacyRefKeys(flags, refs, keys) {
		drop[k] = true
	}
	kept := []string{}
	for _, w := range watch {
		if !drop[w] {
			kept = append(kept, w)
		}
	}
	if on {
		kept = append(kept, keys...)
	}
	st.SetWatch(kept)
	st.Save(path, env.Stderr)

	verb := "no longer watching"
	if on {
		verb = "watching"
	}
	fmt.Fprintf(env.Stdout, "\n  %s %s\n", verb, strings.Join(keys, ", "))
	fmt.Fprintf(env.Stdout, "  %d watched in total; state: %s\n", len(kept), path)
	return nil
}

// pingRegistration takes the bare verb ("ping" / "unping"); see the comment on
// watchRegistration for why the alias is derived here rather than passed in.
func pingRegistration(verb, help string, on bool) registration {
	return registration{
		spec: Spec{
			Name:  verb,
			Args:  []Arg{{Name: "ref", Nargs: "+", Help: "ticket key, or <repo>/<pr-id>, or a bare PR id"}},
			Keys:  []KeyArg{{Index: -1, Each: true, Forget: !on}},
			Flags: bbFlags(),
		},
		help:    help,
		writes:  scopeLocal,
		group:   "log",
		retired: []string{"notif-" + verb},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, help, func(e *Env, s Spec, f flagLookup, args []string) error {
				return runNotifPing(e, f, args, on)
			})
		},
	}
}

// runNotifPing records or clears an out-of-band chase. Bitbucket cannot know you
// sent a chat message, and that is the one fact the quiet clock cannot derive --
// so it is the one thing worth writing down.
func runNotifPing(env *Env, flags flagLookup, refs []string, on bool) error {
	keys, err := env.refKeys(flags, refs)
	if err != nil {
		return err
	}
	path := state.Path()
	st := env.loadState(path)
	now := time.Now().UnixMilli()
	// An old spelling of the same input is replaced, never kept beside it.
	for _, k := range env.legacyRefKeys(flags, refs, keys) {
		st.DeletePing(k)
	}
	for _, k := range keys {
		if on {
			st.SetPing(k, now)
		} else {
			st.DeletePing(k)
		}
	}
	st.Save(path, env.Stderr)

	verb := "no longer marked chased"
	if on {
		verb = "chased"
	}
	fmt.Fprintf(env.Stdout, "\n  %s %s\n", verb, strings.Join(keys, ", "))
	fmt.Fprintf(env.Stdout, "  %d chase mark(s) in total; state: %s\n", len(st.Ping()), path)
	return nil
}

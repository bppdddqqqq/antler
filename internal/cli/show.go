package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/ref"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// `antler show <ref>` prints one entity of any kind.
//
// It adds NO rendering. It dispatches on the parsed ref and calls the same run
// function the named command uses, so an issue looks the way `antler issue` prints
// one -- a second renderer here would be a second answer to "what does an issue
// look like", which is the thing every abstraction in this repo exists to stop.

func showRegistration(c *config.Config) registration {
	return registration{
		spec: Spec{
			Name: "show",
			Args: []Arg{{Name: "ref", Help: "a <source>:<local> ref, a ticket key, or <repo>/<pr-id>"}},
			Keys: []KeyArg{{Index: 0, Infer: true}},
		},
		help: "show one entity of any kind, by ref",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "show one entity of any kind, by ref",
				func(e *Env, s Spec, flags flagLookup, args []string) error {
					return runShow(e, c, flags, args)
				})
		},
	}
}

// showFlags builds the flag set the target command would have.
//
// spec.bind is what a real invocation uses, so `show` inherits every default
// rather than carrying a second copy of them -- a default that moves moves for
// both. Writing them out here would be the same defect as a second renderer,
// one level down.
func showFlags(spec Spec) flagLookup {
	cmd := &cobra.Command{}
	spec.bind(cmd)
	return flagLookup{fs: cmd.Flags()}
}

// runShow dispatches on the ref.
func runShow(env *Env, c *config.Config, _ flagLookup, args []string) error {
	typed := strings.TrimSpace(args[0])

	r, err := ref.Parse(typed)
	// A bare form is accepted for the same reason `log watch` accepts one:
	// somebody typing `antler show ACME-1` means their organisation's issues
	// role, and refusing it would make the new verb harder to use than the
	// commands it stands in front of.
	if err != nil || (r.Kind == ref.Issue && !strings.Contains(typed, ":")) {
		if jiraKeyRe.MatchString(strings.ToUpper(typed)) {
			return env.showIssue(c, strings.ToUpper(typed))
		}
		// <repo>/<pr-id>, as the help says and log watch takes it: route
		// already read it as a pull request (bareEachKey) and refused it if
		// two code hosts could hold it, so the path is the repository here.
		if repo, id, ok := repoSlashID(typed); ok && err != nil {
			spec := prRegistration().spec
			flags := showFlags(spec)
			_ = flags.fs.Set("repo", repo)
			return runPR(env, spec, flags, []string{id})
		}
		if err != nil {
			return fmt.Errorf("cannot read %s as a ref, a ticket key or a <repo>/<pr-id>", pyRepr(typed))
		}
	}

	// A GitLab issue wears the same "#" a change request does everywhere
	// else, and the grammar cannot tell them apart -- the source can. See
	// issueRefOnGitLab; without this the next case prints a merge request.
	if env.issueRefOnGitLab(r) {
		return env.showIssue(c, r.Path+"#"+r.ID)
	}

	// The ref's source is honoured by route, which ran before this and handed
	// in the Env of the bound organisation filling that role with it -- or
	// refused a source no bound organisation uses. So showIssue(c, r.ID) reads
	// the server the ref names, not whichever one fills the acting role.
	switch r.Kind {
	case ref.Issue:
		return env.showIssue(c, r.ID)
	case ref.PR, ref.MR:
		// The whole path, unsplit: `pr` takes --repo and an id, and the path
		// may hold any number of segments.
		spec := prRegistration().spec
		flags := showFlags(spec)
		_ = flags.fs.Set("repo", r.Path)
		return runPR(env, spec, flags, []string{r.ID})
	case ref.Page:
		spec := pageRegistration().spec
		flags := showFlags(spec)
		_ = flags.fs.Set("space", r.Path)
		return runPage(env, spec, flags, []string{r.ID})
	}
	return fmt.Errorf("cannot read %s as a ref", pyRepr(typed))
}

func (e *Env) showIssue(c *config.Config, key string) error {
	spec := issueRegistration(c).spec
	return runIssue(e, spec, showFlags(spec), []string{key})
}

// repoSlashID splits <repo>/<pr-id>: everything before the last slash, which
// may itself hold slashes, and an id of digits after it.
func repoSlashID(typed string) (repo, id string, ok bool) {
	i := strings.LastIndex(typed, "/")
	if i <= 0 || !digitsOnly(typed[i+1:]) {
		return "", "", false
	}
	return typed[:i], typed[i+1:], true
}

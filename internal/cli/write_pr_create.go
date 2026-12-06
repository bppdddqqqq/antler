package cli

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// gitOutput is best-effort git in the current directory; "" if it fails or we
// are not in a repo. This is the only place the port touches the working
// directory.
func gitOutput(args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// reviewerTagOrder is the config's reviewers section as login/tags pairs, in
// the order the config declares them -- which is the order reviewers go onto a
// pull request in.
type reviewerTagOrder struct {
	logins []string
	tags   map[string][]string
}

func (e *Env) orderedReviewerTags() reviewerTagOrder {
	tags := e.reviewerTags()
	var logins []string
	for _, login := range e.Cfg.Eff.SectionKeys("reviewers") {
		if _, ok := tags[login]; ok {
			logins = append(logins, login)
		}
	}
	return reviewerTagOrder{logins, tags}
}

// reviewersForTags turns ["tl,qa"] or ["all"] into usernames, in config order.
//
// `all` is an ordinary tag whenever the config defines one -- not everybody
// tagged is somebody who reviews. It only falls back to "everyone tagged" when
// nobody carries it.
func (e *Env) reviewersForTags(specs []string) ([]string, error) {
	t := e.orderedReviewerTags()
	var wanted []string
	for _, spec := range specs {
		for _, x := range strings.Split(spec, ",") {
			if x = strings.TrimSpace(x); x != "" {
				wanted = append(wanted, strings.ToLower(x))
			}
		}
	}
	if len(t.logins) == 0 {
		return nil, fmt.Errorf("no reviewers are tagged in %s. Add a \"reviewers\" section:\n"+
			"  \"reviewers\": {\"jan.novak\": [\"tl\"]}\n"+
			"  antler reviewers   lists who is available", config.Path())
	}
	known := map[string]bool{}
	for _, login := range t.logins {
		for _, tag := range t.tags[login] {
			known[strings.ToLower(tag)] = true
		}
	}
	if containsStr(wanted, "all") && !known["all"] {
		return append([]string{}, t.logins...), nil
	}
	var unknown []string
	for _, w := range wanted {
		if !known[w] {
			unknown = append(unknown, w)
		}
	}
	if len(unknown) > 0 {
		names := make([]string, 0, len(known))
		for k := range known {
			names = append(names, k)
		}
		sort.Strings(names)
		listed := strings.Join(names, ", ")
		if listed == "" {
			listed = "(none)"
		}
		return nil, fmt.Errorf("unknown reviewer tag(s): %s. Known: %s",
			strings.Join(unknown, ", "), listed)
	}
	var out []string
	for _, login := range t.logins {
		for _, tag := range t.tags[login] {
			if containsStr(wanted, strings.ToLower(tag)) {
				out = append(out, login)
				break
			}
		}
	}
	return out, nil
}

func containsStr(ss []string, want string) bool {
	for _, s := range ss {
		if s == want {
			return true
		}
	}
	return false
}

// dedupeExcept keeps the first occurrence of each name and drops one, which is
// how a reviewer list is built: deduped, never self.
func dedupeExcept(names []string, me string) []string {
	seen := map[string]bool{}
	var out []string
	for _, n := range names {
		if seen[n] || n == me {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

// warnReviewers prints reviewerWarning to stderr, where antler pr create has
// always said it.
func (e *Env) warnReviewers(ctx context.Context, names []string) {
	fmt.Fprint(e.Stderr, e.reviewerWarning(ctx, names))
}

// reviewerWarning names the suspect logins before the request, so a 409 is
// diagnosable in one read. It answers the warning's text, or "", rather than
// printing it, so the TUI can show it in the modal: under the alt screen a
// line on stderr scribbles over the frame.
//
// A removed account keeps its login but loses its mail address, and Bitbucket
// then rejects it as "not a user" -- with a 409 that kills the whole request.
// It is a warning and never a refusal: some accounts the pull-request API
// accepts are invisible to /users.
//
// Only where there is a Bitbucket directory to ask. lookupUser reaches it
// through Bitbucket's client and answers nil for every login on any other
// code host, which UserState reads as "unknown" -- so without this every
// reviewer on a GitLab or GitHub pull request was reported as one the
// directory does not confirm, under a warning about what Bitbucket rejects.
//
// Asked of the resolved source's kind, which reads no credential, rather
// than by opening the client and watching it fail: lookupUser reaches the
// directory through client(), which serves the bitbucket kind and no other
// code host, so the kind is exactly the condition under which it can answer.
func (e *Env) reviewerWarning(ctx context.Context, names []string) string {
	if s, err := e.source(config.RoleCode); err != nil || s.Kind != "bitbucket" {
		return ""
	}
	var b strings.Builder
	type suspect struct{ name, state string }
	var suspects []suspect
	for _, n := range names {
		if st := bitbucket.UserState(e.lookupUser(ctx, n)); st != "live" {
			suspects = append(suspects, suspect{n, st})
		}
	}
	if len(suspects) == 0 {
		return ""
	}
	fmt.Fprintf(&b, "\n  warning: %d reviewer login(s) the directory does not confirm; Bitbucket "+
		"rejects the\n  whole request if one of them is dead:\n", len(suspects))
	for _, s := range suspects {
		parts := strings.Split(s.name, ".")
		alts, _ := e.userSearch(ctx, parts[len(parts)-1], 25)
		var live []string
		for i := range alts.Parsed {
			u := alts.at(i)
			if str(u["name"]) != s.name && bitbucket.UserState(u) == "live" {
				live = append(live, str(u["name"]))
			}
		}
		hint := ""
		if len(live) > 0 {
			hint = "  did you mean: " + strings.Join(live, ", ")
		}
		fmt.Fprintf(&b, "    %s (%s)%s\n", s.name, s.state, hint)
	}
	fmt.Fprintf(&b, "  antler users <name>   searches the directory\n")
	return b.String()
}

// errNoReviewerGroups refuses --reviewer-group by name on a code host that
// has no such concept, before any request (#89). It used to reach
// Bitbucket's endpoint through Bitbucket's client, which on any other host
// either refused the whole command or answered "no reviewer group X.
// Available: (none)" -- true of the words and wrong about the reason.
var errNoReviewerGroups = errors.New("--reviewer-group is Bitbucket's: this code host has no reviewer groups. " +
	"Name the people with --reviewer, or tag them in your config and use --reviewer-tag")

// reviewerGroupsOf is the repo's reviewer groups where the adapter has them,
// and none where it does not. A caller naming groups on a host without them
// is refused with errNoReviewerGroups before this is reached.
func reviewerGroupsOf(ctx context.Context, c forge.Code, ref forge.RepoRef) ([]forge.ReviewerGroup, error) {
	gr, ok := c.(forge.ReviewerGroupReader)
	if !ok {
		return nil, nil
	}
	return gr.ReviewerGroups(ctx, ref)
}

// groupMembers resolves --reviewer-group names against the repo's groups,
// failing with the real ones listed.
func groupMembers(groups []forge.ReviewerGroup, ref forge.RepoRef, wanted []string) ([]string, error) {
	if len(wanted) == 0 {
		return nil, nil
	}
	byName := map[string][]string{}
	var names []string
	for _, g := range groups {
		byName[g.Name] = g.Members
		names = append(names, g.Name)
	}
	sort.Strings(names)
	var out []string
	for _, want := range wanted {
		members, ok := byName[want]
		if !ok {
			listed := strings.Join(names, ", ")
			if listed == "" {
				listed = "(none)"
			}
			return nil, fmt.Errorf("no reviewer group %s in %s. Available: %s",
				pyRepr(want), ref, listed)
		}
		out = append(out, members...)
	}
	return out, nil
}

// reviewerBody is the shape both pr-create and pr-edit send.
func reviewerBody(names []string) []any {
	out := make([]any, 0, len(names))
	for _, n := range names {
		out = append(out, newOrdered().set("user", newOrdered().set("name", n)))
	}
	return out
}

func joinOrNone(names []string) string {
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, ", ")
}

// ---------- pr-create ----------

func prCreateRegistration() registration {
	return registration{
		spec: Spec{
			Name: "create",
			Flags: append(append(bbFlags(), writeFlags()...),
				Flag{Long: "--from", Kind: String,
					Help: "source branch (default: the current git branch)"},
				Flag{Long: "--to", Kind: String,
					Help: "target branch (default: the repo's default branch)"},
				Flag{Long: "--title", Short: "-t", Kind: String,
					Help: "default: subject of the branch's last commit"},
				Flag{Long: "--description", Short: "-d", Kind: String, Body: true, Help: "'-' reads stdin"},
				Flag{Long: "--reviewer", Kind: StringSlice, Help: "username; repeatable"},
				Flag{Long: "--reviewer-tag", Kind: StringSlice,
					Help: "add everyone tagged with any of these config tags, " +
						"comma-separated, or 'all'; see antler reviewers"},
				Flag{Long: "--reviewer-group", Kind: StringSlice,
					Help: "add every member of this reviewer group; repeatable (Bitbucket only)"},
				Flag{Long: "--no-default-reviewers", Kind: Bool,
					Help: "do not add the server's default reviewers (only Bitbucket reports them; elsewhere antler adds none)"},
				Flag{Long: "--draft", Kind: Bool,
					Help: "open it as a draft rather than ready for review"}),
		},
		help:   "WRITE: open a pull request",
		writes: scopeShared,
		group:  "pr",
		// The retired flat name is kept literal, not derived from the group
		// and the verb. That it happens to spell the new path with a hyphen
		// is this command's history, not a rule the code enforces: the two
		// CAN drift, and renaming the verb would leave this line correct and
		// untouched. The factories in write_pr.go do derive theirs, and say
		// so; attachmentGetRegistration makes the same point this one does.
		retired: []string{"pr-create"},
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "WRITE: open a pull request", runPRCreate)
		},
	}
}

func runPRCreate(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	// No key routes this one, so the role its gate names is set here.
	env.writeRole = config.RoleCode
	w, sender, _, err := env.codeWriter(config.RoleCode, flags)
	if err != nil {
		return err
	}
	ref, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	out := env.Stdout

	// The two defaults that need a local clone stay here: the planner is
	// the TUI's too, and the TUI is not running inside one.
	fromBranch := flags.String("from")
	if fromBranch == "" {
		fromBranch = gitOutput("rev-parse", "--abbrev-ref", "HEAD")
	}
	if fromBranch == "" || fromBranch == "HEAD" {
		return fmt.Errorf("could not determine the source branch. Pass --from <branch>.")
	}
	title := flags.String("title")
	if title == "" {
		title = gitOutput("log", "-1", "--pretty=%s", fromBranch)
	}

	plan, err := env.planPRCreate(ctx, w, create.PRRequest{
		Repo:               ref,
		Source:             fromBranch,
		Target:             flags.String("to"),
		Title:              title,
		Reviewers:          flags.Strings("reviewer"),
		Tags:               flags.Strings("reviewer-tag"),
		Groups:             flags.Strings("reviewer-group"),
		NoDefaultReviewers: flags.Bool("no-default-reviewers"),
		Draft:              flags.Bool("draft"),
	})
	if err != nil {
		return err
	}
	// After the plan, so a terminal stdin is not waited on for a create the
	// plan was always going to refuse (the same order #204 put issue create
	// in).
	description := flags.String("description")
	if description == "-" {
		if description, err = readMessage(env, "-"); err != nil {
			return err
		}
	}
	plan.Intent.Description = description
	if len(plan.Intent.Reviewers) > 0 {
		env.warnReviewers(ctx, plan.Intent.Reviewers)
	}

	approval, err := write.Confirm(env.gate(flags), plan.Summary)
	if err != nil {
		return err
	}
	sender.approve(approval)

	created, err := w.CreatePR(ctx, ref, plan.Intent)
	if err != nil || created == nil {
		return err
	}
	if handled, err := emitWrite(env, sender, created); handled {
		return err
	}
	var got []string
	for _, r := range created.Reviewers {
		if r.User.Name != "" {
			got = append(got, r.User.Name)
		}
	}
	fmt.Fprintf(out, "\n  created PR #%d  %s\n", created.ID, render.Line(created.Title))
	fmt.Fprintf(out, "  reviewers on it: %s\n", joinOrNone(got))
	fmt.Fprintf(out, "  %s\n", created.URL)
	return nil
}

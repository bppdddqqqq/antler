package cli

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/bitbucket"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// ---------- pr ----------

func prRegistration() registration {
	return registration{
		spec: Spec{
			Name: "pr",
			Args: []Arg{{Name: "id"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleCode, Hint: "repo"}},
			Flags: append(bbFlags(),
				Flag{Long: "--no-merge-check", Kind: Bool,
					Help: "skip the extra mergeability call on open PRs"},
				Flag{Long: "--no-checks", Kind: Bool,
					Help: "skip the extra call(s) reading the head commit's CI checks"},
				Flag{Long: "--issue", Kind: Bool,
					Help: "print only the issue key the PR's source branch (else its title) names"}),
		},
		help: "fetch a pull request",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "fetch a pull request", runPR)
		},
	}
}

func runPR(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	repo, err := env.codeRepoRef(flags)
	if err != nil {
		return err
	}
	c, src, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	if flags.Bool("issue") {
		return runPRIssue(ctx, env, c, repo, args[0])
	}
	asJSON, raw := env.jsonMode()
	if raw {
		// An adapter that keeps the bytes of its own read hands them back
		// from that read: GitHub's single pull-request read is the whole
		// payload, merge state included, so there is no second request to go
		// round it with. It used to fall through to the Bitbucket route below
		// and be refused there (#251), closing the escape hatch to fields the
		// model does not carry, such as mergeable_state.
		if lr, ok := c.(interface{ LastRaw() []byte }); ok {
			if _, _, err := c.PR(ctx, repo, args[0], false); err != nil {
				return err
			}
			_, err := render.EmitRaw(env.Stdout, lr.LastRaw(), true)
			return err
		}
		// Otherwise the escape hatch answers with the server's own payload by
		// going round the adapter rather than through it. This is the only
		// place a forge's own schema still reaches the user, and it is opt-in.
		return env.emitRawPR(ctx, flags, args[0])
	}
	pr, mc, err := c.PR(ctx, repo, args[0], !flags.Bool("no-merge-check"))
	if err != nil {
		return err
	}
	build, mergeBuild := env.prBuilds(ctx, repo, pr)
	doc := prJSON{PullRequest: *pr, Merge: mc, Build: build, MergeBuild: mergeBuild}
	if !flags.Bool("no-checks") {
		doc.Checks, doc.ChecksUnavailable = prChecks(ctx, c, src, repo, pr)
	}
	if handled, err := render.Emit(env.Stdout, doc, asJSON); handled {
		return err
	}
	return renderPR(env, flags, &doc)
}

// prJSON is the --json document: the pull request plus the merge check, which
// is a second call and therefore not a field on the model itself.
//
// forge.PullRequest carries no MarshalJSON of its own -- a custom marshaller
// on a type meant to be embedded is a trap: Go promotes an embedded type's
// MarshalJSON to the outer struct when the outer struct defines none of its
// own, which would make json.Marshal(prJSON{...}) call PullRequest's method
// exclusively and silently drop Merge from the output entirely, not merely
// omit it. Embedding it plainly, with no marshaller anywhere in this type,
// is what keeps ordinary struct-field reflection in charge of both the
// pull request's fields and Merge.
type prJSON struct {
	forge.PullRequest
	Merge *forge.MergeCheck `json:"merge,omitempty"`
	// Build and MergeBuild are the continuous-integration lines: absent when
	// the organisation has no ci role or the repository no jenkins.repos
	// entry, and never an error when the server could not be asked.
	Build      *prBuild `json:"build,omitempty"`
	MergeBuild *prBuild `json:"mergeBuild,omitempty"`
	// Checks is what CI reported on the head commit, through the code host:
	// absent under --no-checks or when it could not be read, and [] when it
	// was read and nothing was reported -- a pointer for exactly that
	// difference. ChecksUnavailable says why a read that was attempted has
	// no answer; it never fails the pull request's own read.
	Checks            *[]forge.Check `json:"checks,omitempty"`
	ChecksUnavailable string         `json:"checksUnavailable,omitempty"`
}

// emitRawPR is `pr`'s --json-raw escape hatch: the same fetch this command has
// always made, going AROUND the forge adapter rather than through it, so the
// bytes handed back are the server's own and not the normalised model. This
// is the only place a forge's own schema still reaches the user, and it is
// opt-in -- --json now means the model, everywhere else.
func (e *Env) emitRawPR(ctx context.Context, flags flagLookup, id string) error {
	project := e.bbProject(flags.String("project"))
	repo, err := e.bbOneRepo(flags)
	if err != nil {
		return err
	}
	c, err := e.bbClient()
	if err != nil {
		return err
	}
	raw, _, err := c.JSONRaw(ctx, bitbucket.Base(project, repo)+"/pull-requests/"+id, nil, nil)
	if err != nil {
		return err
	}
	_, err = render.EmitRaw(e.Stdout, raw, true)
	return err
}

// renderPR is the formatted-text view, reading the model's fields rather than
// a server's map keys -- the printed bytes are unchanged, only where they come
// from.
func renderPR(env *Env, flags flagLookup, doc *prJSON) error {
	pr, mc, build, mergeBuild := &doc.PullRequest, doc.Merge, doc.Build, doc.MergeBuild
	checksAsked := doc.Checks != nil || doc.ChecksUnavailable != ""
	project := env.bbProject(flags.String("project"))
	repo, err := env.bbOneRepo(flags)
	if err != nil {
		return err
	}

	out, p := env.Stdout, env.painter()
	draft := ""
	if pr.Draft {
		draft = "  (DRAFT)"
	}
	fmt.Fprintf(out, "\n%s  %s\n", p.Paint(fmt.Sprintf("PR #%d", pr.ID), "bold", "cyan"), render.Line(pr.Title))
	fmt.Fprintf(out, "  state=%s%s  author=%s\n",
		prStateText(p, strings.ToUpper(pr.State)), draft, person(pr.Author.DisplayName))
	fmt.Fprintf(out, "  %s -> %s\n", pr.Source.Display, pr.Target.Display)
	fmt.Fprintf(out, "  approvals=%s\n", forge.ApprovalText(pr.Reviewers))

	if len(pr.Reviewers) > 0 {
		fmt.Fprintf(out, "\n  reviewers:\n")
		// approved first, then needs-work, then the silent majority
		rank := map[string]int{"approved": 0, "needs-work": 1}
		order := make([]int, len(pr.Reviewers))
		for i := range order {
			order[i] = i
		}
		rankOf := func(i int) int {
			if v, ok := rank[pr.Reviewers[i].Status]; ok {
				return v
			}
			return 2
		}
		sort.SliceStable(order, func(i, j int) bool { return rankOf(order[i]) < rankOf(order[j]) })
		marks := map[string]string{"approved": "OK  ", "needs-work": "WORK"}
		colours := map[string]string{"approved": "green", "needs-work": "yellow"}
		for _, i := range order {
			r := pr.Reviewers[i]
			mark, ok := marks[r.Status]
			if !ok {
				mark = "-   "
			}
			colour, ok := colours[r.Status]
			if !ok {
				colour = "dim"
			}
			fmt.Fprintf(out, "    %s %s\n", p.Paint(mark, colour), person(r.User.DisplayName))
		}
	}

	if mc != nil {
		fmt.Fprintf(out, "\n  %s\n", mergeableLine(mc))
		for _, v := range mc.Vetoes {
			fmt.Fprintf(out, "    blocked: %s - %s\n", render.Line(v.Summary), render.Line(v.Detail))
		}
	}

	if build != nil || mergeBuild != nil || checksAsked {
		fmt.Fprintln(out)
		if build != nil {
			fmt.Fprintf(out, "  %s\n", prBuildLine("build", build))
		}
		if mergeBuild != nil {
			fmt.Fprintf(out, "  %s\n", prBuildLine("merge build", mergeBuild))
		}
		if checksAsked {
			fmt.Fprintf(out, "  %s\n", prChecksLine(doc.Checks, doc.ChecksUnavailable))
		}
	}

	fmt.Fprintf(out, "\n  url=%s\n", pr.URL)
	if pr.Description != "" {
		fmt.Fprintf(out, "\n%s\n", sectionTitle(p, "description"))
		fmt.Fprintln(out, render.Trunc(pr.Description, env.Opts.MaxChars))
	}

	if src, err := env.codeSource(); err == nil {
		env.markSeen(prRefKey(src, project+"/"+repo, pr.ID), prUpdatedMillis(pr.Updated))
	}
	return nil
}

// prUpdatedMillis is the model's Updated back on the millisecond scale
// render.TS and state.Epoch both expect. A zero time -- the model's way of
// saying the server never gave a timestamp -- becomes 0 rather than
// time.Time{}'s own (large negative) UnixMilli, which is what keeps "no
// information" from being misread as a real, very old date.
func prUpdatedMillis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

// mergeableLine is the `mergeable=` line, lowercase, because tooling greps it.
//
// str(bool) gave "mergeable=False", which no test for 'mergeable=false' ever
// matched, so a negated grep read every non-true value as "no veto".
//
// The model's CanMerge is a plain bool, not a pointer, so "the server didn't
// say" and "the server said no" are no longer distinguishable here -- that
// distinction already left when the adapter decoded the response. This is
// called only when mc is non-nil, which now means only "the merge check was
// not asked for" (the PR is not open, or --no-merge-check) -- a merge check
// that was asked for and failed fails the whole read instead (see the
// adapter's PR method), so it never reaches here as a silent nil. This
// prints "false" for both remaining cases, same as a genuine no.
//
// The exception is a check the server has not finished (#250): GitHub
// answers null while it recomputes, and that prints "unknown", the word the
// agent documents already give for "no answer" and the one a grep for
// "true" reads safely.
func mergeableLine(mc *forge.MergeCheck) string {
	state := "false"
	switch {
	case mc.CanMerge:
		state = "true"
	case mc.Pending:
		state = "unknown"
	}
	conflicted := ""
	if mc.Conflicted {
		conflicted = "  CONFLICTED"
	}
	return "mergeable=" + state + conflicted
}

// pyBool renders a bool the way Python's str() does, which the mergeable line
// prints -- True/False, and None for a field the server omitted.
func pyBool(v any) string {
	b, ok := v.(bool)
	if !ok {
		return "None"
	}
	if b {
		return "True"
	}
	return "False"
}

// ---------- branches ----------

func branchesRegistration() registration {
	return registration{
		spec: Spec{
			Name: "branches",
			Flags: append(bbFlags(),
				Flag{Long: "--limit", Short: "-n", Kind: Int, DefInt: 25, Help: "at most N branches per repository"},
				Flag{Long: "--filter", Short: "-f", Kind: String, Help: "substring filter on the branch name"},
				Flag{Long: "--base", Kind: String, Help: "compute ahead/behind against this branch"},
				Flag{Long: "--order-by", Kind: String, DefStr: "MODIFICATION",
					Choices: []string{"MODIFICATION", "ALPHABETICAL"}},
			),
		},
		help: "list branches across the remembered repos",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "list branches across the remembered repos", runBranches)
		},
	}
}

func runBranches(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	project := env.bbProject(flags.String("project"))
	repos, err := env.bbRepos(flags)
	if err != nil {
		return err
	}
	c, _, err := env.code(config.RoleCode)
	if err != nil {
		return err
	}
	asJSON, raw := env.jsonMode()
	if raw {
		return env.emitRawBranches(ctx, project, repos, flags)
	}

	// One fetch through the adapter feeds both the text view below and
	// --json: forge.Branch now carries everything the Python implementation's own
	// ?details=true blob does (AheadBehind, Commit, OutgoingPR), so there is
	// exactly one place that decides what a branch is, matching pr/prs.
	q := forge.BranchQuery{
		Match: flags.String("filter"), Limit: flags.Int("limit"),
		Base: flags.String("base"), OrderBy: flags.String("order-by"),
	}
	collected := map[string][]forge.Branch{}
	for _, repo := range repos {
		ref, err := env.codeRepoRefForRepo(flags, repo)
		if err != nil {
			return err
		}
		bs, err := c.Branches(ctx, ref, q)
		if err != nil {
			return err
		}
		collected[repo] = bs
	}

	if asJSON {
		_, err := render.Emit(env.Stdout, branchesByRepo{repos: repos, collected: collected}, true)
		return err
	}

	out := env.Stdout
	total := 0
	for _, repo := range repos {
		total += len(collected[repo])
	}
	filt := ""
	if f := flags.String("filter"); f != "" {
		filt = " matching " + pyRepr(f)
	}
	fmt.Fprintf(out, "\n%d branch(es)%s across %d repo(s)%s\n", total, filt, len(repos), codeScope(project))
	for _, repo := range repos {
		vals := collected[repo]
		fmt.Fprintf(out, "\n  %s - %d branch(es)\n", repoLabel(project, repo), len(vals))
		if len(vals) == 0 {
			fmt.Fprintln(out, "    (none)")
			continue
		}
		for _, b := range vals {
			var marks []string
			if b.Default {
				marks = append(marks, "default")
			}
			if b.AheadBehind != nil {
				marks = append(marks, fmt.Sprintf("ahead %d, behind %d", b.AheadBehind.Ahead, b.AheadBehind.Behind))
			}
			if b.OutgoingPR != nil {
				marks = append(marks, fmt.Sprintf("PR #%d %s", b.OutgoingPR.ID, strings.ToUpper(b.OutgoingPR.State)))
			}
			tag := ""
			if len(marks) > 0 {
				tag = "  [" + strings.Join(marks, ", ") + "]"
			}
			fmt.Fprintf(out, "    %s%s\n", render.Trunc(render.Line(b.Display), 68), tag)
			if b.Commit != nil {
				author := person(b.Commit.Author.DisplayName)
				if author == "" {
					author = b.Commit.Author.Name
				}
				fmt.Fprintf(out, "      %s · %s · %s\n",
					clip(b.Commit.Display, 9), author, render.TS(prUpdatedMillis(b.Commit.When)))
			}
		}
	}
	return nil
}

// emitRawBranches is `branches`' --json-raw escape hatch: the exact fetch
// this command has always made -- per repo, going AROUND the forge adapter
// rather than through it, so the bytes handed back are the server's own.
// This is the Python implementation's cmd_branches request, unchanged: limit, orderBy,
// details=true always, filterText and base only when given.
func (e *Env) emitRawBranches(ctx context.Context, project string, repos []string, flags flagLookup) error {
	c, err := e.bbClient()
	if err != nil {
		return err
	}
	collected := map[string]rawList{}
	for _, repo := range repos {
		q := urlValues("limit", fmt.Sprint(flags.Int("limit")),
			"orderBy", flags.String("order-by"), "details", "true")
		if f := flags.String("filter"); f != "" {
			q["filterText"] = []string{f}
		}
		if b := flags.String("base"); b != "" {
			q["base"] = []string{b}
		}
		raw, _, err := c.JSONRaw(ctx, bitbucket.Base(project, repo)+"/branches", q, nil)
		if err != nil {
			return err
		}
		values, err := rawField(raw, "values")
		if err != nil {
			return err
		}
		if collected[repo], err = decodeRawList(values); err != nil {
			return err
		}
	}
	body, err := marshalRepoMap(repos, collected)
	if err != nil {
		return err
	}
	_, err = render.EmitRaw(e.Stdout, body, true)
	return err
}

// branchesByRepo is branches' --json document: a map from repo to its
// branches, in the order the repos were asked for -- the same per-repo shape
// the Python implementation's own dict has, with normalised forge.Branch values standing in
// for the server's raw ones. Built by hand for the same reason prsByRepo is
// (internal/cli/bitbucket.go): encoding/json sorts a plain map's string keys
// alphabetically, which would reorder this away from the order --repo (or the
// configured repo list) gave.
type branchesByRepo struct {
	repos     []string
	collected map[string][]forge.Branch
}

// MarshalJSON never lets a repo's entry go out as null: collected[repo] is
// nil only for a repo this command never actually fetched, which does not
// happen in this file's own call site, but a nil slice would still marshal as
// null and break an agent's `.[repo][]` the same way prsByRepo's own
// initialisation exists to prevent.
func (m branchesByRepo) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, repo := range m.repos {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, err := marshalNoEscape(repo)
		if err != nil {
			return nil, err
		}
		buf.Write(k)
		buf.WriteByte(':')
		bs := m.collected[repo]
		if bs == nil {
			bs = []forge.Branch{}
		}
		v, err := marshalNoEscape(bs)
		if err != nil {
			return nil, err
		}
		buf.Write(v)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/write"
)

// The three ci writes. Everything else under `ci` reads, and these three reach
// the server only through ci.Writer, which (*Env).ciWriter builds with the
// gate as its Sender: the read path (ciFor) has no way to a POST. Each reads
// first, so the confirmation shows what is about to be rebuilt, started or
// stopped, and each runs under the one gate -- write.Confirm, then
// write.CallReply.

func ciRebuildRegistration() registration {
	const help = "WRITE: queue a new build of a job with the exact parameters build <n> ran with"
	return registration{
		spec: Spec{
			Name:  "rebuild",
			Args:  []Arg{{Name: "build", Help: "<job path>#<n>, or the job path alone for its last build"}},
			Keys:  ciKeys(),
			Flags: writeFlags(),
		},
		help:   help,
		writes: scopeShared,
		group:  "ci",
		build:  func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runCIRebuild) },
	}
}

func ciRunRegistration() registration {
	const help = "WRITE: queue a build of a job with chosen parameters, every one of them shown before it is sent"
	return registration{
		spec: Spec{
			Name: "run",
			Args: []Arg{{Name: "job", Help: "a job path, without #<n>; --from starts from a build's values"}},
			Keys: ciKeys(),
			Flags: append([]Flag{
				{Long: "--param", Kind: StringSlice, Help: "NAME=VALUE for one parameter the job defines; repeatable. The rest take the job's default, or with --from that build's value"},
				{Long: "--from", Kind: Int, Help: "start from the values build <n> ran with, rather than the job's defaults"},
			}, writeFlags()...),
		},
		help:   help,
		writes: scopeShared,
		group:  "ci",
		build:  func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runCIRun) },
	}
}

func ciAbortRegistration() registration {
	const help = "WRITE: stop a running build"
	return registration{
		spec: Spec{
			Name:  "abort",
			Args:  []Arg{{Name: "build", Help: "<job path>#<n>, or the job path alone for its last build; refused unless it is running"}},
			Keys:  ciKeys(),
			Flags: writeFlags(),
		},
		help:   help,
		writes: scopeShared,
		group:  "ci",
		build:  func(env *Env, spec Spec) *cobra.Command { return newSubcommand(env, spec, help, runCIAbort) },
	}
}

// ciWriteTarget is ciTarget for a write: the writer, built with the gate, and
// the job path resolved through the writer's own reads, in write mode (a base a
// cloned repository chose never expands a write's path; see resolveJob).
func ciWriteTarget(ctx context.Context, env *Env, flags flagLookup, arg string) (ci.Writer, *gateSender, ci.JobPath, int, error) {
	raw, n, err := ci.ParseRef(arg)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	w, sender, _, err := env.ciWriter(flags)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	p, err := env.resolveJob(ctx, w, raw, true)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	return w, sender, p, n, nil
}

// ciRebuildResult is `ci rebuild --json`: the job, the build it copied, the
// parameters it sent, and the queue item Jenkins answered with.
type ciRebuildResult struct {
	Job         ci.JobPath `json:"job"`
	RebuiltFrom int        `json:"rebuiltFrom"`
	Parameters  []ci.Param `json:"parameters"`
	QueueURL    string     `json:"queueUrl"`
}

// ciParamShown caps a parameter's value in the confirmation; the request
// itself carries it whole, and --dry-run prints it whole.
const ciParamShown = 120

func runCIRebuild(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	w, sender, p, n, err := ciWriteTarget(ctx, env, flags, args[0])
	if err != nil {
		return err
	}
	plan, err := w.PlanRebuild(ctx, p, n)
	if errors.Is(err, ci.ErrNoSuchBuild) {
		return ciBuildMissing(p, n)
	}
	if err != nil {
		return err
	}
	b := plan.Build
	summary := ciRebuildSummary(p, plan)
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)
	q, err := w.Rebuild(ctx, plan)
	if err != nil || q == nil {
		return err
	}
	res := ciRebuildResult{Job: p, RebuiltFrom: b.Number, Parameters: plan.Params, QueueURL: q.QueueURL}
	if handled, err := emitWrite(env, sender, res); handled {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  queued a rebuild of %s #%d\n", ciPath(p), b.Number)
	fmt.Fprint(env.Stdout, ciQueuedLines(p, q))
	return nil
}

// ciRebuildSummary is the confirmation of a rebuild. A server's own note, when
// the plan carries one, replaces the parameter sentence: that sentence would
// claim the build had none when the server is what carries its inputs over.
func ciRebuildSummary(p ci.JobPath, plan *ci.RebuildPlan) string {
	b := plan.Build
	summary := fmt.Sprintf("  REBUILD %s #%d (%s)?\n    queues a new build", ciPath(p), b.Number, ciStatus(b))
	if plan.Note != "" {
		summary += "\n    " + render.Line(plan.Note)
	} else if len(plan.Params) == 0 {
		summary += " with no parameters, as #" + fmt.Sprint(b.Number) + " had none"
	} else {
		summary += fmt.Sprintf(" with the %d parameters #%d ran with:", len(plan.Params), b.Number)
		for _, prm := range plan.Params {
			summary += fmt.Sprintf("\n      %s=%s", render.Line(prm.Name), render.Trunc(render.Line(prm.Value), ciParamShown))
		}
	}
	if b.URL != "" {
		summary += "\n    " + render.Line(b.URL)
	}
	return summary
}

// ciRunResult is `ci run --json`: the job, the build whose values were the
// base (absent without --from), every parameter sent with where its value
// came from, and the queue item Jenkins answered with.
type ciRunResult struct {
	Job        ci.JobPath    `json:"job"`
	From       int           `json:"from,omitempty"`
	Parameters []ci.RunParam `json:"parameters"`
	QueueURL   string        `json:"queueUrl"`
}

func runCIRun(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	// Everything that needs no server is refused before one is asked.
	overrides, err := ci.ParseOverrides(flags.Strings("param"))
	if err != nil {
		return err
	}
	from := flags.Int("from")
	if flags.Changed("from") && from <= 0 {
		return fmt.Errorf("--from takes the number of a build, 1 or more; got %d", from)
	}
	if _, n, err := ci.ParseRef(args[0]); err != nil {
		return err
	} else if n != 0 {
		// A "#4" typed out of habit must not quietly become --from 4, nor be
		// dropped: which values a run starts from is said, never inferred.
		return fmt.Errorf("ci run takes a job path, not a build; to start from the values #%d ran with, give --from %d", n, n)
	}
	w, sender, p, _, err := ciWriteTarget(ctx, env, flags, args[0])
	if err != nil {
		return err
	}
	plan, err := w.PlanRun(ctx, p, from, overrides)
	if errors.Is(err, ci.ErrNoSuchBuild) {
		return ciBuildMissing(p, from)
	}
	if err != nil {
		return err
	}
	approval, err := write.Confirm(env.gate(flags), ciRunSummary(p, plan))
	if err != nil {
		return err
	}
	sender.approve(approval)
	q, err := w.Run(ctx, plan)
	if err != nil || q == nil {
		return err
	}
	res := ciRunResult{Job: p, From: from, Parameters: plan.Params, QueueURL: q.QueueURL}
	if handled, err := emitWrite(env, sender, res); handled {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  queued a run of %s\n", ciPath(p))
	fmt.Fprint(env.Stdout, ciQueuedLines(p, q))
	return nil
}

// ciRunSummary is the confirmation of a run. It lists EVERY parameter the run
// sends, not only the ones set: a job of this kind can wipe a database through
// a boolean left at its default, so nothing that goes out may go unseen. The
// queue's re-run dry run prints this too, above the whole form.
func ciRunSummary(p ci.JobPath, plan *ci.RunPlan) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "  RUN %s", ciPath(p))
	if plan.From != nil {
		fmt.Fprintf(&sb, ", from the values #%d (%s) ran with", plan.From.Number, ciStatus(*plan.From))
	}
	sb.WriteString("?\n    queues a new build")
	if len(plan.Params) == 0 {
		sb.WriteString(" with no parameters; the job defines none")
	} else {
		fmt.Fprintf(&sb, " with all %d parameters the job defines:", len(plan.Params))
		for _, prm := range plan.Params {
			fmt.Fprintf(&sb, "\n      %s=%s  (%s)", render.Line(prm.Name),
				render.Trunc(render.Line(prm.Value), ciParamShown), ciRunSource(prm, plan.From))
		}
	}
	if plan.JobURL != "" {
		sb.WriteString("\n    " + render.Line(plan.JobURL))
	}
	return sb.String()
}

// ciRunSource is where a run's parameter got its value, as the confirmation
// names it.
func ciRunSource(prm ci.RunParam, from *ci.Build) string {
	s := string(prm.Source)
	switch {
	case prm.Source == ci.SourceBuild && from != nil:
		s = fmt.Sprintf("from #%d", from.Number)
	case prm.NotInBuild && from != nil:
		s = fmt.Sprintf("default; #%d did not have it", from.Number)
	}
	if prm.Value == "" {
		s += ", empty"
	}
	return s
}

// ciAbortResult is `ci abort --json`. StopRequested, not "stopped": Jenkins
// stops a build at the next point it can interrupt, after it has answered.
type ciAbortResult struct {
	Job           ci.JobPath `json:"job"`
	Number        int        `json:"number"`
	StopRequested bool       `json:"stopRequested"`
}

func runCIAbort(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	w, sender, p, n, err := ciWriteTarget(ctx, env, flags, args[0])
	if err != nil {
		return err
	}
	b, err := w.Build(ctx, p, n)
	if errors.Is(err, ci.ErrNoSuchBuild) {
		return ciBuildMissing(p, n)
	}
	if err != nil {
		return err
	}
	// Refused before the prompt: a person must not be asked to confirm
	// stopping something that has already stopped.
	if !b.Running {
		finished := ciStatus(*b)
		if b.Result == "" {
			finished = "with no result"
		}
		return fmt.Errorf("build #%d of %s is not running; it finished %s", b.Number, ciPath(p), finished)
	}
	cause := b.Cause
	if cause == "" {
		cause = "(the server gave no cause)"
	}
	// When it started, never how long it has run: the plugin's queue sends a
	// write only if its dry run, made again at the send, reads exactly as the
	// one approved, and an elapsed time never does -- no abort of a running
	// build could be sent through it (measured on GitHub Actions).
	started := ciWhen(b.Started)
	if started == "" {
		started = "unknown"
	}
	summary := fmt.Sprintf("  ABORT %s #%d?\n    cause: %s\n    started: %s",
		ciPath(p), b.Number, render.Line(cause), started)
	if b.URL != "" {
		summary += "\n    " + render.Line(b.URL)
	}
	approval, err := write.Confirm(env.gate(flags), summary)
	if err != nil {
		return err
	}
	sender.approve(approval)
	ok, err := w.Abort(ctx, p, b.Number)
	if err != nil || !ok {
		return err
	}
	if handled, err := emitWrite(env, sender, ciAbortResult{Job: p, Number: b.Number, StopRequested: true}); handled {
		return err
	}
	fmt.Fprintf(env.Stdout, "\n  asked the CI server to stop %s #%d; it stops at the next point it can interrupt\n", ciPath(p), b.Number)
	return nil
}

// ciQueuedLines says where the new build will appear. A server that answered
// with no queue item (Jenkins without a Location, GitHub's dispatch) leaves
// nothing to link, so the line names the command that lists it once it starts.
func ciQueuedLines(p ci.JobPath, q *ci.Queued) string {
	if q.QueueURL != "" {
		return "  queue item: " + render.Line(q.QueueURL) + "\n"
	}
	return fmt.Sprintf("  the server named no queue item; antler ci builds %s lists the build once it starts\n", ciPath(p))
}

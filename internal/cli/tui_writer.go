package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/internal/write"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// tuiIssueWriter is the TUI's issue writes, satisfied here rather than in
// internal/tui for the same reason its code writer is: write.Call and the gate
// live on this side of the import, and the TUI holding either would be a
// second way to write.
//
// Each write issues the SAME requests its command does, through the same
// gate, so the --dry-run line the modal shows is `antler issue assign`'s or
// `antler issue create`'s own.
type tuiIssueWriter struct {
	env  *Env
	gate write.Gate
}

func (w tuiIssueWriter) Assign(ctx context.Context, issueKey, login string) error {
	// The tracker the issue row came from, through the same writer antler
	// issue assign uses -- Jira's PUT .../assignee, GitLab's assignee_ids,
	// GitHub's assignees -- so the modal's bytes are that command's own. A
	// contract with no issue writer is refused here in issueWriterWithGate's
	// own words, before any credential is read.
	iw, sender, _, err := w.env.issueWriterWithGate(config.RoleIssues, w.gate)
	if err != nil {
		return err
	}
	if login == "" {
		// Who the credential belongs to is this side's question, answered
		// the way antler issue assign --me answers it: the tracker's own
		// identity, a login on Data Center and an accountId on Cloud. The
		// TUI never names a user, because guessing would assign somebody
		// else's ticket to them.
		name, err := w.env.issueMe(ctx)
		if err != nil {
			return err
		}
		login = name
	}
	// The modal is this write's confirmation, and write.Confirm is what turns
	// it into the token Call requires. Under bubbletea Yes is true on the
	// execute half -- this process owns stdin -- and the summary lands in the
	// buffer the modal shows.
	a, err := write.Confirm(w.gate, fmt.Sprintf("  ASSIGN %s to %s?", issueKey, login))
	if err != nil {
		return err
	}
	sender.approve(a)
	_, err = iw.Assign(ctx, issueKey, &login)
	return err
}

// Create sends a planned issue create through the tracker's own writer and
// the same gate an `antler issue create` goes through, and answers the key the
// TUI opens. The modal is the confirmation, so write.Confirm mints the token
// here exactly as newTUICodeWriter does; the plan's summary is already above
// the dry-run in the modal, so what Confirm prints is a line saying so rather
// than the summary a second time.
func (w tuiIssueWriter) Create(ctx context.Context, p create.IssuePlan) (string, error) {
	iw, sender, _, err := w.env.issueWriterWithGate(config.RoleIssues, w.gate)
	if err != nil {
		return "", err
	}
	a, err := write.Confirm(w.gate, "  the modal is this write's confirmation.")
	if err != nil {
		return "", err
	}
	sender.approve(a)
	res, err := iw.Create(ctx, p.Intent)
	if err != nil || res == nil {
		return "", err
	}
	return w.env.createdIssueKey(res, p.Intent.Project), nil
}

// tuiPlanIssueCreate is Options.PlanIssueCreate: antler issue create's own
// planning, which reads and never prints.
func (e *Env) tuiPlanIssueCreate(ctx context.Context, r create.IssueRequest) (create.IssuePlan, error) {
	return e.planIssueCreate(ctx, r)
}

// newTUICodeWriter is what turns the TUI's consent -- the modal -- into the
// gate's answers for a code-host write. Yes is true on the execute half
// because under bubbletea this process owns stdin, so write.Confirm cannot
// prompt and must not be the gate. That is the existing contract restated,
// not a new hole: the Python Writer passed --yes to its subprocess for the
// same reason. What makes it safe is rail 5 -- one call site, asserted by
// parsing internal/tui.
//
// Stdout is a buffer, never the terminal: the modal shows write.Call's own
// dry-run bytes, and letting them reach the real stdout would scribble over
// the alt-screen bubbletea is drawing on.
func (e *Env) newTUICodeWriter(dryRun bool) (forge.CodeWriter, *bytes.Buffer, error) {
	var buf bytes.Buffer
	// Target is set here because this gate is built by hand rather than by
	// Env.gate, which is where a command's gate gets it: on another
	// organisation's entry, or under a narrowing --for, the modal's bytes
	// name the organisation and host the write reaches, as the command
	// line's prompt does. It is empty when the primary acts, so a
	// single-organisation modal does not move.
	gate := write.Gate{Yes: !dryRun, DryRun: dryRun, Stdout: &buf, Target: e.writeTargetFor(config.RoleCode)}
	w, sender, _, err := e.codeWriterWithGate(config.RoleCode, gate)
	if err != nil {
		return w, &buf, err
	}
	// write.Confirm is what mints the token write.Call requires, and it is
	// called here because this is where the modal's consent becomes the
	// gate's answers. It cannot prompt -- Yes is true on the execute half --
	// so what it does is record that the asking happened, in the buffer the
	// modal shows.
	a, err := write.Confirm(gate, "  the modal is this write's confirmation.")
	if err != nil {
		return w, &buf, err
	}
	sender.approve(a)
	return w, &buf, nil
}

// newTUIIssueWriter builds one for a single write. The gate carries the answers
// to --dry-run and --yes, which is why this is per-write rather than cached:
// a writer kept across both halves would be a writer that had stopped asking.
func (e *Env) newTUIIssueWriter(dryRun bool) (tui.IssueWriter, *bytes.Buffer, error) {
	var buf bytes.Buffer
	// Stdout is a buffer, never the terminal: the modal shows write.Call's
	// own dry-run bytes, and letting them reach the real stdout would
	// scribble over the alt-screen bubbletea is drawing on. No client is
	// opened here: an assign and a create each open the writer of whichever
	// tracker fills the issues role.
	//
	// Target for newTUICodeWriter's reason: this gate is hand-built, not
	// Env.gate's, so it is told which organisation and host it reaches.
	return tuiIssueWriter{env: e, gate: write.Gate{Yes: !dryRun, DryRun: dryRun, Stdout: &buf,
		Target: e.writeTargetFor(config.RoleIssues)}}, &buf, nil
}

// tuiPlanPRCreate is Options.PlanPRCreate: antler pr create's own planning, run
// against the adapter its writer would use. The gate is a dry-run one writing
// nowhere -- planning only reads, and a gate that could send would be a
// writer the modal never confirmed. Nothing mints an approval for its sender
// either, so a write reaching it would be refused as ErrUnconfirmed before
// the dry-run is even consulted.
func (e *Env) tuiPlanPRCreate(ctx context.Context, r create.PRRequest) (create.PRPlan, error) {
	w, _, _, err := e.codeWriterWithGate(config.RoleCode, write.Gate{DryRun: true, Stdout: io.Discard})
	if err != nil {
		return create.PRPlan{}, err
	}
	p, err := e.planPRCreate(ctx, w, r)
	if err != nil {
		return p, err
	}
	if len(p.Intent.Reviewers) > 0 {
		p.Warning = e.reviewerWarning(ctx, p.Intent.Reviewers)
	}
	return p, nil
}

// tuiPRCreateDefaults is Options.PRCreateDefaults: the template's pre-fill,
// read through the same adapter and the same never-sending gate the planner
// uses. A writer that cannot be built is a problem line, so the editor still
// opens on a template that says why it is empty.
func (e *Env) tuiPRCreateDefaults(ctx context.Context, repo forge.RepoRef, source string) create.PRDefaults {
	w, _, _, err := e.codeWriterWithGate(config.RoleCode, write.Gate{DryRun: true, Stdout: io.Discard})
	if err != nil {
		return create.PRDefaults{Problems: []string{"anything from the code host: " + err.Error()}}
	}
	return e.prCreateDefaults(ctx, w, repo, source)
}

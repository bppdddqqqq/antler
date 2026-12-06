package cli

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/bppdddqqqq/antler/internal/ref"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// tuiNotifications is what a TUI notifications section loads (#127): `antler
// log`'s own report, through notifRead, as rows for the dashboard to draw.
//
// It is the READ half of runNotif and nothing else. runNotif's two writes --
// pruning a ping whose entity has moved, and --seen -- stay in runNotif,
// because this section is the one screen whose entire content is the seen
// marks: if a load marked or pruned, one visit would change what the next
// `antler log` says, and a scroll would empty it for good.
// TestANotificationsSectionLeavesTheStateFileAlone asserts the file's bytes.
//
// It runs against a copy of the Env whose Stderr is a buffer. The program owns
// the alt screen, so anything notifRead would have said on stderr -- a watched
// entity it could not read, a state file it ignored -- would land on the
// primary screen behind it (#139). The buffer's lines become the report's
// Notes and are drawn under the rows instead. Everything else in the copy is
// shared and read-only.
//
// The flags are the ZERO flagLookup: a section has no --project, --repo or
// --stale, so the scope and thresholds are the configured ones, which is what
// a bare `antler log` uses.
//
// orgs are the other organisations antler tui holds options for, and only
// their keys are read: a row of one of them is shown, any other foreign row
// dropped (notifTUIReport). notes are tuiOrgs' sentences for the
// organisations it could not open, handed on to every load.
func (e *Env) tuiNotifications(notes []string, orgs map[string]tui.Options) func(context.Context, int) (tui.NotificationReport, error) {
	open := map[string]bool{}
	for o := range orgs {
		open[o] = true
	}
	return func(ctx context.Context, limit int) (tui.NotificationReport, error) {
		if limit <= 0 {
			limit = notifDefaultLimit
		}
		scan, warnings, err := e.tuiNotifScan(ctx, limit)
		if err != nil {
			return tui.NotificationReport{}, err
		}
		return notifTUIReport(scan, warnings, open, notes), nil
	}
}

// tuiNotifScan is the read half a notifications section and the Overview's
// Needs you share: `antler log`'s scan with the configured scope and
// thresholds, through a copy of the Env whose Stderr is a buffer, handed back
// with what that buffer caught. It writes nothing -- see tuiNotifications.
func (e *Env) tuiNotifScan(ctx context.Context, limit int) (*notifScan, string, error) {
	var warn bytes.Buffer
	quiet := *e
	quiet.Stderr = &warn
	stale, err := quiet.staleMS(flagLookup{})
	if err != nil {
		return nil, "", err
	}
	scan, err := quiet.notifRead(ctx, flagLookup{}, limit, stale)
	if err != nil {
		return nil, "", err
	}
	return scan, warn.String(), nil
}

// tuiNotes is what a scan's stderr would have said, one note per line,
// without the program-name prefix the alt screen has no use for.
func tuiNotes(warnings string) []string {
	var out []string
	for _, line := range strings.Split(warnings, "\n") {
		if line = strings.TrimSpace(strings.TrimPrefix(line, "antler: ")); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// notifTUIReport lays a scan out in the order `antler log` prints it: what
// changed, then what waits on others, then what waits on you -- each in the
// order the command sorts it, with the command's own second line as its why.
//
// A row read from another bound organisation (a watch naming its source) is
// SHOWN when open holds that organisation -- that is, when antler tui built
// it options of its own (ruling 12) -- carrying the organisation's name, and
// its ref as its label, the way `antler log` titles such a row. internal/tui
// then opens, seeds and writes it through that organisation's options alone:
// the same repository path and id, or the same key, on the acting host is a
// different entity, so a row whose organisation has no options is DROPPED
// instead and counted in a note naming the command that reads it from the
// right server. notes are the organisations antler tui could not open, said
// after that count and before whatever notifRead said on stderr.
func notifTUIReport(scan *notifScan, warnings string, open map[string]bool, notes []string) tui.NotificationReport {
	rep := tui.NotificationReport{NoMarks: len(scan.seen) == 0}
	var foreign []string
	add := func(r *notifRow, reason, why string) {
		org := ""
		if r.org != nil && r.org.Cfg != nil && r.org.Cfg.Resolution != nil {
			org = r.org.Cfg.Resolution.Org
		}
		if r.org != nil && !open[org] {
			if !slices.Contains(foreign, r.key) {
				foreign = append(foreign, r.key)
			}
			return
		}
		row := notifTUIRow(r, reason, why)
		if r.org != nil {
			row.Org, row.Label = org, render.Line(r.key)
		}
		rep.Rows = append(rep.Rows, row)
	}
	for _, r := range scan.changed {
		add(r, r.change, changedLine(r))
	}
	for _, r := range scan.them() {
		add(r, "WAIT", waitingLine(r))
	}
	for _, r := range scan.mine() {
		add(r, "YOU", waitingLine(r))
	}
	if len(foreign) > 0 {
		shown := make([]string, len(foreign))
		for i, k := range foreign {
			shown[i] = render.Line(k)
		}
		rep.Notes = append(rep.Notes, fmt.Sprintf("%d watched item(s) on other organisations — open with antler show <ref>: %s",
			len(foreign), strings.Join(shown, ", ")))
	}
	rep.Notes = append(rep.Notes, notes...)
	rep.Notes = append(rep.Notes, tuiNotes(warnings)...)
	return rep
}

// notifTUIRow names the entity the way the rest of the TUI does: a pull request
// by the model it was listed with, an issue by its key. The key is read back
// out of the row's own ref through the grammar that minted it, never
// re-spelled here.
func notifTUIRow(r *notifRow, reason, why string) tui.Notification {
	n := tui.Notification{Reason: reason, Label: r.label, Title: r.title, Why: []string{why}}
	if r.pr != nil {
		n.PR, n.Repo = r.pr, r.repo
		// In the host's word: a GitLab merge request was "PR #5" in Needs
		// you. A row of another organisation takes its ref instead
		// (notifTUIReport).
		if r.noun != "" {
			n.Label = fmt.Sprintf("%s #%d", r.noun, r.pr.ID)
		}
		return n
	}
	if id, err := ref.Parse(r.key); err == nil && id.Kind == ref.Issue {
		n.IssueKey = id.ID
	}
	return n
}

// prNoun is the code host's short word for a pull request, as a TUI row names
// one -- "MR" on GitLab -- by forge.Vocabulary, and "PR" where the host says
// none. Only the TUI's labels take it: `antler log` and `antler status` print
// "PR #5" whatever the host, and their --json carries that.
func prNoun(code forge.Code) string {
	if v, ok := code.(forge.Vocabulary); ok {
		if w := v.Words().PR; w != "" {
			return w
		}
	}
	return "PR"
}

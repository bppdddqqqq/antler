package tui

import (
	"fmt"
	"net/url"
	"strings"
)

// The confirmation, in words (G-S4). It was the gate's dry-run transcript
// and nothing else -- `[dry-run] body: {"text": "I think this is fine, but
// please double-che`, a comment's line breaks escaped inside JSON and cut at
// the edge -- with "[dry-run] nothing was sent." right above "y to confirm".
// It now says first what will happen: the action, where, and the text that
// will be sent as a person wrote it. The exact request is still there, behind
// r, and it is still the gate's own bytes, captured from the same dry run.
//
// Nothing here builds a request or reads one back from a server. The words
// come from the writeSpec the send is made from and from the gate's preview
// of it: the host is the one the gate's request line names, and anything the
// gate or the planner said -- a create's summary, a reviewer warning, the
// target: line naming another organisation -- is shown as it was said. A
// paraphrase of the REQUEST would be a second implementation of the most
// safety-critical text in the tool; a sentence about the spec is not.

// Preview is a write's dry-run as the modal reads it.
//
// Exported for one caller, as ActionTemplates is: internal/cli's test that
// this reads the gate's real output -- whose wording lives in internal/write
// and internal/cli, out of this package's reach -- the way it means to.
type Preview struct {
	// Said is every line that is neither the request nor the gate's own
	// bookkeeping: a planner's summary and warnings, an issue writer's
	// "ASSIGN ...?", the target: line. Shown as written, in order.
	Said []string
	// Request is the gate's "[dry-run]" lines -- method and URL, any
	// headers, the body -- verbatim, trimmed of their indent.
	Request []string
	// Host is the host the first request goes to, or "".
	Host string
	// NothingSent is whether the gate said nothing was sent, which a real
	// dry run always does.
	NothingSent bool
}

// The gate's lines the modal does not show as they are. dryRunPrefix marks a
// request line (internal/write's admit); nothingSent closes a dry run, and
// the modal says it in its own words instead ("Preview — nothing sent yet."),
// since a person here gave no --dry-run; dryRunGiven is write.Confirm's note
// for the flag nobody here passed, and modalIsConfirmation is the summary
// the TUI's own gate is confirmed with (internal/cli's newTUICodeWriter).
const (
	dryRunPrefix        = "[dry-run] "
	nothingSent         = "[dry-run] nothing was sent."
	dryRunGiven         = "--dry-run given; no confirmation needed, nothing will be sent."
	modalIsConfirmation = "the modal is this write's confirmation."
)

// ReadPreview splits a write's preview into what was said and what would be
// sent.
func ReadPreview(text string) Preview {
	var p Preview
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
		case t == nothingSent:
			p.NothingSent = true
		case strings.HasPrefix(t, dryRunPrefix):
			p.Request = append(p.Request, t)
			if p.Host == "" {
				p.Host = requestHost(t)
			}
		case t == dryRunGiven, t == modalIsConfirmation:
		default:
			p.Said = append(p.Said, strings.TrimRight(line, " \t"))
		}
	}
	return p
}

// requestHost is the host a "[dry-run] METHOD URL" line names, or "".
func requestHost(line string) string {
	f := strings.Fields(strings.TrimPrefix(line, dryRunPrefix))
	if len(f) < 2 {
		return ""
	}
	u, err := url.Parse(f[1])
	if err != nil {
		return ""
	}
	return u.Host
}

// writeHeadline is what a write does, in a person's words.
func writeHeadline(s writeSpec) string {
	pr := "pull request #" + s.ID
	switch s.Action {
	case "approve":
		return "Approve " + pr
	case "needs-work":
		return "Mark " + pr + " as needing work"
	case "unapprove":
		return "Withdraw your review of " + pr
	case "merge":
		return "Merge " + pr
	case "decline":
		return capitalised(s.word()) + " " + pr
	case "publish":
		return "Mark draft " + pr + " ready for review"
	case "edit":
		return "Edit " + pr
	case "comment":
		switch a := s.Anchor; {
		case s.ReplyTo != 0:
			return fmt.Sprintf("Reply to comment #%d on %s", s.ReplyTo, pr)
		case a != nil && a.Given && a.LineTo != a.Line:
			return fmt.Sprintf("Comment on %s lines %d-%d of %s", a.File, a.Line, a.LineTo, pr)
		case a != nil:
			return fmt.Sprintf("Comment on %s line %d of %s", a.File, a.Line, pr)
		}
		return "Comment on " + pr
	case "create":
		if s.PRCreate != nil {
			return "Create a pull request from " + s.PRCreate.Source
		}
		return "Create a pull request"
	case "create-issue":
		if p := s.IssuePlan; p != nil && p.Intent.Project != "" {
			return "Create an issue in " + p.Intent.Project
		}
		return "Create an issue"
	case "assign":
		return "Assign " + s.Key + " to yourself"
	}
	return s.Title
}

// writeWhere is where a write goes: the repository a pull-request write is
// in, and the host the gate's request goes to.
func writeWhere(s writeSpec, host string) string {
	var parts []string
	if !isIssueWrite(s) && s.Repo.String() != "" {
		parts = append(parts, "in "+s.Repo.String())
	}
	if host != "" {
		parts = append(parts, "on "+host)
	}
	return strings.Join(parts, " ")
}

// writeChange is what a write with no text of its own changes, in words --
// the action's effect, as its spec names it. A write that carries text says
// it in writeTexts instead, and one the gate or planner already describes
// (an assign's "ASSIGN ...?", a create's summary) needs neither.
func writeChange(s writeSpec) string {
	switch s.Action {
	case "approve":
		return "Your review becomes: approved."
	case "needs-work":
		return "Your review becomes: needs work."
	case "unapprove":
		return "Your review is withdrawn: neither approved nor needs work."
	case "merge":
		return "The pull request is merged."
	case "decline":
		return "The pull request is " + pastTense(s.word()) + "."
	case "publish":
		return "It stops being a draft."
	}
	return ""
}

// word is what a write is called on screen: the host's verb for it where
// the host has its own (Verb), else the keymap's name.
func (s writeSpec) word() string { return orWord(s.Verb, s.Action) }

// orWord is word, or fallback when word is empty.
func orWord(word, fallback string) string {
	if word == "" {
		return fallback
	}
	return word
}

// capitalised is s with its first letter upper-case.
func capitalised(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// pastTense is a write verb as what became of the pull request: the two the
// hosts use for SetState's "declined" are "decline" and "close", and both
// take a "d".
func pastTense(verb string) string {
	if strings.HasSuffix(verb, "e") {
		return verb + "d"
	}
	return verb + "ed"
}

// writeText is one piece of text a write sends, and what to call it.
type writeText struct{ label, text string }

// writeTexts is the text a write sends, as the person wrote it: what the
// spec -- or for a create, the plan the execute half sends -- carries, and
// nothing a server added.
func writeTexts(s writeSpec) []writeText {
	var out []writeText
	add := func(label, text string) {
		if strings.TrimSpace(text) != "" {
			out = append(out, writeText{label, text})
		}
	}
	switch s.Action {
	case "comment":
		label := "The comment:"
		if s.ReplyTo != 0 {
			label = "The reply:"
		}
		add(label, s.Body)
	case "edit":
		// Each is sent only when set (applyWrite), so each is shown only
		// when set: an empty one is "leave it alone".
		add("The new title:", s.Subject)
		add("The new description:", s.Body)
	case "merge":
		add("The merge message:", s.Body)
	case "create":
		if p := s.PRPlan; p != nil {
			add("The title:", p.Intent.Title)
			add("The description:", p.Intent.Description)
		}
	case "create-issue":
		if p := s.IssuePlan; p != nil {
			add("The summary:", p.Intent.Summary)
			add("The description:", p.Intent.Description)
		}
	}
	return out
}

// confirmLines is the confirmation's body: what will happen, then -- when r
// has asked for it -- the request the gate would send.
func (m *model) confirmLines(width int) []modalLine {
	spec := m.modal.spec
	p := ReadPreview(m.modal.preview)
	out := []modalLine{{"  " + writeHeadline(spec), "heading"}}
	if where := writeWhere(spec, p.Host); where != "" {
		out = append(out, modalLine{"  " + where, "dim"})
	}
	if len(p.Said) > 0 {
		out = append(out, modalLine{"", ""})
		for _, l := range p.Said {
			// Already indented as the gate or the planner printed it.
			for _, w := range wrapText(l, maxInt(1, width-2)) {
				out = append(out, modalLine{w, warnStyle(w)})
			}
		}
	}
	if change := writeChange(spec); change != "" {
		out = append(out, modalLine{"", ""}, modalLine{"  " + change, ""})
	}
	for _, t := range writeTexts(spec) {
		out = append(out, modalLine{"", ""}, modalLine{"  " + t.label, "dim"})
		for _, l := range wrapText(t.text, maxInt(1, width-6)) {
			out = append(out, modalLine{"    " + l, ""})
		}
	}
	if m.modal.showRequest {
		out = append(out, modalLine{"", ""}, modalLine{"  The request, as the gate would send it:", "dim"})
		for _, r := range p.Request {
			for _, l := range wrapText(r, maxInt(1, width-4)) {
				out = append(out, modalLine{"  " + l, ""})
			}
		}
		if len(p.Request) == 0 {
			out = append(out, modalLine{"  (the gate printed no request)", "dim"})
		}
	}
	return out
}

// warnStyle is the style a said line is drawn in: a warning stands out.
func warnStyle(line string) string {
	if strings.HasPrefix(strings.TrimSpace(line), "warning:") {
		return "warn"
	}
	return ""
}

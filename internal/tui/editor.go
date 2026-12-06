package tui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// All text entry goes through $EDITOR, git-commit style: one mechanism for a
// one-line reply and for a full pull-request description. Nothing typed exists
// only inside this program, which is what makes a lost session cost a draft
// rather than a review.
//
// The template quotes the parent comment for context, which puts server
// content in $TMPDIR for the life of the edit. That is a deliberate, narrow
// exception to this tool's in-memory-only rule, taken because a reply written
// without the parent visible is a worse review. It is bounded by a 0600 temp
// file and a remove afterwards, and closable with --no-quote-context.

// editorFooter closes a comment or edit template, under the scissors line.
//
// It describes the scissors rule, git's --cleanup=scissors: everything above
// the line is sent as written and everything from it down is dropped. These
// templates used git's other rule, dropping every line that starts with #,
// and that deleted a Markdown heading, a leading "#123" and a Jira numbered
// list from a pull request's description on an edit that never touched them.
const editorFooter = `# Everything above the scissors line is sent as written, lines starting with # included;
# everything from it down is dropped.
# An empty message aborts, and so does saving it unchanged; nothing is sent.
`

// quotedContextLines is how much of a parent comment is quoted back. Twenty
// lines is enough to know what is being replied to; a whole essay would bury
// the space the reply goes in.
const quotedContextLines = 20

// splitTitleBody is the git-commit shape: the first line is the title, the
// rest is the body.
func splitTitleBody(text string) (title, body string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", ""
	}
	parts := strings.SplitN(text, "\n", 2)
	title = strings.TrimSpace(parts[0])
	if len(parts) > 1 {
		body = strings.TrimSpace(parts[1])
	}
	return title, body
}

// commentTemplate is what $EDITOR opens on: an empty space to write in, then
// the scissors line, and under it what this comment will hang on, optionally
// the text being replied to, and the footer.
//
// Nothing is above the scissors, so an untouched template posts nothing --
// which is what makes "an empty message aborts" true rather than aspirational.
// The quoted text is under the scissors for the same reason, so it is never
// posted back, and --no-quote-context still leaves it out entirely.
func commentTemplate(what, context string) string {
	out := []string{"", "", scissors, "# " + what, "#"}
	if context != "" {
		lines := strings.Split(context, "\n")
		if len(lines) > quotedContextLines {
			lines = lines[:quotedContextLines]
		}
		for _, line := range lines {
			out = append(out, "# > "+line)
		}
		out = append(out, "#")
	}
	return strings.Join(out, "\n") + "\n" + editorFooter
}

// editTemplate is what $EDITOR opens on for an edit: the pull request's title
// and description as they stand, above the scissors, so what is saved is what
// is sent and a description nobody touched goes back as it came.
func editTemplate(title, description string) string {
	return title + "\n\n" + description + "\n\n" + scissors + "\n" +
		"# The first line is the title; the rest is the description.\n" + editorFooter
}

// sameText is whether two texts differ only in line endings and the
// whitespace around them, which is all an editor round trip changes in text
// nobody touched.
func sameText(a, b string) bool {
	norm := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	return norm(a) == norm(b)
}

// holdsScissors is whether text has a line the scissors rule would cut at.
// A description holding one cannot go through editTemplate: everything after
// it would be cut off and sent as deleted.
func holdsScissors(text string) bool {
	for _, l := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(l) == scissors {
			return true
		}
	}
	return false
}

// diffCommentHeader is the template's first line for an inline comment: what
// it will hang on.
//
// count is how many lines were MARKED, not end minus start: a REMOVED line is
// numbered on the source side, so the two disagree the moment a range swallows
// a deletion. It goes in the header rather than in the quoted body so it is
// visible even under --no-quote-context -- how much is about to be anchored is
// not the same kind of detail as what the code says.
func diffCommentHeader(prID string, start, end diffAnchor, count int) string {
	if end.Line == start.Line && end.LineType == start.LineType {
		return fmt.Sprintf("Comment on %s:%d (%s) in PR #%s",
			start.Path, start.Line, start.LineType, prID)
	}
	return fmt.Sprintf("Comment on %s:%d-%d (%s to %s), %d lines, in PR #%s",
		start.Path, start.Line, end.Line, start.LineType, end.LineType, count, prID)
}

// needsTextMsg is a write whose body has to come from $EDITOR before there is
// a request to confirm.
//
// A screen returns this rather than opening the editor itself: only the main
// loop may hand the terminal over, and --read-only is checked before any of
// it runs -- a build that opened the editor and then refused would have taken
// over the terminal for a write it was never going to make.
type needsTextMsg struct {
	template string
	// build is handed what is above the scissors line, trimmed.
	build func(text string) writeSpec
	// parse, when set, replaces build. It is a create template's: it reads
	// the RAW buffer, header and all, and it may refuse, which reopens the
	// editor rather than losing the text (spec D7). A nil spec with no error
	// is an abort.
	parse func(raw string) (*writeSpec, error)
	// draft names where this text is kept if its write does not go out, and
	// where a draft kept earlier is offered from (G-S1). Every screen asking
	// for prose names one.
	draft draftRef
	// fromDraft is set when the template was opened on a draft. Emptying it
	// then discards the draft, which is the one way to be rid of one that
	// is not wanted: quitting unchanged keeps it.
	fromDraft bool
	// maySent is set when that draft's write may already have gone out. It
	// rides on so the text, kept again unsent, keeps saying so: nothing since
	// has settled whether the first copy landed.
	maySent bool
	// olderDraft is the path of a draft of this edit that was NOT opened on,
	// because the server's text changed after it was kept (draftRef.base).
	// The status line says where it is once the editor is closed, which is
	// the first moment the screen can say anything.
	olderDraft string
}

// olderSaid is what the status line says about req's older draft, or "".
func (req needsTextMsg) olderSaid() string {
	if req.olderDraft == "" {
		return ""
	}
	return olderDraftStatus(req.olderDraft)
}

// needsText is what a screen returns to ask for prose. draft is the action
// and its target, which the text is kept under should its write not go out.
func needsText(draft draftRef, template string, build func(string) writeSpec) tea.Cmd {
	return func() tea.Msg { return needsTextMsg{template: template, build: build, draft: draft} }
}

// editedMsg is the editor coming back. spec is nil when nothing was written,
// which every failure path answers with: a non-zero exit, an editor that
// cannot be run, a buffer saved unchanged, and a buffer with nothing above
// the scissors line and nothing changed below it. Returning the template
// instead would post the instructions to a pull request the whole team can
// see. Text that went under the line is reopen, not nothing.
type editedMsg struct {
	spec *writeSpec
	err  error
	// reopen is the editor to open again, on the saved text with the
	// refusal written under the scissors.
	reopen *needsTextMsg
	// refused is a create whose header the template refused: the text and the
	// request, for the model to keep as a draft before it reopens the editor
	// on them (reopenText), as a planner refusal is kept. Only the model holds
	// the draft store.
	refused *refusedText
	// status is the status line while reopen is open, when it is not
	// refusedStatus: that one says to delete the refusal to send the text
	// again, which is no advice for text the scissors line cut. With nothing
	// to reopen it is the status for a cancel, when "nothing written" is not
	// the whole of it; with a spec, what is said in place of the screen's
	// description while the write is confirmed.
	status string
	// discard is a draft the person emptied in the editor, to be deleted.
	discard draftRef
}

// refusedText is text a template refused, the request it was typed for, and
// why: what reopenText takes.
type refusedText struct {
	req needsTextMsg
	raw string
	err error
}

// openEditor runs the $EDITOR round trip for one write.
//
// tea.ExecProcess releases the terminal and restores it afterwards, which is
// bubbletea's answer to what the curses version did by hand with def_prog_mode
// and endwin.
func (m *model) openEditor(req needsTextMsg) tea.Cmd {
	if m.opts.ReadOnly {
		// Third check, and the one that matters most: this is the path that
		// would take over the terminal. handleAction refuses before a
		// screen's onAction runs at all, so a keystroke never reaches here.
		m.status = "read-only: this build will not write"
		return nil
	}
	if m.opts.editorFn != nil {
		// A test's editor. It runs in process and returns what survived, so
		// the whole write path is exercisable without a terminal.
		text, err := m.opts.editorFn(req.template)
		return func() tea.Msg { return finishEdit(req, text, err) }
	}
	path, err := writeEditorFile(req.template)
	if err != nil {
		return func() tea.Msg { return editedMsg{err: err} }
	}
	editor := editorCommand()
	return tea.ExecProcess(editorCmd(editor, path), func(runErr error) tea.Msg {
		defer os.Remove(path)
		return editorFinished(req, path, editor, runErr)
	})
}

// editorFinished is what the model is told when the editor process ends.
//
// A non-zero exit from an editor that ran is an abort, not a failure to
// report: quitting the editor without saving is how a person says "never
// mind". An editor that never started is a different thing, and saying
// "cancelled" for it sent a person with EDITOR="code --wait" looking for a
// keystroke they never pressed (G-S8). Under sh, a command that is not there
// or cannot be run is exit 127 or 126 -- the shell's own codes, which git
// reads the same way -- and on Windows, where there is no shell between, it
// is an error from Start rather than an exit status at all.
func editorFinished(req needsTextMsg, path, editor string, runErr error) tea.Msg {
	if runErr != nil {
		var exit *exec.ExitError
		if !errors.As(runErr, &exit) {
			return editedMsg{err: &editorStartError{editor: editor, why: runErr.Error()}}
		}
		if runtime.GOOS != "windows" {
			switch exit.ExitCode() {
			case 127:
				return editedMsg{err: &editorStartError{editor: editor, why: "not found"}}
			case 126:
				return editedMsg{err: &editorStartError{editor: editor, why: "not executable"}}
			}
		}
		return editedMsg{}
	}
	raw, readErr := os.ReadFile(path)
	if readErr != nil {
		return editedMsg{err: readErr}
	}
	return finishEdit(req, string(raw), nil)
}

// editorStartError is an editor that could not be run at all, named as it
// was tried, with where the name came from.
type editorStartError struct{ editor, why string }

func (e *editorStartError) Error() string {
	return fmt.Sprintf("could not start the editor %q (%s) -- set $VISUAL or $EDITOR", e.editor, e.why)
}

// finishEdit turns what came back out of the editor into a spec, or into
// nothing.
func finishEdit(req needsTextMsg, raw string, err error) tea.Msg {
	if err != nil {
		return editedMsg{err: err}
	}
	if req.parse != nil {
		return finishCreate(req, raw)
	}
	// Unchanged cancels here too, for finishCreate's reason. An edit's
	// template is not empty above the scissors -- it is the pull request as it
	// stands -- so without this, quitting the editor opened the modal on an
	// edit that changes nothing.
	if unchanged(raw, req.template) {
		return cancelled(req)
	}
	text := strings.TrimSpace(aboveScissors(raw))
	if text == "" {
		if below := fromScissors(raw); below == "" || below == fromScissors(req.template) {
			// The message above the line was emptied and nothing below it
			// touched, or the buffer was deleted whole, scissors line and
			// all: an empty message aborts, as the footer says.
			return emptied(req)
		}
		// Something was written, and all of it went under the line -- after
		// the footer, say -- where the scissors rule cuts it. Read as empty,
		// that cancelled, and the temp file went with what was typed (M5).
		again := req
		again.template = withRefusal(raw, errNothingAbove, cancelHint)
		return editedMsg{reopen: &again, status: belowScissorsStatus}
	}
	spec := req.build(text)
	// The buffer rides on the spec, as a create's does, so a write that
	// fails after this -- in the preview or on the server -- can reopen the
	// editor on it, and keep it as a draft if the modal is closed.
	reedit := req
	spec.Draft, spec.Reedit = raw, &reedit
	return editedMsg{spec: &spec, status: req.olderSaid()}
}

// cancelled is an editor quit without a change. A draft it was opened on is
// kept: quitting is how a person says "not now", not "never".
func cancelled(req needsTextMsg) editedMsg {
	if req.fromDraft {
		return editedMsg{status: "nothing written -- cancelled; the draft is kept for next time"}
	}
	if said := req.olderSaid(); said != "" {
		return editedMsg{status: "nothing written -- cancelled; " + said}
	}
	return editedMsg{}
}

// emptied is a message emptied above the scissors line: an abort, and the end
// of a draft it was opened on, since emptying it is how a person discards one.
func emptied(req needsTextMsg) editedMsg {
	if req.fromDraft {
		return editedMsg{discard: req.draft}
	}
	return editedMsg{}
}

// errNothingAbove is the refusal written back when everything typed is under
// the scissors line.
var errNothingAbove = errors.New("nothing is above the scissors line, so nothing would be sent. " +
	"Write it above the line: everything from the line down is dropped")

// belowScissorsStatus is the status line while the editor is reopened on it.
const belowScissorsStatus = "nothing above the scissors line -- write it above the line, or quit unchanged to cancel"

// fromScissors is raw from its scissors line down, line endings and each
// line's trailing whitespace aside -- what an editor round trip changes in
// lines nobody touched. "" when there is no scissors line.
func fromScissors(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) == scissors {
			out := make([]string, 0, len(lines)-i)
			for _, l := range lines[i:] {
				out = append(out, strings.TrimRight(l, " \t"))
			}
			return strings.TrimRight(strings.Join(out, "\n"), "\n")
		}
	}
	return ""
}

// unchanged is whether a buffer came back as the template it was opened on,
// line endings and trailing newlines aside.
//
// That is what quitting without saving looks like from here -- vim's :q exits
// 0 and leaves the file as it was -- so every template reads it as a cancel.
func unchanged(raw, template string) bool {
	norm := func(s string) string { return strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n") }
	return norm(raw) == norm(template)
}

// finishCreate is finishEdit for a create template.
//
// An unchanged buffer cancels. Besides being what quitting looks like, after
// a refusal treating it as a submission would send the same text to be
// refused again for ever.
func finishCreate(req needsTextMsg, raw string) tea.Msg {
	if unchanged(raw, req.template) {
		return cancelled(req)
	}
	spec, err := req.parse(raw)
	if err != nil {
		// Reopened with no draft kept, the editor was the only place the
		// text was, and quitting it unchanged was the end of it (I1's
		// sibling).
		return editedMsg{refused: &refusedText{req: req, raw: raw, err: err}}
	}
	if spec == nil {
		return emptied(req)
	}
	reedit := req
	spec.Draft, spec.Reedit = raw, &reedit
	return editedMsg{spec: spec}
}

// writeEditorFile puts the template somewhere $EDITOR can open it, readable by
// nobody else: it holds server content for the life of the edit.
func writeEditorFile(template string) (string, error) {
	f, err := os.CreateTemp("", "antler-tui-*.md")
	if err != nil {
		return "", err
	}
	defer f.Close()
	if err := f.Chmod(0o600); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	if _, err := f.WriteString(template); err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// editorCommand is $VISUAL, then $EDITOR, then vi: git's order, without the
// two settings of its own (GIT_EDITOR, core.editor) it asks first. The
// comment here used to say that while the code read $EDITOR first.
func editorCommand() string {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return "vi"
}

// editorCmd is how the editor is run on this system. See editorCmdFor.
func editorCmd(editor, path string) *exec.Cmd {
	return editorCmdFor(runtime.GOOS, editor, path)
}

// editorCmdFor runs the editor as git runs one: the value is a shell command,
// not a program name, so `code --wait`, `subl -w` and `emacsclient -t` work,
// and so does a quoted path with a space in it. The file goes in as "$@",
// which the shell hands over as one word whatever it holds.
//
// Windows has no sh to hand it to, so there the value is split on
// whitespace: `code --wait` works, and a program whose own path holds a
// space cannot be named (docs/antler-tui.md says so). goos is a parameter so
// that branch can be graded on any system.
func editorCmdFor(goos, editor, path string) *exec.Cmd {
	if goos == "windows" {
		fields := strings.Fields(editor)
		if len(fields) == 0 {
			fields = []string{"vi"}
		}
		return exec.Command(fields[0], append(fields[1:], path)...)
	}
	return exec.Command("sh", "-c", editor+` "$@"`, editor, path)
}

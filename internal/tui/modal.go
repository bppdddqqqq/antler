package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// modalState is where a write has got to. The order is the contract: build the
// request, show the dry-run, wait for explicit confirmation, then execute. No
// screen's key handler reaches the executing step.
type modalState int

const (
	modalPreviewing modalState = iota // asking the adapter what it would send
	modalConfirm                      // the dry-run is on screen; waiting for a yes
	modalRunning                      // sending
	modalDone
	modalFailed
)

type modal struct {
	// gen identifies this modal. Every message carries the gen it was started
	// for, so a result from a write the user abandoned lands nowhere instead
	// of in the next modal -- which would show one write's outcome as
	// another's.
	gen     int
	spec    writeSpec
	state   modalState
	preview string
	// typed is what the user has entered for a write that needs a spelled-out
	// "yes".
	typed  string
	result string
	// notes are the writer's, under the result (writeDoneMsg.notes).
	notes []string
	err   error
	// scroll is the first body row shown, when the body is taller than the
	// room the frame can spare it.
	scroll int
	// showRequest is r at the confirmation: the gate's own request lines
	// under the words saying what will happen (G-S4).
	showRequest bool
	// wrongWord is a typed confirmation answered with something other than
	// "yes": the word is cleared, and the prompt says what to type instead.
	wrongWord bool
}

// previewMsg is the dry-run transcript coming back.
type previewMsg struct {
	gen  int
	text string
	err  error
	// spec is the write as planned -- set on every successful preview, and
	// carrying a create's plan -- which the modal adopts so the execute half
	// sends what was previewed.
	spec *writeSpec
}

// writeDoneMsg is the write itself coming back.
type writeDoneMsg struct {
	gen int
	err error
	// created is the pull request a create made, so the model can open it.
	// Nil for every other write.
	created *forge.PullRequest
	// createdIssue is the key an issue create answered, so the model can
	// open it: "" for every other write, and for a create whose reply named
	// none -- there is then nothing to open, and the modal says done.
	createdIssue string
	// notes is what the writer noted about how it carried the write out
	// (takeNotes): said under the outcome, which is the one place a person
	// learns a verdict went out under a guessed user slug.
	notes []string
}

// beginWrite opens the modal for a spec and asks for the dry-run.
//
// It checks ReadOnly again even though handleAction already did. That is
// deliberate defence in depth, and the same shape the Python TUI's begin_write
// has: handleAction's guard is what a keystroke hits, this is what a caller
// reaching here directly hits.
func (m *model) beginWrite(spec writeSpec) tea.Cmd {
	if m.opts.ReadOnly {
		m.status = fmt.Sprintf(readOnlyHint, spec.Action)
		return nil
	}
	// Whose writer previews this: the organisation the spec was stamped
	// with, resolved here rather than in the closure so a spec naming one
	// this TUI holds nothing for is refused before a modal opens, never
	// previewed through the acting writer (ruling 9).
	opts, ok := m.opts.forOrg(spec.Org)
	if !ok {
		m.status = fmt.Sprintf(noOrgWrite, shownOrg(spec.Org), shownOrg(spec.Org))
		return nil
	}
	m.gen++
	m.modal = &modal{gen: m.gen, spec: spec, state: modalPreviewing}
	gen := m.gen
	// opts is captured by value, never *model: the closure runs off the main
	// loop, where a *model would point at whichever copy of the model built
	// it. Options never changes, so a copy of it is the live one.
	return func() tea.Msg {
		planned, summary, err := planWrite(context.Background(), opts, spec)
		if err != nil {
			return previewMsg{gen: gen, err: err}
		}
		text, err := preview(opts, planned)
		return previewMsg{gen: gen, text: summary + text, err: err, spec: &planned}
	}
}

// updateModal handles a message while a modal is open. handled is false when
// the message was not the modal's to deal with.
func (m *model) updateModal(msg tea.Msg) (tea.Cmd, bool) {
	if m.modal == nil {
		return nil, false
	}
	switch msg := msg.(type) {
	case previewMsg:
		// A result for a modal the user has already dismissed is dropped
		// rather than shown. Without this an abandoned write's dry-run lands
		// in whatever modal is open now, describing a request nobody asked
		// about.
		if msg.gen != m.modal.gen {
			return nil, true
		}
		if msg.err != nil {
			// A create that planning refused goes back to the editor, with
			// the reason under the scissors, rather than to a failed modal
			// that would throw away a description someone wrote. Any other
			// write with text fails in the modal, which offers the editor
			// (e) and keeps the text as a draft if it is closed instead.
			if r := m.modal.spec.Reedit; r != nil && r.parse != nil {
				req := m.reopenKept(m.modal.spec, msg.err)
				m.modal = nil
				m.status = refusedStatus
				return m.openEditor(req), true
			}
			m.modal.state, m.modal.err = modalFailed, msg.err
			m.noteErr(msg.err)
			return nil, true
		}
		if msg.spec != nil {
			m.modal.spec = *msg.spec
		}
		m.modal.state, m.modal.preview = modalConfirm, msg.text
		return nil, true

	case writeDoneMsg:
		// Another write's outcome: one whose modal was closed while it was
		// sending. It is not this modal's to show, and not to be dropped.
		if msg.gen != m.modal.gen {
			return m.lateOutcome(msg), true
		}
		if msg.err != nil {
			err := withNotes(msg.err, msg.notes)
			m.modal.state, m.modal.err = modalFailed, err
			m.noteErr(err)
			return nil, true
		}
		m.modal.state = modalDone
		m.modal.result = m.modal.spec.word() + " done"
		m.modal.notes = msg.notes
		// The text went out, so its draft -- the one offered when this was
		// opened, or one kept by an earlier attempt -- is done with.
		if r := m.modal.spec.Reedit; r != nil {
			dropDraft(m.opts.Drafts, r.draft)
		}
		// A write forgets what it made stale, so the change shows without the
		// user pressing r.
		m.invalidate(m.modal.spec)
		// What was created is the write's own organisation's, so the screen
		// opened on it is too. forOrg answered for spec.Org when the write
		// began, and Options never changes, so it answers again here.
		spec := m.modal.spec
		o, ok := m.opts.forOrg(spec.Org)
		if !ok && (msg.created != nil || msg.createdIssue != "") {
			// Unreachable while Options never changes -- confirmed refused
			// such a spec before sending -- but never answered for the root:
			// a screen opened on what was made would name the acting
			// organisation's entity of the same id. Only a create opens a
			// screen, so any other write lands as it always did.
			m.modal = nil
			m.status = fmt.Sprintf(noOrgWrite, shownOrg(spec.Org), shownOrg(spec.Org))
			return m.reload(), true
		}
		// A create made something new: go to it, the way antler pr create
		// ends by printing it, rather than leave the person on a branch
		// list with a modal saying "create done".
		if msg.created != nil {
			repo := spec.Repo
			m.modal = nil
			said := strings.TrimSpace(fmt.Sprintf("created PR #%d  %s", msg.created.ID, msg.created.URL))
			s := prScreen(m.cache, o, repo, fmt.Sprintf("%d", msg.created.ID))
			// The screen's hint as well as the status, as C's branch list
			// does: push reloads, and a reload re-describes the screen,
			// so a status set alone is gone before the frame that would
			// show it.
			s.hint = said
			m.status = said
			return m.push(s), true
		}
		if msg.createdIssue != "" {
			m.modal = nil
			said := "created " + msg.createdIssue
			s := issueScreen(m.cache, o, msg.createdIssue)
			// The hint as well as the status, for the reason the pull
			// request's branch above gives.
			s.hint = said
			m.status = said
			return m.push(s), true
		}
		return m.reload(), true

	case tea.KeyMsg:
		return m.modalKey(msg), true
	}
	return nil, true
}

func (m *model) modalKey(msg tea.KeyMsg) tea.Cmd {
	// Ctrl+C is the terminal's interrupt, and with a modal open it means
	// "out of this", which is Esc's answer in every state: a cancel before
	// anything is sent, the modal closed (never the request recalled) once
	// it is on the wire, and a close that keeps a failed write's draft. It
	// used to be swallowed, so the one key a person presses when stuck did
	// nothing; quitting from under a confirmation would be the wrong answer
	// too, for a write the person is being asked about.
	if msg.Type == tea.KeyCtrlC {
		msg = tea.KeyMsg{Type: tea.KeyEsc}
	}
	switch m.modal.state {
	case modalPreviewing:
		// Nothing has gone out, so this is a cancel, and any text is kept.
		if msg.Type == tea.KeyEsc {
			spec := m.modal.spec
			m.modal = nil
			m.status = "cancelled; nothing was sent" + m.keepDraft(spec, false)
		}
		return nil

	case modalRunning:
		// Esc closes the modal. It does not recall the request: a bubbletea
		// Cmd cannot be cancelled, and a write already sent has been sent.
		// What it stops is this modal claiming the result -- the status line
		// claims it instead, when it lands (lateOutcome).
		if msg.Type == tea.KeyEsc {
			if m.detached == nil {
				m.detached = map[int]writeSpec{}
			}
			m.detached[m.modal.gen] = m.modal.spec
			m.status = m.modal.spec.Title + " is still sending; how it went will be said here"
			m.modal = nil
		}
		return nil

	case modalDone:
		if m.modalScroll(msg, false) {
			return nil
		}
		// The success invalidated what it changed and asked for the screen
		// again, and that answer landed while this modal swallowed every
		// message. Asked once more now, or the list the write changed reads
		// "loading..." until something else reloads it.
		m.modal = nil
		return m.reload()

	case modalFailed:
		if m.modalScroll(msg, false) {
			return nil
		}
		switch msg.String() {
		case "y":
			// The whole error, every line of it, and the modal stays: what
			// is copied is what a person would otherwise retype (G-S3).
			return m.copy(m.modal.err.Error(), "copied the error")
		case "!":
			// The error view, which has the whole pane to give it. Closing
			// the modal on the way keeps any text as a draft, as any other
			// close does.
			spec, err := m.modal.spec, m.modal.err
			m.modal = nil
			kept := m.keepDraft(spec, mayHaveLanded(err))
			cmd := m.showError(err)
			// After the push, which describes the new screen: where the
			// text went outranks how to leave a screen that says it itself.
			if kept != "" {
				m.status = spec.Title + " failed" + kept
			}
			return cmd
		}
		// The text is still the person's: e takes it back to the editor
		// with the reason under the scissors, create_template's mechanism,
		// so deleting the "# error:" lines sends it again.
		if msg.String() == "e" && m.modal.spec.Reedit != nil {
			spec, err := m.modal.spec, m.modal.err
			m.modal = nil
			if spec.Action == "edit" {
				return m.reeditChecked(spec, err)
			}
			req := m.reopenKept(spec, err)
			m.status = refusedStatus
			return m.openEditor(req)
		}
		spec, err := m.modal.spec, m.modal.err
		m.modal = nil
		// "failed", not "nothing was sent": a send that timed out may have
		// landed, and this line cannot vouch for either.
		if kept := m.keepDraft(spec, mayHaveLanded(err)); kept != "" {
			m.status = spec.Title + " failed" + kept
		}
		return nil

	case modalConfirm:
		if msg.Type == tea.KeyEsc {
			spec := m.modal.spec
			m.modal = nil
			m.status = "cancelled; nothing was sent" + m.keepDraft(spec, false)
			return nil
		}
		if m.modalScroll(msg, needsTypedYes(m.modal.spec.Action)) {
			return nil
		}
		// r shows the request under the words, and hides it again. In a
		// typed "yes" too: the word has no r in it, so nothing meant for it
		// is lost to the toggle.
		if msg.String() == "r" {
			m.modal.showRequest = !m.modal.showRequest
			return nil
		}
		if needsTypedYes(m.modal.spec.Action) {
			switch msg.Type {
			case tea.KeyBackspace:
				if n := len(m.modal.typed); n > 0 {
					m.modal.typed = m.modal.typed[:n-1]
				}
				return nil
			case tea.KeyEnter:
				if strings.ToLower(m.modal.typed) == "yes" {
					return m.confirmed()
				}
				// A wrong word clears and says what to type. Kept, it sat
				// there with nothing said, and Enter read as a key that was
				// broken; cleared, the next word does not start "yse".
				m.modal.typed, m.modal.wrongWord = "", true
				return nil
			case tea.KeyRunes:
				m.modal.typed += string(msg.Runes)
				return nil
			}
			return nil
		}
		// Only a lowercase y confirms, and Y is ignored here on purpose (#152).
		// Y is the copy-the-URL key everywhere else, so accepting it would
		// turn a copy keystroke into a send: v then Y would approve a pull
		// request. A key the modal swallows is the safe failure; the prompt
		// is on screen and says which key sends.
		if msg.String() == "y" {
			return m.confirmed()
		}
		return nil
	}
	return nil
}

// lateOutcome is a write's outcome landing after its modal was closed while
// it was sending (G-S2). The modal used to be all that listened for it, so a
// 500 vanished and a success skipped the invalidation: the screen showed the
// old state and invited the same approve again. Now a failure is said on the
// status line, and its text kept as a draft as a closed failed modal keeps
// it; a success forgets what it made stale and asks for the screen again,
// exactly as one landing in the modal does. An outcome for no write this
// model is waiting on -- one already reported -- is dropped.
func (m *model) lateOutcome(msg writeDoneMsg) tea.Cmd {
	spec, ok := m.detached[msg.gen]
	if !ok {
		return nil
	}
	delete(m.detached, msg.gen)
	if msg.err != nil {
		err := withNotes(msg.err, msg.notes)
		m.noteErr(err)
		m.outcome = fmt.Sprintf("%s failed: %s"+bangToSee, spec.Title, shortReason(err)) +
			m.keepDraft(spec, mayHaveLanded(err))
		m.outcomeErr = err
		m.status = m.outcome
		return nil
	}
	if r := spec.Reedit; r != nil {
		dropDraft(m.opts.Drafts, r.draft)
	}
	m.invalidate(spec)
	switch {
	case msg.created != nil:
		// Not opened: the person has moved on, and a screen pushed under
		// them would be a jump nobody asked for. It is said instead.
		m.outcome = strings.TrimSpace(fmt.Sprintf("created PR #%d  %s", msg.created.ID, msg.created.URL))
	case msg.createdIssue != "":
		m.outcome = "created " + msg.createdIssue
	default:
		m.outcome = spec.Title + " sent"
	}
	if len(msg.notes) > 0 {
		// The note leads the rest of the line, and the whole of it is
		// behind `!`, as a failure's is: the status row has one line.
		m.outcome += "; warning: " + msg.notes[0]
		m.outcomeErr = errors.New("warning: " + strings.Join(msg.notes, "\nwarning: "))
		m.noteErr(m.outcomeErr)
	}
	m.status = m.outcome
	return m.reload()
}

// keepDetachedDrafts keeps the text of every write still in flight with no
// modal, for a program about to quit: nothing will be left to say how it
// ended, and a failure would otherwise take the text with it. Each is marked
// as one that may have gone out, which it may well have.
func (m *model) keepDetachedDrafts() {
	for _, spec := range m.detached {
		m.keepDraft(spec, true)
	}
}

// shortReason is an error's first line, for a status line with one row to
// give it: the rest is a key away (!).
func shortReason(err error) string {
	for _, l := range strings.Split(err.Error(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return "no reason given"
}

// keepDraft keeps the text a write carries as a draft, for a modal closed
// before that write went out, and answers what to add to the status line --
// where it went, or why it was not kept. A write with no typed text answers
// "": there is nothing to lose. maySent marks a write that may have reached
// the server anyway, which the draft says when it is offered (M3).
func (m *model) keepDraft(spec writeSpec, maySent bool) string {
	_, said := m.storeDraft(spec, maySent)
	return said
}

// storeDraft is keepDraft, answering as well whether a draft was written.
func (m *model) storeDraft(spec writeSpec, maySent bool) (kept bool, said string) {
	if spec.Reedit == nil {
		return false, ""
	}
	return m.storeText(*spec.Reedit, spec.Draft, maySent)
}

// storeText keeps raw, the editor's buffer for req, as req's draft.
func (m *model) storeText(req needsTextMsg, raw string, maySent bool) (kept bool, said string) {
	text := draftText(raw)
	if text == "" {
		return false, ""
	}
	if m.opts.Drafts.Dir == "" || req.draft.zero() {
		return false, " -- the text is not kept (no state directory)"
	}
	path, err := saveDraft(m.opts.Drafts, req.draft, text, maySent || req.maySent)
	if err != nil {
		return false, " -- the text could not be kept: " + err.Error()
	}
	return true, " -- draft saved (" + draftsName(path) + ")"
}

// reopenKept is the editor request that takes a failed write's text back to
// the editor, with the reason under the scissors -- and with the text kept as
// a draft FIRST (I1). The modal is closed by then, so the editor is the only
// place the text is, and every way out of it but a send has to leave it
// somewhere: quitting unchanged, which is what vim's :q looks like, read as
// a cancel, and an editor that would not start ended the same way. Opened as
// a draft, it behaves as one: quitting keeps it, emptying it discards it, and
// the write going out drops it.
func (m *model) reopenKept(spec writeSpec, err error) needsTextMsg {
	return m.reopenText(*spec.Reedit, spec.Draft, err)
}

// reopenText is reopenKept for raw, the buffer of req, refused with err: a
// write's, or a create whose header the template itself refused.
func (m *model) reopenText(req needsTextMsg, raw string, err error) needsTextMsg {
	kept, _ := m.storeText(req, raw, mayHaveLanded(err))
	return reopened(req, raw, err, kept)
}

// reopened is req opened again on raw with err under the scissors -- as the
// draft it is when one was kept, so that quitting keeps it, emptying it
// discards it and a send drops it.
func reopened(req needsTextMsg, raw string, err error, kept bool) needsTextMsg {
	req.template = withError(raw, err)
	if kept {
		req.fromDraft = true
		req.maySent = req.maySent || mayHaveLanded(err)
	}
	return req
}

// reeditMsg is the pull request read again for `e` on a failed edit.
type reeditMsg struct {
	spec writeSpec
	// err is the failure the modal showed.
	err error
	// kept and said are whether the text was kept as a draft first, and what
	// the status line says about it.
	kept bool
	said string
	pr   *forge.PullRequest
	// read is the read's own failure.
	read error
}

// reeditChecked is `e` on a failed edit. An edit's text replaces the
// server's, so it reopens only while the pull request's title and description
// are still what it was edited from: the check C1 makes of a draft a fresh
// `e` offers, held here too. Reopened whatever the server said by then, a
// teammate's rewrite that landed while the send failed -- a 409 is that very
// race -- was undone by sending the text again. The text is kept first (I1),
// the pull request read again, and reedit decides on the answer.
func (m *model) reeditChecked(spec writeSpec, err error) tea.Cmd {
	kept, said := m.storeDraft(spec, mayHaveLanded(err))
	opts, ok := m.opts.forOrg(spec.Org)
	if !ok || opts.Code == nil {
		if !kept {
			return m.reopenUnchecked(spec, err, "could not read #"+spec.ID+" again to check its description",
				"#"+spec.ID+" could not be read again")
		}
		m.status = "could not read #" + spec.ID + " again to check its description" + said
		return nil
	}
	m.status = "reading #" + spec.ID + " again before reopening the edit" + said
	repo, id := spec.Repo, spec.ID
	return func() tea.Msg {
		pr, _, readErr := opts.Code.PR(context.Background(), repo, id, false)
		return reeditMsg{spec: spec, err: err, kept: kept, said: said, pr: pr, read: readErr}
	}
}

// reedit is reeditChecked's answer. The same text as the edit's base: the
// person's text reopens with the failure under the scissors, as any write's
// does. Moved: the edit opens afresh on the server's text, by the path a
// fresh `e` takes, so the kept text is named as an older draft and is never
// what is sent over the change -- or, where no draft holds it, is quoted
// under the scissors. Unread: nothing opens while a draft holds the text,
// since nothing says it is still the edit's base; with none, it reopens with
// that said (reopenUnchecked).
func (m *model) reedit(msg reeditMsg) tea.Cmd {
	spec := msg.spec
	if msg.read != nil || msg.pr == nil {
		if !msg.kept {
			why := "#" + spec.ID + " could not be read again"
			if msg.read != nil {
				why += " (" + msg.read.Error() + ")"
			}
			return m.reopenUnchecked(spec, msg.err, "could not read #"+spec.ID+" again to check its description", why)
		}
		m.status = "could not read #" + spec.ID + " again to check its description, so the edit is not reopened" + msg.said
		return nil
	}
	m.cache.put(prKey(spec.Org, spec.Repo, spec.ID), msg.pr)
	if editBase(msg.pr.Title, msg.pr.Description) == spec.Reedit.draft.base {
		m.status = refusedStatus
		return m.openEditor(reopened(*spec.Reedit, spec.Draft, msg.err, msg.kept))
	}
	opts, _ := m.opts.forOrg(spec.Org)
	req, refusal := editRequest(opts, spec.Repo, spec.ID, msg.pr)
	if refusal != "" {
		if !msg.kept {
			return m.reopenUnchecked(spec, msg.err, refusal, "#"+spec.ID+"'s description changed since the edit, and "+refusal)
		}
		m.status = refusal + msg.said
		return nil
	}
	if !msg.kept {
		req.template = withUnkeptText(req.template, spec.Draft)
	}
	return func() tea.Msg { return req }
}

// reopenUnchecked is reedit's way out when no draft holds the text and the
// pull request's text cannot be checked against the edit's base (M-1): the
// editor is the only place the text is left, so it reopens there rather than
// be dropped -- with the failure, and why the base is unchecked, under the
// scissors, since sending it replaces whatever the server holds now. status
// leads the status line; why is said under the scissors.
func (m *model) reopenUnchecked(spec writeSpec, err error, status, why string) tea.Cmd {
	m.status = status + " -- the edit is reopened on your text, since no draft holds it"
	why += ", so whether its title and description changed since the edit is not known: sending replaces them"
	return m.openEditor(reopened(*spec.Reedit, spec.Draft, fmt.Errorf("%w\n%s", err, why), false))
}

// confirmed is the confirm->running transition, and the ONLY place a write is
// executed from.
//
// That is rail 5. Its value is that "can this tool write without the user
// confirming in the modal?" is answerable by reading one call site rather than
// auditing every path that touches a writeSpec, and
// TestTheExecuteHalfIsReachableFromExactlyOnePlace asserts it by parsing this
// package rather than by review -- the same shape of enforcement
// TestNoCompanySpecificValueInGoSource already uses.
func (m *model) confirmed() tea.Cmd {
	m.modal.state = modalRunning
	gen, spec := m.modal.gen, m.modal.spec
	// The organisation is chosen BEFORE the one execute-half call below, by
	// which Options value is passed to it: the preview and the send go to
	// the same organisation's writer, and rail 5 still has one call site.
	opts, ok := m.opts.forOrg(spec.Org)
	if !ok {
		return func() tea.Msg {
			return writeDoneMsg{gen: gen, err: fmt.Errorf(noOrgWrite, shownOrg(spec.Org), shownOrg(spec.Org))}
		}
	}
	return func() tea.Msg {
		if isIssueWrite(spec) {
			w, _, err := issueWriterFor(opts, false)
			if err != nil {
				return writeDoneMsg{gen: gen, err: err}
			}
			key, err := applyIssueWrite(context.Background(), w, spec)
			done := writeDoneMsg{gen: gen, err: err}
			if spec.Action == "create-issue" && err == nil {
				done.createdIssue = key
			}
			return done
		}
		w, _, err := writerFor(opts, false)
		if err != nil {
			return writeDoneMsg{gen: gen, err: err}
		}
		res, err := applyWrite(context.Background(), w, spec)
		done := writeDoneMsg{gen: gen, err: err, notes: takeNotes(w)}
		if pr, ok := res.(*forge.PullRequest); ok && pr != nil && spec.Action == "create" && err == nil {
			done.created = pr
		}
		return done
	}
}

// modalLine is one row of the modal before it is drawn: what it says, and
// the style slot it is drawn in.
type modalLine struct{ text, style string }

// modalRows renders the modal over the rest of the screen, one row per line
// and each already exactly the terminal's width -- the frame is assembled from
// rows, so a renderer that returned a blob would be the one place its shape
// was not checked.
//
// It is a title, a body that wraps and scrolls, and a footer that does
// neither, so the keys it names are on screen however long the body is. The
// body is cut to what the frame can spare (modalBodyRoom), never more: a
// modal as tall as its text pushed the status bar off the bottom. A cut says
// so with "…" on the last line shown, and the footer says how to scroll.
func (m *model) modalRows(width int) []string {
	title := m.modal.spec.Title
	if title == "" {
		title = m.modal.spec.Action
	}
	out := []string{m.style("heading").Render(padTo("-- "+title+" "+strings.Repeat("-", width), width))}
	body, footer, room := m.modalLayout(width)
	top, end := modalWindow(m.modal.scroll, len(body), room)
	for i := top; i < end; i++ {
		text := body[i].text
		if i == end-1 && end < len(body) {
			text = ellipsize(text, width)
		}
		out = append(out, m.style(body[i].style).Render(padTo(text, width)))
	}
	for _, l := range footer {
		out = append(out, m.style(l.style).Render(padTo(l.text, width)))
	}
	return out
}

// modalLayout is the modal's body, its footer and how many body rows are
// shown -- one answer for drawing and for scrolling, so a key never scrolls
// a window other than the one on screen. A body that does not fit gets a
// footer row of its own saying how to scroll it, rather than a few words
// squeezed onto another that a narrow terminal would cut first.
func (m *model) modalLayout(width int) (body, footer []modalLine, room int) {
	body, footer = m.modalBody(width), m.modalFooter()
	room = m.modalBodyRoom(len(footer))
	if len(body) > room {
		footer = append([]modalLine{{"  ↑/↓ scroll -- there is more", "dim"}}, footer...)
		room = m.modalBodyRoom(len(footer))
	}
	return body, footer, room
}

// modalBody is the modal's scrolling part, wrapped to width.
func (m *model) modalBody(width int) []modalLine {
	switch m.modal.state {
	case modalPreviewing:
		return []modalLine{{"  asking antler what it would send...", "dim"}}
	case modalConfirm:
		return m.confirmLines(width)
	case modalRunning:
		return []modalLine{{"  sending...", "dim"}}
	case modalDone:
		out := []modalLine{{"  " + m.modal.result, ""}}
		for _, n := range m.modal.notes {
			out = append(out, wrappedLines("warning: "+n, width, "warn")...)
		}
		return out
	case modalFailed:
		return wrappedLines(m.modal.err.Error(), width, "error")
	}
	return nil
}

// modalFooter is what stays under the body, whatever is scrolled: how to
// answer the modal.
func (m *model) modalFooter() []modalLine {
	switch m.modal.state {
	case modalConfirm:
		// "Preview — nothing sent yet." is the gate's "[dry-run] nothing was
		// sent." in the modal's words: a person here passed no --dry-run, and
		// the line sat right above "y to confirm" reading like a failure.
		toggle := "r: show the request"
		if m.modal.showRequest {
			toggle = "r: hide the request"
		}
		prompt := modalLine{"  press y to send · Esc cancels", ""}
		if needsTypedYes(m.modal.spec.Action) {
			// The prompt names both keys: it used to say "type 'yes' to
			// continue", and neither how to send it nor how to back out.
			prompt.text = "  " + typedYesPrompt + ": " + m.modal.typed
			if m.modal.wrongWord {
				prompt = modalLine{"  " + wrongWordPrompt + ": " + m.modal.typed, "warn"}
			}
		}
		return []modalLine{{"  Preview — nothing sent yet.  ·  " + toggle, "dim"}, prompt}
	case modalDone:
		return []modalLine{{"  any key to close", "dim"}}
	case modalFailed:
		keys := "  y: copy it  ·  any other key closes"
		if m.modal.spec.Reedit != nil {
			keys = "  e: reopen in editor  ·  y: copy it  ·  any other key closes and keeps a draft"
		}
		return []modalLine{{keys, "dim"}}
	}
	return nil
}

// The typed confirmation's prompt, and what it says after a wrong word.
const (
	typedYesPrompt  = "type yes and press Enter to send · Esc cancels"
	wrongWordPrompt = "type yes to send — Esc cancels"
)

// wrappedLines is text wrapped to a modal's width, two cells in from either
// edge, its own line breaks kept: the shape an error or a body is read in.
func wrappedLines(text string, width int, style string) []modalLine {
	var out []modalLine
	for _, l := range wrapText(text, maxInt(1, width-4)) {
		out = append(out, modalLine{"  " + l, style})
	}
	if len(out) == 0 {
		out = []modalLine{{"  (nothing said)", style}}
	}
	return out
}

// ellipsize is a line marked as cut: "…" after it, or in place of its last
// cell when it fills the row.
func ellipsize(text string, width int) string {
	text = strings.TrimRight(oneLine(text), " ")
	if render.Width(text)+2 <= width {
		return text + " …"
	}
	return render.Fit(text+"  ", width)
}

// modalBodyRoom is how many body rows the modal may draw: the frame, less the
// status bar, the tab row, the header, what the screen under it needs to stay
// recognisable, the banner and the prompt, the modal's title and its footer.
// That need is the panes' edges and two rows of list -- or, on the Overview,
// a row for each row of its grid, which is every widget's title edge and
// count. At least one body row is always drawn, however small the terminal.
func (m *model) modalBodyRoom(footer int) int {
	keep := m.frameRows() + 2
	used := 1 + m.tabRows() + m.headerRows() + 1 + footer
	if m.onOverview() {
		used++ // its own header row, which headerRows does not count
		// overviewLayout's own rule: two to a row from its minimum width.
		keep = len(overviewKinds(m.opts))
		if m.frameWidth() >= overviewGridMinWidth {
			keep = (keep + 1) / 2
		}
	}
	used += keep
	if m.err != nil {
		used++
	}
	if m.prompt != nil {
		used++
	}
	return maxInt(1, m.frameHeight()-used)
}

// modalWindow is the body rows [top, end) shown for a scroll position: the
// position clamped, so the last row shown is the body's last at most.
func modalWindow(scroll, lines, room int) (top, end int) {
	top = clampInt(scroll, 0, maxInt(0, lines-room))
	return top, min(lines, top+room)
}

// modalScroll moves the body a key's worth, and reports whether the key was
// a scroll key. j and k are only when nothing is being typed: in a typed
// "yes" they are letters.
func (m *model) modalScroll(msg tea.KeyMsg, typing bool) bool {
	body, _, room := m.modalLayout(m.frameWidth())
	lines := len(body)
	step := 0
	switch {
	case msg.Type == tea.KeyDown || !typing && msg.String() == "j":
		step = 1
	case msg.Type == tea.KeyUp || !typing && msg.String() == "k":
		step = -1
	case msg.Type == tea.KeyPgDown || msg.Type == tea.KeyCtrlD:
		step = maxInt(1, room-1)
	case msg.Type == tea.KeyPgUp || msg.Type == tea.KeyCtrlU:
		step = -maxInt(1, room-1)
	default:
		return false
	}
	top, _ := modalWindow(m.modal.scroll+step, lines, room)
	m.modal.scroll = top
	return true
}

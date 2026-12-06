package tui

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// Parked from phase 2: a Bitbucket verdict whose user slug was not found is
// addressed by the login instead, and the adapter says so -- as a note it
// hands out through forge.WriteNoter, which the command line prints on
// stderr. Under the TUI there is no stderr to print it on, so a verdict sent
// under a guessed slug looked like any other.

const slugNote = `no user slug for "psample" on the pull request, and the user directory lists nobody ` +
	`by that login; addressing the review by the login, which the server accepts wherever the two are the same`

// notingWriter is a code writer that, like bitbucketv1's, notes the fallback
// it took for a review -- on the preview and on the send alike, since each
// half builds its own adapter.
type notingWriter struct {
	*fakeWriter
	notes []string
}

func (w *notingWriter) Review(ctx context.Context, repo forge.RepoRef, id, status string) (*forge.Reviewer, error) {
	w.notes = append(w.notes, slugNote)
	return w.fakeWriter.Review(ctx, repo, id, status)
}

func (w *notingWriter) TakeWriteNotes() []string {
	out := w.notes
	w.notes = nil
	return out
}

func notingOpts(t *testing.T) Options {
	t.Helper()
	opts := demoOptions(t)
	opts.NewWriter = func(dryRun bool) (forge.CodeWriter, *bytes.Buffer, error) {
		var buf bytes.Buffer
		return &notingWriter{fakeWriter: &fakeWriter{buf: &buf, dryRun: dryRun}}, &buf, nil
	}
	return opts
}

// The outcome says so, in the modal that shows it -- and the confirmation
// before it, as the command line's --dry-run does.
//
// Regenerate with: go test ./internal/tui/ -run TestASlugFallbackIsSaidInTheOutcome -update
func TestASlugFallbackIsSaidInTheOutcome(t *testing.T) {
	s := newSession(t, notingOpts(t), 80, 24)
	s.press("2", "j", "enter", "v")
	if sc := s.screen(); !sc.contains("warning: no user slug") {
		t.Fatalf("the confirmation does not carry the adapter's note:\n%s", sc)
	}
	s.press("y")
	if s.m.modal == nil || s.m.modal.state != modalDone {
		t.Fatalf("modal = %+v, want the approve done", s.m.modal)
	}
	sc := s.screen()
	s.assertFrame(t)
	for _, want := range []string{"approve done", "warning: no user slug", "addressing the review by the login"} {
		if !sc.contains(want) {
			t.Errorf("the outcome lacks %q:\n%s", want, sc)
		}
	}
	sc.assertMatchesGolden(t, "approve-slug-fallback")
}

// And when the modal was closed while it was sending, on the status line
// that reports the outcome instead, with the whole note a key away.
func TestASlugFallbackIsSaidInALateOutcome(t *testing.T) {
	m := newModel(notingOpts(t))
	m.width, m.height = 80, 24
	code := m.opts.Code.(*fakeCode)
	m.push(prsScreen(m.cache, m.opts, m.opts.Repo, "open"))
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	m = next.(model)
	m, send := sendingThenEsc(t, m, 'v')
	m = land(t, m, send)
	if !strings.Contains(m.status, "approve #823 sent") || !strings.Contains(m.status, "warning: no user slug") {
		t.Fatalf("status = %q, want the outcome and its warning", m.status)
	}
	m = drive(t, m, rune1('!'))
	if !strings.Contains(strings.Join(strings.Fields(strings.Join(m.text.Lines, " ")), " "), "which the server accepts") {
		t.Fatalf("! does not show the whole note:\n%s", strings.Join(m.text.Lines, "\n"))
	}
}

package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// G-S7: the typed "yes" talks back, and Ctrl+C closes what is open rather
// than being swallowed by it.

// sentBy is every request the execute half of any writer sent.
func sentBy(made *[]*fakeWriter) []string {
	var out []string
	for _, w := range *made {
		if !w.dryRun {
			out = append(out, w.sent...)
		}
	}
	return out
}

func TestTheTypedYesSaysEnterAndEsc(t *testing.T) {
	writer, _ := writerOpts(t, nil)
	opts := demoOptions(t)
	opts.NewWriter = writer.NewWriter
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter", "m")
	if !s.screen().contains("type yes and press Enter to send · Esc cancels") {
		t.Fatalf("the typed confirmation does not say how to answer it:\n%s", s.screen())
	}
}

// A wrong word used to do nothing, silently, keeping the text: Enter on
// "yse" looked like a key that was broken.
//
// Regenerate with: go test ./internal/tui/ -run TestAWrongWordClearsAndSaysWhatToType -update
func TestAWrongWordClearsAndSaysWhatToType(t *testing.T) {
	writer, made := writerOpts(t, nil)
	opts := demoOptions(t)
	opts.NewWriter = writer.NewWriter
	s := newSession(t, opts, 80, 24)
	s.press("2", "j", "enter", "m")
	s.typeIn("yse")
	s.press("enter")
	if s.m.modal == nil || s.m.modal.state != modalConfirm {
		t.Fatalf("a wrong word closed the modal: %+v", s.m.modal)
	}
	if s.m.modal.typed != "" {
		t.Fatalf("the wrong word was kept: %q", s.m.modal.typed)
	}
	if !s.screen().contains("type yes to send — Esc cancels") {
		t.Fatalf("a wrong word says nothing:\n%s", s.screen())
	}
	s.assertFrame(t)
	s.screen().assertMatchesGolden(t, "typed-yes-wrong-word")
	if got := sentBy(made); len(got) != 0 {
		t.Fatalf("a wrong word sent %v", got)
	}
	// And the right word still sends.
	s.typeIn("yes")
	s.press("enter")
	if got := sentBy(made); len(got) != 1 {
		t.Fatalf("yes after a wrong word sent %v", got)
	}
}

// Ctrl+C at a confirmation is a cancel, as Esc is: it never sends, and it
// does not quit the program from under a write being asked about.
func TestCtrlCClosesAConfirmationAndSendsNothing(t *testing.T) {
	for _, key := range []string{"v", "m"} {
		t.Run(key, func(t *testing.T) {
			writer, made := writerOpts(t, nil)
			opts := demoOptions(t)
			opts.NewWriter = writer.NewWriter
			s := newSession(t, opts, 80, 24)
			s.press("2", "j", "enter", key)
			if s.m.modal == nil {
				t.Fatal("setup: no modal")
			}
			next, cmd := s.m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
			s.m = next.(model)
			if cmd != nil {
				if _, quit := cmd().(tea.QuitMsg); quit {
					t.Fatal("ctrl+c in a modal quit the program")
				}
			}
			s.run(cmd)
			if s.m.modal != nil {
				t.Fatalf("ctrl+c left the modal open: %+v", s.m.modal)
			}
			if !strings.Contains(s.m.status, "nothing was sent") {
				t.Fatalf("status = %q", s.m.status)
			}
			if got := sentBy(made); len(got) != 0 {
				t.Fatalf("ctrl+c sent %v", got)
			}
		})
	}
}

// Ctrl+C on a write already on the wire closes the modal as Esc does --
// it cannot recall the request -- and the outcome still reaches the status
// line when it lands (P4-A's rule).
func TestCtrlCOnASendingWriteClosesTheModalAndTheOutcomeStillLands(t *testing.T) {
	opts, _ := writerOptsFailing(t, nil, err409)
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	m = drive(t, m, rune1('v'))
	next, send := m.Update(rune1('y'))
	m = next.(model)
	if m.modal == nil || m.modal.state != modalRunning {
		t.Fatalf("setup: modal = %+v", m.modal)
	}
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyCtrlC})
	if m.modal != nil {
		t.Fatal("ctrl+c did not close the sending modal")
	}
	if m.quitting {
		t.Fatal("ctrl+c on a sending modal quit the program")
	}
	m = land(t, m, send)
	if !strings.Contains(m.status, "approve #823 failed") {
		t.Fatalf("status = %q, want the late failure", m.status)
	}
}

// Ctrl+C on a failed write closes it as any other key does, and its text
// is kept as a draft.
func TestCtrlCOnAFailedWriteKeepsItsDraft(t *testing.T) {
	dir := t.TempDir()
	m, _ := commentOnFailingPR(t, err409, dir, typed("looks good to me"))
	m = drive(t, m, rune1('c'))
	m = drive(t, m, rune1('y'))
	if m.modal == nil || m.modal.state != modalFailed {
		t.Fatalf("setup: modal = %+v", m.modal)
	}
	m = drive(t, m, tea.KeyMsg{Type: tea.KeyCtrlC})
	if m.modal != nil || m.quitting {
		t.Fatalf("ctrl+c on a failed modal: modal %+v, quitting %v", m.modal, m.quitting)
	}
	if !strings.Contains(m.status, "draft saved") {
		t.Fatalf("status = %q, want where the draft went", m.status)
	}
}

// A prompt takes every key, Ctrl+C included -- but as a cancel, not as a
// character and not as nothing.
func TestCtrlCCancelsAPrompt(t *testing.T) {
	s := newSession(t, demoOptions(t), 80, 24)
	s.press("2", "j", "enter", "/")
	if s.m.prompt == nil {
		t.Fatal("setup: no prompt")
	}
	s.typeIn("fix")
	next, cmd := s.m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	s.m = next.(model)
	if cmd != nil {
		if _, quit := cmd().(tea.QuitMsg); quit {
			t.Fatal("ctrl+c in a prompt quit the program")
		}
	}
	if s.m.prompt != nil {
		t.Fatal("ctrl+c left the prompt open")
	}
	if s.m.status != "cancelled" {
		t.Fatalf("status = %q", s.m.status)
	}
}

package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// G-S4: the confirmation was a truncated REST transcript --
// `[dry-run] body: {"text": "I think this is fine, but please double-che`,
// escaped \n and cut without an ellipsis -- with "[dry-run] nothing was
// sent." right above "y to confirm". It now says what will happen in words,
// from the same spec and the same gate preview the send uses, and the exact
// request is one key away.

const multiLineComment = "I think this is fine, but please double-check the \"migration\" step before it ships:\n\n" +
	"- the rollback is untested\n- the index is built online"

// modalText is the modal's rows with the styling stripped, one string.
func modalText(m model, width int) string {
	return ansi.ReplaceAllString(strings.Join(m.modalRows(width), "\n"), "")
}

// confirmingComment is the comment above in the confirmation, on #823.
func confirmingComment(t *testing.T) model {
	t.Helper()
	opts, _ := writerOpts(t, nil)
	edit, _ := scriptedEditor(t, typed(multiLineComment))
	opts.editorFn = edit
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	m.width, m.height = 80, 40
	m = drive(t, m, rune1('c'))
	if m.modal == nil || m.modal.state != modalConfirm {
		t.Fatalf("modal = %+v, want the confirmation", m.modal)
	}
	return m
}

func TestTheConfirmationSaysWhatWillHappenInWords(t *testing.T) {
	m := confirmingComment(t)
	text := modalText(m, 80)
	for _, want := range []string{
		"Comment on pull request #823",
		"in PROJ/repo-one on example.invalid",
		`please double-check the "migration" step`,
		"- the rollback is untested",
		"- the index is built online",
		"Preview — nothing sent yet.",
		"r: show the request",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the confirmation lacks %q:\n%s", want, text)
		}
	}
	for _, not := range []string{"[dry-run]", "nothing was sent", `\n`, "--dry-run given"} {
		if strings.Contains(text, not) {
			t.Errorf("the confirmation still says %q:\n%s", not, text)
		}
	}
}

// r shows the request, exactly as the gate printed it, and r again hides it.
func TestRShowsTheExactRequestTheGatePrinted(t *testing.T) {
	m := confirmingComment(t)
	m = drive(t, m, rune1('r'))
	text := modalText(m, 80)
	for _, want := range []string{"[dry-run] POST https://example.invalid/pull-requests/823/comments",
		`[dry-run] body: {"text": "I think this is fine`, "r: hide the request"} {
		if !strings.Contains(text, want) {
			t.Errorf("with the request shown the modal lacks %q:\n%s", want, text)
		}
	}
	if m.modal == nil || m.modal.state != modalConfirm {
		t.Fatalf("r left the confirmation: %+v", m.modal)
	}
	m = drive(t, m, rune1('r'))
	if strings.Contains(modalText(m, 80), "[dry-run]") {
		t.Fatal("r again did not hide the request")
	}
}

// In a typed "yes", r is the toggle and not a letter of the word: "yes" has
// no r in it, so nothing a person meant to type is lost to it.
func TestRInATypedYesTogglesTheRequestAndTypesNothing(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	m.width, m.height = 80, 40
	m = drive(t, m, rune1('m'))
	m = drive(t, m, rune1('r'))
	if m.modal.typed != "" {
		t.Fatalf("r was typed: %q", m.modal.typed)
	}
	if !strings.Contains(modalText(m, 80), "[dry-run] POST") {
		t.Fatal("r did not show the request in a typed confirmation")
	}
}

// The words come from the spec and the gate's own preview, not a second
// reading of either: the host is the one the gate's request line names.
func TestTheTargetsHostIsTheGatesOwn(t *testing.T) {
	m := confirmingComment(t)
	m.modal.preview = strings.ReplaceAll(m.modal.preview, "example.invalid", "code.elsewhere.invalid")
	if text := modalText(m, 80); !strings.Contains(text, "in PROJ/repo-one on code.elsewhere.invalid") {
		t.Fatalf("the host is not the request's:\n%s", text)
	}
}

// A write with no text of its own says what it will change instead.
func TestAWriteWithNoTextSaysWhatItWillChange(t *testing.T) {
	for _, c := range []struct {
		key  rune
		want []string
	}{
		{'v', []string{"Approve pull request #823", "Your review becomes: approved."}},
		{'X', []string{"Mark pull request #823 as needing work", "Your review becomes: needs work."}},
		{'m', []string{"Merge pull request #823", "The pull request is merged."}},
		{'x', []string{"Decline pull request #823", "The pull request is declined."}},
	} {
		t.Run(string(c.key), func(t *testing.T) {
			opts, _ := writerOpts(t, nil)
			m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
			m.width, m.height = 80, 40
			m = drive(t, m, rune1(c.key))
			text := modalText(m, 80)
			for _, want := range append(c.want, "in PROJ/repo-one on example.invalid") {
				if !strings.Contains(text, want) {
					t.Errorf("lacks %q:\n%s", want, text)
				}
			}
		})
	}
}

// A comment longer than the room scrolls, and the request with it.
func TestALongCommentScrollsInTheConfirmation(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	var long []string
	for i := 1; i <= 40; i++ {
		long = append(long, fmt.Sprintf("paragraph %d", i))
	}
	edit, _ := scriptedEditor(t, typed(strings.Join(long, "\n")+"\nTHE END"))
	opts.editorFn = edit
	m := onPRsLanded(t, opts, &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}})
	s := &session{t: t, m: m, width: 80, height: 24}
	s.send(rune1('c'))
	s.assertFrame(t)
	if s.screen().contains("THE END") {
		t.Fatal("forty paragraphs fit an 80x24 confirmation?")
	}
	for i := 0; i < 60 && !s.screen().contains("THE END"); i++ {
		s.press("down")
	}
	if !s.screen().contains("THE END") {
		t.Fatalf("scrolling never reached the end:\n%s", s.screen())
	}
	if s.m.modal == nil || s.m.modal.state != modalConfirm {
		t.Fatal("scrolling left the confirmation")
	}
	s.assertFrame(t)
}

// The frames on record: a comment, the same comment with its request shown,
// and a merge -- each what a person reads before y or yes. The create's is
// TestTheCreateModalLooksLikeThis's.
//
// Regenerate with: go test ./internal/tui/ -run TestTheConfirmationsLookLikeThis -update
func TestTheConfirmationsLookLikeThis(t *testing.T) {
	for _, c := range []struct {
		golden string
		keys   []string
	}{
		{"comment-modal", []string{"2", "j", "enter", "c"}},
		{"comment-modal-request", []string{"2", "j", "enter", "c", "r"}},
		{"merge-modal", []string{"2", "j", "enter", "m"}},
	} {
		t.Run(c.golden, func(t *testing.T) {
			writer, _ := writerOpts(t, nil)
			opts := demoOptions(t)
			opts.NewWriter = writer.NewWriter
			opts.editorFn = func(tpl string) (string, error) { return multiLineComment + "\n" + tpl, nil }
			s := newSession(t, opts, 80, 24)
			s.press(c.keys...)
			if s.m.modal == nil || s.m.modal.state != modalConfirm {
				t.Fatalf("modal = %+v, want the confirmation", s.m.modal)
			}
			s.assertFrame(t)
			s.screen().assertMatchesGolden(t, c.golden)
		})
	}
}

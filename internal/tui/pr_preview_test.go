package tui

import (
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

func previewDiff() *forge.Diff {
	return &forge.Diff{Files: []forge.FileDiff{
		{Path: "src/a.go", Hunks: []forge.Hunk{{Lines: []forge.Line{{Type: "added"}, {Type: "added"}, {Type: "removed"}}}}},
		{Path: "src/b.go", Hunks: []forge.Hunk{{Lines: []forge.Line{{Type: "added"}}}}},
	}}
}

func detailText(d detail) string {
	var b strings.Builder
	b.WriteString(d.Text)
	for _, r := range d.Rows {
		b.WriteString(r.Text + "\n")
	}
	return b.String()
}

// Resting on the pull request's Diff row previews where Enter goes: every
// changed file with its counts, and the total, read under the diff screen's
// own key. The pane beside it used to be empty.
func TestTheDiffRowPreviewsTheChangedFiles(t *testing.T) {
	code := &fakeCode{diff: previewDiff()}
	opts := Options{Code: code, Repo: testRepo()}
	m := newModel(opts)
	s := prScreen(m.cache, opts, testRepo(), "823")
	row := menuRow{go_: "diff", repo: testRepo()}

	d, fetch := s.onSelect(row, 80)
	if len(fetch) != 1 || fetch[0].key != prDiffKey("", testRepo(), "823") {
		t.Fatalf("the Diff row asked for %v, want the diff screen's own key", fetch)
	}
	if !strings.Contains(d.Text, "loading") {
		t.Errorf("before the read lands the pane says %q", d.Text)
	}
	m.putLoaded(fetch[0].run(nil).(loadedMsg))

	d, fetch = s.onSelect(row, 80)
	if len(fetch) != 0 {
		t.Errorf("a landed diff was asked for again: %v", fetch)
	}
	got := detailText(d)
	for _, want := range []string{"2 files  +3 -1", "+2 -1  src/a.go", "+1 -0  src/b.go"} {
		if !strings.Contains(got, want) {
			t.Errorf("the Diff preview lacks %q:\n%s", want, got)
		}
	}
}

// Resting on the Comments row previews its threads, read under the comments
// screen's own key.
func TestTheCommentsRowPreviewsTheThreads(t *testing.T) {
	code := &fakeCode{comments: []forge.Comment{
		{Author: forge.User{DisplayName: "Pat Sample"}, Text: "Why this way?\nmore"},
		{Author: forge.User{DisplayName: "Sam Sample"}, Text: "Looks good"},
	}}
	opts := Options{Code: code, Repo: testRepo()}
	m := newModel(opts)
	s := prScreen(m.cache, opts, testRepo(), "823")
	row := menuRow{go_: "comments", repo: testRepo()}

	_, fetch := s.onSelect(row, 80)
	if len(fetch) != 1 || fetch[0].key != commentsKey("", testRepo(), "823") {
		t.Fatalf("the Comments row asked for %v, want the comments screen's own key", fetch)
	}
	m.putLoaded(fetch[0].run(nil).(loadedMsg))
	d, _ := s.onSelect(row, 80)
	got := detailText(d)
	for _, want := range []string{"2 threads", "Pat Sample", "Why this way?", "Looks good"} {
		if !strings.Contains(got, want) {
			t.Errorf("the Comments preview lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "more") {
		t.Errorf("a thread's preview went past its first line:\n%s", got)
	}
}

// The preview and the screen share one read: resting on Diff and pressing
// Enter asks the server once, and the screen opens on the files.
func TestEnterOnAPreviewedDiffDoesNotReadItAgain(t *testing.T) {
	code := &fakeCode{diff: previewDiff()}
	opts := Options{Code: code, Repo: testRepo()}
	s := newSession(t, opts, 120, 30)
	s.run(s.m.push(prScreen(s.m.cache, opts, testRepo(), "823")))
	s.cursorTo(func(p any) bool { r, ok := p.(menuRow); return ok && r.go_ == "diff" })
	if !s.screen().contains("2 files  +3 -1") {
		t.Fatalf("the Diff row's preview is not on screen:\n%s", s.screen())
	}
	s.press("enter")
	if !s.screen().contains("src/a.go") {
		t.Fatalf("the diff screen did not open on the files:\n%s", s.screen())
	}
	if code.diffCalls != 1 {
		t.Errorf("the diff was read %d times, want once", code.diffCalls)
	}
}

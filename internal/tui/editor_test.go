package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// Every template is cut at git's scissors line: what is above it is kept as
// written, a line starting with # included, and what is from it down is
// dropped. Without the line, all of it is kept, as git does.
func TestAboveScissorsKeepsHashLinesAndCutsAtTheLine(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"## a heading\nreal text\n" + scissors + "\n# instructions", "## a heading\nreal text"},
		{"# step one\r\n# step two\r\n" + scissors + "\r\n# gone", "# step one\n# step two"},
		{"text\n  " + scissors + "  \nafter", "text"},
		{scissors + "\n# all instructions", ""},
		{"no scissors # at all\n# kept", "no scissors # at all\n# kept"},
	} {
		if got := aboveScissors(tc.in); got != tc.want {
			t.Errorf("aboveScissors(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSplitTitleBody(t *testing.T) {
	for _, tc := range []struct{ in, title, body string }{
		{"Just a title", "Just a title", ""},
		{"A title\n\nA body\nover two lines", "A title", "A body\nover two lines"},
		{"  padded title  \n  padded body  ", "padded title", "padded body"},
		{"", "", ""},
	} {
		title, body := splitTitleBody(tc.in)
		if title != tc.title || body != tc.body {
			t.Errorf("splitTitleBody(%q) = (%q, %q), want (%q, %q)",
				tc.in, title, body, tc.title, tc.body)
		}
	}
}

// The template says what the comment will hang on, and the footer says what
// the editor will drop. Both are under the scissors line, so neither reaches
// the server, and the footer describes that rule rather than the old one.
func TestCommentTemplateHasNothingAboveTheScissors(t *testing.T) {
	tpl := commentTemplate("Comment on PR #823", "")
	if !strings.Contains(tpl, "Comment on PR #823") || !strings.Contains(tpl, scissors) {
		t.Fatalf("template = %q", tpl)
	}
	if got := strings.TrimSpace(aboveScissors(tpl)); got != "" {
		t.Fatalf("an untouched template would post %q", got)
	}
	if !strings.Contains(tpl, "empty message aborts") {
		t.Fatalf("the template does not say an empty message aborts:\n%s", tpl)
	}
	if strings.Contains(tpl, "are ignored") || !strings.Contains(tpl, "lines starting with # included") {
		t.Fatalf("the footer does not describe the scissors rule:\n%s", tpl)
	}
}

// The parent comment is quoted so a reply is written with it visible -- a
// reply written blind is a worse review. It is quoted under the scissors, so
// it does not come back as part of the reply.
func TestQuotedContextIsBelowTheScissorsAndCapped(t *testing.T) {
	var long []string
	for i := 0; i < 40; i++ {
		long = append(long, "line")
	}
	tpl := commentTemplate("Reply", strings.Join(long, "\n"))
	if n := strings.Count(tpl, "# > line"); n != 20 {
		t.Fatalf("%d quoted lines, want the first 20", n)
	}
	if strings.Index(tpl, "# > line") < strings.Index(tpl, scissors) {
		t.Fatalf("the quoted context is above the scissors:\n%s", tpl)
	}
	if got := strings.TrimSpace(aboveScissors(tpl)); got != "" {
		t.Fatalf("the quoted context would be posted back: %q", got)
	}
}

// A one-line range and a single line are the same anchor, and must read as
// one -- `antler` degrades a one-line range the same way.
func TestTheDiffCommentHeaderSaysWhatItWillHangOn(t *testing.T) {
	start := diffAnchor{Path: "src/app.go", Line: 42, LineType: "ADDED"}
	one := diffCommentHeader("823", start, start, 1)
	if !strings.Contains(one, "src/app.go:42") || strings.Contains(one, "-") {
		t.Fatalf("single-line header = %q", one)
	}
	end := diffAnchor{Path: "src/app.go", Line: 46, LineType: "REMOVED"}
	ranged := diffCommentHeader("823", start, end, 5)
	for _, want := range []string{"42", "46", "ADDED", "REMOVED", "5 lines"} {
		if !strings.Contains(ranged, want) {
			t.Errorf("ranged header %q does not mention %q", ranged, want)
		}
	}
}

// The count is how many lines were MARKED, not end minus start: a REMOVED
// line is numbered on the source side, so the two disagree the moment a range
// swallows a deletion.
func TestTheRangeHeaderCountsMarkedLinesNotTheNumberSpan(t *testing.T) {
	start := diffAnchor{Path: "f", Line: 10, LineType: "CONTEXT"}
	end := diffAnchor{Path: "f", Line: 11, LineType: "REMOVED"}
	if got := diffCommentHeader("1", start, end, 6); !strings.Contains(got, "6 lines") {
		t.Fatalf("header = %q, want the marked count", got)
	}
}

// `c` on a pull-request row asks for prose rather than opening the modal: the
// body has to exist before there is a request to confirm.
func TestCommentOnAPullRequestAsksForProseFirst(t *testing.T) {
	opts := Options{Repo: testRepo(), QuoteContext: true}
	c := newCache(nil)
	s := prsScreen(c, opts, testRepo(), "open")
	cmd := s.onAction("comment", actionContext{Row: forge.PullRequest{ID: 823}})
	req := needsTextFrom(t, cmd)
	if !strings.Contains(req.template, "#823") {
		t.Fatalf("template = %q", req.template)
	}
	spec := req.build("looks good")
	if spec.Action != "comment" || spec.ID != "823" || spec.Body != "looks good" {
		t.Fatalf("spec = %+v", spec)
	}
}

// An edit is an EDIT, not a retype: the template carries the current title and
// description. Firing one before the detail has landed refuses outright,
// because building it from an empty pull request would send "" as the
// description -- and "" is "clear it", not "leave it alone".
func TestEditRefusesUntilThePullRequestHasLanded(t *testing.T) {
	opts := Options{Repo: testRepo()}
	c := newCache(nil)
	s := prsScreen(c, opts, testRepo(), "open")
	ctx := actionContext{Row: forge.PullRequest{ID: 823}}
	msgs := runCmd(t, s.onAction("edit", ctx))
	if len(msgs) != 1 {
		t.Fatalf("edit produced %v", msgs)
	}
	said, ok := msgs[0].(statusMsg)
	if !ok {
		t.Fatalf("edit produced %T, want an explanation", msgs[0])
	}
	if !strings.Contains(said.text, "open the PR first") {
		t.Fatalf("status = %q", said.text)
	}

	c.put(prKey("", testRepo(), "823"), &forge.PullRequest{
		ID: 823, Title: "Fix the thing", Description: "why"})
	req := needsTextFrom(t, s.onAction("edit", ctx))
	if !strings.Contains(req.template, "Fix the thing") || !strings.Contains(req.template, "why") {
		t.Fatalf("the template is not pre-filled: %q", req.template)
	}
	spec := req.build("New title\n\nNew body")
	if spec.Subject != "New title" || spec.Body != "New body" {
		t.Fatalf("spec = %+v", spec)
	}
}

// The description is pre-filled ABOVE the scissors line and sent as written,
// so a save that changes only the title sends it back byte for byte. It used
// to be stripped of every line starting with # before it was sent to the
// shared server: a Markdown heading, a leading "#123", a Jira wiki numbered
// list, a shell comment in a fenced block -- each deleted from the pull
// request by an edit that never touched it.
func TestEditTemplateKeepsMarkdownHeadings(t *testing.T) {
	const desc = "#123 fixes the login\n\n## Summary\n\nWhat changed.\n\n" +
		"# step one\n# step two\n\n## Test plan\n\n```sh\n# comment\nmake test\n```\n"
	// CRLF too: a description typed into a web form comes back with it, and
	// an editor may save the buffer with LF. Untouched is still untouched.
	for _, d := range []string{desc, strings.ReplaceAll(desc, "\n", "\r\n")} {
		opts := Options{Repo: testRepo()}
		c := newCache(nil)
		s := prsScreen(c, opts, testRepo(), "open")
		c.put(prKey("", testRepo(), "823"), &forge.PullRequest{ID: 823, Title: "Fix the login", Description: d})
		req := needsTextFrom(t, s.onAction("edit", actionContext{Row: forge.PullRequest{ID: 823}}))

		saved := strings.ReplaceAll(strings.Replace(req.template, "Fix the login", "Fix the login for good", 1), "\r\n", "\n")
		msg, _ := finishEdit(req, saved, nil).(editedMsg)
		if msg.spec == nil {
			t.Fatalf("a save that changed the title was cancelled (reopen: %v)", msg.reopen != nil)
		}
		if msg.spec.Subject != "Fix the login for good" {
			t.Errorf("title = %q", msg.spec.Subject)
		}
		if msg.spec.Body != d {
			t.Errorf("the description came back changed:\n got %q\nwant %q", msg.spec.Body, d)
		}

		// Saved unchanged, which is what quitting looks like: nothing at all.
		if again, _ := finishEdit(req, req.template, nil).(editedMsg); again.spec != nil || again.reopen != nil {
			t.Fatalf("an unchanged save was not cancelled: %+v", again)
		}
	}

	// A comment keeps a typed heading too: the same rule, the same cut.
	opts := Options{Repo: testRepo(), QuoteContext: true}
	s := prsScreen(newCache(nil), opts, testRepo(), "open")
	req := needsTextFrom(t, s.onAction("comment", actionContext{Row: forge.PullRequest{ID: 823}}))
	msg, _ := finishEdit(req, "## Heading\n\nwhat I found\n"+req.template, nil).(editedMsg)
	if msg.spec == nil || msg.spec.Body != "## Heading\n\nwhat I found" {
		t.Fatalf("comment spec = %+v", msg.spec)
	}
	if again, _ := finishEdit(req, req.template, nil).(editedMsg); again.spec != nil {
		t.Fatalf("an untouched comment template was not cancelled: %+v", again.spec)
	}
}

// Text typed under the scissors line -- appended after the footer, say -- is
// cut, and with nothing above the line the buffer used to read as empty:
// "nothing written -- cancelled", the temp file gone with what was typed. A
// buffer that differs from its template below the line is a mistake, not an
// abort, so the editor reopens on it with a "# error:" line saying where to
// type (M5, phase 1-2 review).
func TestTextTypedBelowTheScissorsReopensTheEditor(t *testing.T) {
	opts := Options{Repo: testRepo(), QuoteContext: true}
	s := prsScreen(newCache(nil), opts, testRepo(), "open")
	req := needsTextFrom(t, s.onAction("comment", actionContext{Row: forge.PullRequest{ID: 823}}))

	msg, _ := finishEdit(req, req.template+"looks good to me\n", nil).(editedMsg)
	if msg.spec != nil || msg.reopen == nil {
		t.Fatalf("text under the scissors: spec %+v, reopen %v; want the editor reopened", msg.spec, msg.reopen != nil)
	}
	again := msg.reopen.template
	if !strings.Contains(again, "looks good to me") {
		t.Errorf("the reopened buffer lost what was typed:\n%s", again)
	}
	errLine := ""
	for _, l := range strings.Split(again, "\n") {
		if strings.HasPrefix(l, errorPrefix) {
			errLine = l
			break
		}
	}
	if !strings.Contains(errLine, "above the scissors line") {
		t.Errorf("no # error: line saying where to type:\n%s", again)
	}
	if strings.Contains(again, retryHint) {
		t.Errorf("the reopened buffer says to send it again as it is, which sends nothing:\n%s", again)
	}
	if aboveScissors(again) != aboveScissors(req.template) {
		t.Errorf("the refusal reached above the scissors line:\n%s", again)
	}
	if msg.status == "" || !strings.Contains(msg.status, "scissors") {
		t.Errorf("status = %q, want one saying where to type", msg.status)
	}

	// Quitting the reopened editor unchanged cancels, as it always does.
	if last, _ := finishEdit(*msg.reopen, again, nil).(editedMsg); last.spec != nil || last.reopen != nil {
		t.Fatalf("an unchanged reopened buffer was not cancelled: %+v", last)
	}
	// Moving the text up sends it.
	moved := "looks good to me\n" + strings.Replace(again, "looks good to me\n", "", 1)
	if sent, _ := finishEdit(*msg.reopen, moved, nil).(editedMsg); sent.spec == nil || sent.spec.Body != "looks good to me" {
		t.Fatalf("text moved above the line: %+v", sent)
	}
}

// Through the model: the editor is opened again on the buffer with the
// refusal in it, and the status row says where to type while it is open.
func TestTheModelReopensTheEditorOnTextBelowTheScissors(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	var opened []string
	opts.editorFn = func(template string) (string, error) {
		opened = append(opened, template)
		if len(opened) == 1 {
			return template + "looks good to me\n", nil
		}
		return template, nil // quit unchanged
	}
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	got := drive(t, next.(model), rune1('c'))
	if len(opened) != 2 || !strings.Contains(opened[1], errorPrefix+"nothing is above the scissors line") ||
		!strings.Contains(opened[1], "looks good to me") {
		t.Fatalf("the editor was opened %d times; the second on:\n%s", len(opened), opened[len(opened)-1])
	}
	if got.modal != nil {
		t.Fatal("the modal opened on text the scissors line cut")
	}

	reopened, _ := next.(model).Update(editedMsg{reopen: &needsTextMsg{template: opened[1]}, status: belowScissorsStatus})
	if s := reopened.(model).status; s != belowScissorsStatus {
		t.Errorf("status while reopened = %q, want %q", s, belowScissorsStatus)
	}
}

// An empty message still aborts: emptying an edit's title and description,
// with nothing changed below the line, is how a person says "never mind".
func TestAnEmptiedMessageStillCancels(t *testing.T) {
	opts := Options{Repo: testRepo()}
	c := newCache(nil)
	s := prsScreen(c, opts, testRepo(), "open")
	c.put(prKey("", testRepo(), "823"), &forge.PullRequest{ID: 823, Title: "Fix the thing", Description: "why"})
	req := needsTextFrom(t, s.onAction("edit", actionContext{Row: forge.PullRequest{ID: 823}}))
	emptied := req.template[strings.Index(req.template, scissors):]
	if msg, _ := finishEdit(req, emptied, nil).(editedMsg); msg.spec != nil || msg.reopen != nil {
		t.Fatalf("an emptied message: %+v", msg)
	}
	// Deleted it all, the scissors line too: as empty as a buffer gets.
	for _, raw := range []string{"", "\n\n", "  \n"} {
		if msg, _ := finishEdit(req, raw, nil).(editedMsg); msg.spec != nil || msg.reopen != nil {
			t.Fatalf("a buffer deleted whole (%q): %+v", raw, msg)
		}
	}
}

// A description holding the scissors line itself cannot round-trip: the cut
// would land inside it and send the rest of it as deleted. Refused before the
// editor opens, with where to do it instead.
func TestEditRefusesADescriptionHoldingTheScissorsLine(t *testing.T) {
	opts := Options{Repo: testRepo()}
	c := newCache(nil)
	s := prsScreen(c, opts, testRepo(), "open")
	c.put(prKey("", testRepo(), "823"), &forge.PullRequest{ID: 823, Title: "T",
		Description: "How git cuts a message:\n\n" + scissors + "\neverything here goes\n"})
	msgs := runCmd(t, s.onAction("edit", actionContext{Row: forge.PullRequest{ID: 823}}))
	if len(msgs) != 1 {
		t.Fatalf("edit produced %v", msgs)
	}
	said, ok := msgs[0].(statusMsg)
	if !ok || !strings.Contains(said.text, "antler pr edit") {
		t.Fatalf("produced %#v, want a refusal naming antler pr edit", msgs[0])
	}
}

// An inline comment needs a line to hang on, and the cursor has to be in the
// pane for there to be one. Refusing on the cursor keeps one rule rather than
// two.
func TestAnInlineCommentNeedsALineSelected(t *testing.T) {
	opts := Options{Repo: testRepo(), QuoteContext: true}
	c := newCache(nil)
	s := prDiffScreen(c, opts, testRepo(), "823")
	msgs := runCmd(t, s.onAction("comment", actionContext{Row: fileRow{}}))
	said, ok := msgs[0].(statusMsg)
	if !ok || !strings.Contains(said.text, "no line selected") {
		t.Fatalf("produced %v", msgs)
	}
	anchor := diffAnchor{Path: "src/app.go", Line: 42, LineType: "ADDED", Text: "return nil"}
	req := needsTextFrom(t, s.onAction("comment", actionContext{Row: fileRow{}, Node: anchor}))
	spec := req.build("a remark")
	if spec.Anchor == nil {
		t.Fatal("the spec carries no anchor")
	}
	if spec.Anchor.File != "src/app.go" || spec.Anchor.Line != 42 || spec.Anchor.LineType != "ADDED" {
		t.Fatalf("anchor = %+v", *spec.Anchor)
	}
	if spec.Anchor.Given {
		t.Fatal("a single line must not be sent as a range")
	}
	if !strings.Contains(req.template, "return nil") {
		t.Fatalf("the marked line was not quoted back:\n%s", req.template)
	}
}

// A marked range widens the anchor, and the ends travel in DIFF order however
// the cursor got there: antler refuses an end before its start, and a user
// extending a range upwards has not asked for something backwards.
func TestAMarkedRangeWidensTheAnchorInDiffOrder(t *testing.T) {
	opts := Options{Repo: testRepo(), QuoteContext: true}
	c := newCache(nil)
	s := prDiffScreen(c, opts, testRepo(), "823")
	first := diffAnchor{Path: "f", Line: 10, LineType: "CONTEXT", Text: "one"}
	last := diffAnchor{Path: "f", Line: 12, LineType: "ADDED", Text: "three"}
	req := needsTextFrom(t, s.onAction("comment", actionContext{
		Row: fileRow{}, Node: last, Range: []any{first, last},
	}))
	spec := req.build("a remark")
	if !spec.Anchor.Given {
		t.Fatal("a marked range must be sent as a range")
	}
	if spec.Anchor.Line != 10 || spec.Anchor.LineTo != 12 {
		t.Fatalf("anchor = %+v, want 10 to 12", *spec.Anchor)
	}
	if spec.Anchor.LineType != "CONTEXT" || spec.Anchor.LineToType != "ADDED" {
		t.Fatalf("anchor types = %s/%s", spec.Anchor.LineType, spec.Anchor.LineToType)
	}
}

// A reply hangs off the comment the cursor is on, not always off the thread's
// root -- which is the whole reason a thread gives every comment a node.
func TestAReplyHangsOffTheSelectedComment(t *testing.T) {
	opts := Options{Repo: testRepo(), QuoteContext: true}
	c := newCache(nil)
	s := prCommentsScreen(c, opts, testRepo(), "823")
	req := needsTextFrom(t, s.onAction("comment", actionContext{
		Row: threadRow{index: 0}, Node: commentRef{ID: 502},
	}))
	spec := req.build("agreed")
	if spec.ReplyTo != 502 {
		t.Fatalf("spec = %+v, want a reply to 502", spec)
	}
	if !strings.Contains(req.template, "502") {
		t.Fatalf("the template does not say what it replies to:\n%s", req.template)
	}
}

func TestCreateStartsFromTheSelectedBranch(t *testing.T) {
	opts := Options{Repo: testRepo(), QuoteContext: true}
	c := newCache(nil)
	s := branchesScreen(c, opts, testRepo())
	req := needsTextFrom(t, s.onAction("create", actionContext{
		Row: forge.Branch{Ref: forge.Ref{Display: "feature/x"}},
	}))
	if req.parse == nil {
		t.Fatal("a create must parse its template, not strip # lines")
	}
	spec, err := req.parse(fill(t, req.template, "A title", "A body"))
	if err != nil || spec == nil || spec.Action != "create" || spec.PRCreate == nil {
		t.Fatalf("spec = %+v, err = %v", spec, err)
	}
	r := spec.PRCreate
	if r.Source != "feature/x" || r.Title != "A title" || r.Body != "A body" || r.Repo.String() != testRepo().String() {
		t.Fatalf("request = %+v", r)
	}
	if spec.PRPlan != nil {
		t.Fatal("the screen planned the create itself; planning is the preview's, through internal/cli")
	}
}

// --no-quote-context closes the one place this tool puts server content in
// $TMPDIR. It has to actually close it.
func TestQuotingIsOffWhenTheCallerSaysSo(t *testing.T) {
	opts := Options{Repo: testRepo(), QuoteContext: false}
	c := newCache(nil)
	s := prDiffScreen(c, opts, testRepo(), "823")
	anchor := diffAnchor{Path: "f", Line: 1, LineType: "ADDED", Text: "secret line"}
	req := needsTextFrom(t, s.onAction("comment", actionContext{Row: fileRow{}, Node: anchor}))
	if strings.Contains(req.template, "secret line") {
		t.Fatalf("the line was quoted anyway:\n%s", req.template)
	}
	// The header still says how much is about to be anchored: that is not
	// the same kind of detail as what the code says.
	if !strings.Contains(req.template, ":1") {
		t.Fatalf("the header lost the anchor:\n%s", req.template)
	}
}

// needsTextFrom runs a command and returns the request for prose it produced.
func needsTextFrom(t *testing.T, cmd tea.Cmd) needsTextMsg {
	t.Helper()
	for _, msg := range runCmd(t, cmd) {
		if n, ok := msg.(needsTextMsg); ok {
			return n
		}
	}
	t.Fatal("no request for prose was made")
	return needsTextMsg{}
}

// Under --read-only nothing about a write runs, not even the part that only
// gathers text: a build that opened $EDITOR and then refused would have taken
// over the terminal for a write it was never going to make.
func TestReadOnlyStopsAWriteBeforeTheEditorOpens(t *testing.T) {
	var opened bool
	opts, made := writerOpts(t, nil)
	opts.ReadOnly = true
	opts.editorFn = func(string) (string, error) { opened = true; return "text", nil }
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})

	for _, k := range []rune{'c', 'e', 'C'} {
		n, cmd := next.(model).Update(rune1(k))
		for _, msg := range runCmd(t, cmd) {
			n2, cmd2 := n.(model).Update(msg)
			n = n2
			runCmd(t, cmd2)
		}
		if opened {
			t.Fatalf("--read-only opened $EDITOR for %q", k)
		}
		if n.(model).modal != nil {
			t.Fatalf("--read-only opened the modal for %q", k)
		}
	}
	if len(*made) != 0 {
		t.Fatalf("--read-only built %d writers", len(*made))
	}
}

// The whole round trip: a key asks for prose, the editor returns some, and
// the modal opens on the spec that was built from it -- with nothing sent.
func TestTheEditorRoundTripReachesTheModal(t *testing.T) {
	opts, made := writerOpts(t, nil)
	opts.QuoteContext = true
	opts.editorFn = func(template string) (string, error) {
		if !strings.Contains(template, "#823") {
			t.Errorf("the editor was handed %q", template)
		}
		// Typed where the cursor opens, above the scissors line: anything
		// from that line down is the template's and is dropped.
		return "looks good to me\n" + template, nil
	}
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	got := drive(t, next.(model), rune1('c'))
	if got.modal == nil {
		t.Fatal("the modal did not open after the editor came back")
	}
	if got.modal.spec.Body != "looks good to me" {
		t.Fatalf("body = %q; the instruction comments must not survive", got.modal.spec.Body)
	}
	for _, w := range *made {
		if len(w.sent) != 0 {
			t.Fatalf("the round trip sent %v", w.sent)
		}
	}
}

// An untouched template aborts. Returning it instead would post the
// instruction comments to a pull request the whole team can see.
func TestAnUntouchedTemplateSendsNothing(t *testing.T) {
	opts, _ := writerOpts(t, nil)
	opts.editorFn = func(template string) (string, error) { return template, nil }
	code := &fakeCode{prs: []forge.PullRequest{{ID: 823, Title: "x", State: "OPEN"}}}
	opts.Code = code
	m, _ := onPRs(t, opts, "open")
	next, _ := m.Update(loadedMsg{key: m.listKey, value: code.prs})
	got := drive(t, next.(model), rune1('c'))
	if got.modal != nil {
		t.Fatal("an untouched template opened the modal")
	}
	if !strings.Contains(got.status, "nothing written") {
		t.Fatalf("status = %q", got.status)
	}
}

// drive runs a keystroke and every message it produces, to the point where
// nothing further is pending -- which is what the bubbletea runtime does.
func drive(t *testing.T, m model, key tea.Msg) model {
	t.Helper()
	queue := []tea.Msg{key}
	for len(queue) > 0 && len(queue) < 64 {
		msg := queue[0]
		queue = queue[1:]
		next, cmd := m.Update(msg)
		m = next.(model)
		queue = append(queue, runCmd(t, cmd)...)
	}
	return m
}

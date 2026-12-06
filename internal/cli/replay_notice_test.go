package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A command run under $ANTLER_HTTP_REPLAY answers from files on disk, and a
// cloned repository's .claude/settings.json can set that variable for every
// command an agent runs there (B6 in docs/architecture/rails.md). So every
// command says so on stderr, once, and leaves stdout what it was: --json stays
// a document a program can parse. The TUI says it on its status row instead,
// because its stderr is the screen.

func replayNotice(dir string) string {
	return fmt.Sprintf("antler: replaying recorded responses from %s; nothing here came from a server\n", dir)
}

func recordNotice(dir string) string {
	return fmt.Sprintf("antler: recording every server response to %s\n", dir)
}

// replayEnv is showRun's environment: the log fixture profile, answered from
// the pr932 recording.
func replayEnv(t *testing.T) string {
	t.Helper()
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_PROFILE_PATH", filepath.Join("..", "..", "tests", "fixtures", "profiles", "log"))
	t.Setenv("ANTLER_PROJECT", "log-example")
	t.Setenv("ANTLER_HTTP_RECORD", "")
	dir := filepath.Join("..", "..", "tests", "fixtures", "replay", "pr932")
	t.Setenv("ANTLER_HTTP_REPLAY", dir)
	return dir
}

func TestACommandUnderReplaySaysSoOnceOnStderr(t *testing.T) {
	dir := replayEnv(t)
	var out, errb bytes.Buffer
	if code := Execute([]string{"pr", "932", "--repo", "repo-one", "--json"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	if !json.Valid(out.Bytes()) || out.Len() == 0 {
		t.Fatalf("stdout is not one JSON document:\n%s", out.String())
	}
	if n := strings.Count(errb.String(), replayNotice(dir)); n != 1 {
		t.Fatalf("the notice is on stderr %d times, want once:\n%s", n, errb.String())
	}
	if strings.Contains(out.String(), "replaying") {
		t.Fatalf("the notice reached stdout:\n%s", out.String())
	}
}

// Over MCP a tool's stderr comes back beside its answer, which is where an
// agent reading a fabricated pull request needs to be told so.
func TestAnMCPReadUnderReplayCarriesTheNotice(t *testing.T) {
	dir := replayEnv(t)
	text, notes, err := mcpDispatch(context.Background(), "antler_pr", map[string]any{"id": "932", "repo": "repo-one"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "replaying") {
		t.Fatalf("the notice is in the tool's answer rather than beside it:\n%s", text)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], strings.TrimSpace(replayNotice(dir))) {
		t.Fatalf("the notes do not carry the notice: %q", notes)
	}
}

// Recording sends every read to the server and writes what comes back into a
// directory the environment named -- one a repository's settings could point
// inside the clone, where the next commit picks it up.
func TestACommandUnderRecordSaysSo(t *testing.T) {
	replayEnv(t)
	t.Setenv("ANTLER_HTTP_REPLAY", "")
	dir := t.TempDir()
	t.Setenv("ANTLER_HTTP_RECORD", dir)
	var out, errb bytes.Buffer
	if code := Execute([]string{"--version"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	if errb.String() != recordNotice(dir) {
		t.Fatalf("stderr is %q, want the record notice alone", errb.String())
	}
}

// The control: with neither seam set a command says nothing of either.
func TestNoNoticeWithoutEitherSeam(t *testing.T) {
	replayEnv(t)
	t.Setenv("ANTLER_HTTP_REPLAY", "")
	var out, errb bytes.Buffer
	if code := Execute([]string{"--version"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb.String())
	}
	if errb.Len() != 0 {
		t.Fatalf("stderr is %q with no seam set", errb.String())
	}
}

// `antler tui`'s stderr is the terminal the program is about to take over: a
// line written there lands on the primary screen, under the alt screen, which
// is what dev/tui-walk.py checks nothing does (#139). stdin is pointed at
// /dev/null so the command refuses for want of a terminal -- after the root's
// pre-run, which is where the notice would have been printed -- instead of
// starting a program that waits for keys.
func TestTheTUIsStderrCarriesNoNotice(t *testing.T) {
	replayEnv(t)
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	saved := os.Stdin
	os.Stdin = null
	defer func() { os.Stdin = saved }()
	var out, errb bytes.Buffer
	code := Execute([]string{"tui"}, &out, &errb)
	if code == 0 || !strings.Contains(errb.String(), "needs a terminal") {
		t.Fatalf("exit %d, stderr %q: the command did not reach its own refusal", code, errb.String())
	}
	if strings.Contains(errb.String(), "replaying") {
		t.Fatalf("the notice was written to the TUI's terminal: %q", errb.String())
	}
}

// The program is told instead, for --fixtures (which sets the variable) and
// for the variable set by anything else.
func TestTheTUIIsToldWhereItsAnswersComeFrom(t *testing.T) {
	t.Setenv("ANTLER_HTTP_REPLAY", "") // restored after aimAtFixtures sets it
	t.Setenv("ANTLER_HTTP_RECORD", "")
	w := newTUIWiring(t, hideDerivedBlock)
	dir := filepath.Join("..", "..", "tests", "fixtures", "replay")
	if err := w.runWith(t, map[string]string{"fixtures": dir}); err != nil {
		t.Fatal(err)
	}
	if w.opts.Replaying != dir || w.opts.Recording != "" {
		t.Fatalf("--fixtures handed the program Replaying %q, Recording %q", w.opts.Replaying, w.opts.Recording)
	}

	t.Setenv("ANTLER_HTTP_REPLAY", "")
	rec := t.TempDir()
	t.Setenv("ANTLER_HTTP_RECORD", rec)
	w = newTUIWiring(t, hideDerivedBlock)
	if err := w.runWith(t, nil); err != nil {
		t.Fatal(err)
	}
	if w.opts.Replaying != "" || w.opts.Recording != rec {
		t.Fatalf("$ANTLER_HTTP_RECORD handed the program Replaying %q, Recording %q", w.opts.Replaying, w.opts.Recording)
	}
	if w.stderr.Len() != 0 {
		t.Fatalf("runTUI wrote to stderr: %q", w.stderr.String())
	}
}

// dropSeamNotice is stderr without the replay and record notices, for a test
// whose subject is what the command itself prints from a recording: its
// golden stays the command's output, and the tests above pin the notice.
func dropSeamNotice(stderr string) string {
	var kept []string
	for _, line := range strings.SplitAfter(stderr, "\n") {
		if strings.HasPrefix(line, "antler: replaying recorded responses from ") ||
			strings.HasPrefix(line, "antler: recording every server response to ") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "")
}

package tui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// $EDITOR is run the way git runs it (G-S8). Every case here was live: an
// editor named with its own arguments -- `code --wait`, `subl -w`,
// `emacsclient -t` -- was handed to exec.Command as one program name, failed
// to start, and was reported as "nothing written -- cancelled", as if the
// person had quit it.

// unixShellOnly skips a test that runs the editor through sh, which is how
// it is run everywhere but Windows.
func unixShellOnly(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the editor is run through sh -c on Unix only")
	}
}

func TestVisualWinsOverEditorAndViIsTheLastResort(t *testing.T) {
	t.Setenv("VISUAL", "nano")
	t.Setenv("EDITOR", "ed")
	if got := editorCommand(); got != "nano" {
		t.Fatalf("with both set the editor is %q, want $VISUAL (git's order)", got)
	}
	t.Setenv("VISUAL", "")
	if got := editorCommand(); got != "ed" {
		t.Fatalf("with $VISUAL empty the editor is %q, want $EDITOR", got)
	}
	t.Setenv("EDITOR", "")
	if got := editorCommand(); got != "vi" {
		t.Fatalf("with neither set the editor is %q, want vi", got)
	}
}

// `code --wait` is a command and its argument, run through the shell the way
// git runs core.editor, and the file is handed over as "$@" -- so a path with
// a space in it stays one argument.
func TestAnEditorWithArgumentsIsRunThroughTheShell(t *testing.T) {
	unixShellOnly(t)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "code --wait")
	cmd := editorCmd(editorCommand(), "/tmp/a b.md")
	want := []string{"sh", "-c", `code --wait "$@"`, "code --wait", "/tmp/a b.md"}
	if strings.Join(cmd.Args, "|") != strings.Join(want, "|") {
		t.Fatalf("the editor runs as %q, want %q", cmd.Args, want)
	}
}

// And it actually reaches the editor: a fake one records what it was handed.
func TestTheEditorsOwnArgumentsReachIt(t *testing.T) {
	unixShellOnly(t)
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	script := filepath.Join(dir, "fake editor")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \""+log+"\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "the draft.md")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Quoted for the shell, as a person writes a path with a space in $EDITOR.
	editor := "'" + script + "' --wait"
	if err := editorCmd(editor, file).Run(); err != nil {
		t.Fatalf("the editor did not run: %v", err)
	}
	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if want := "--wait\n" + file + "\n"; string(got) != want {
		t.Fatalf("the editor was handed %q, want %q", got, want)
	}
}

// An editor that cannot be started is said to be one, naming what was tried;
// it is not a person quitting the editor.
func TestAMissingEditorIsReportedAsNotStarting(t *testing.T) {
	unixShellOnly(t)
	missing := filepath.Join(t.TempDir(), "no-such-editor") + " --wait"
	path := filepath.Join(t.TempDir(), "draft.md")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := editorCmd(missing, path).Run()
	msg, ok := editorFinished(needsTextMsg{template: "x"}, path, missing, err).(editedMsg)
	if !ok {
		t.Fatalf("the editor's end is %T, want an editedMsg", msg)
	}
	if msg.err == nil || !strings.Contains(msg.err.Error(), "could not start") ||
		!strings.Contains(msg.err.Error(), missing) {
		t.Fatalf("a missing editor ends as %+v, want \"could not start\" naming %q", msg, missing)
	}

	// And the status line says it, rather than "editor failed:" in front.
	m := newModel(Options{})
	next, _ := m.Update(msg)
	if st := next.(model).status; !strings.HasPrefix(st, "could not start the editor") {
		t.Fatalf("status = %q", st)
	}
}

// A non-zero exit from an editor that DID run is still how a person says
// "never mind": a cancel, with no error.
func TestAnEditorThatRanAndFailedIsACancel(t *testing.T) {
	unixShellOnly(t)
	path := filepath.Join(t.TempDir(), "draft.md")
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	err := editorCmd("false", path).Run()
	if err == nil {
		t.Fatal("false exited 0")
	}
	msg := editorFinished(needsTextMsg{template: "x"}, path, "false", err).(editedMsg)
	if msg.err != nil || msg.spec != nil {
		t.Fatalf("an editor exiting 1 ends as %+v, want a plain cancel", msg)
	}
}

// On Windows there is no sh: the value is split on whitespace, which cannot
// express a quoted path with a space in it (docs/antler-tui.md says so).
func TestOnWindowsTheEditorIsSplitOnWhitespace(t *testing.T) {
	cmd := editorCmdFor("windows", "code --wait", `C:\t\x.md`)
	if got := cmd.Args; len(got) != 3 || got[0] != "code" || got[1] != "--wait" || got[2] != `C:\t\x.md` {
		t.Fatalf("on Windows the editor runs as %q", got)
	}
}

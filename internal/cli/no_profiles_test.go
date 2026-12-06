package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A machine with no profile at all is where every stranger starts, and every
// command there used to end on "see what was discovered with: antler context
// --list" -- which then printed nothing and exited 0 (E1, E2). These pin the
// way out instead: one message, naming antler setup first, from every command
// that needs something to act on.

// noProfilesHere is an empty machine: no profile on the search path, no user
// config, no pack, no project selected, and a directory no marker is above.
func noProfilesHere(t *testing.T) (config string) {
	t.Helper()
	base := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", base)
	config = filepath.Join(t.TempDir(), "config.json")
	t.Setenv("ANTLER_CONFIG", config)
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	awayFromAnyMarker(t)
	examplesBeside(t, checkoutExamples(t))
	return config
}

// checkoutExamplesDir is this checkout's examples/profiles, absolute: where
// a binary built here finds them, one directory above bin/. Read when the
// package loads, from the package's own directory, since noProfilesHere
// moves every test away from it.
var checkoutExamplesDir, _ = filepath.Abs(filepath.Join("..", "..", "examples", "profiles"))

func checkoutExamples(t *testing.T) string {
	t.Helper()
	if checkoutExamplesDir == "" {
		t.Fatal("the checkout's examples directory could not be made absolute")
	}
	return checkoutExamplesDir
}

// examplesBeside stands in for the examples beside the running binary, which
// a test binary has none of: dirs, or none at all.
func examplesBeside(t *testing.T, dirs ...string) {
	t.Helper()
	prev := exampleDirs
	exampleDirs = func() []string { return dirs }
	t.Cleanup(func() { exampleDirs = prev })
}

// wantNoProfiles is the way out, with the GitHub example named where it is
// (I3, W1): a relative examples/profiles/github.json was "no such file" from
// every directory but the archive's or the checkout's.
func wantNoProfiles(t *testing.T) string {
	return "antler: no profiles found on the search path, so there is nothing to act on\n" +
		"  connect your servers, a question at a time:  antler setup\n" +
		"  or install a profile you were given:         antler profile import <file>\n" +
		"  or start from one of antler's examples:      antler profile import " +
		filepath.Join(checkoutExamples(t), "github.json") + "\n" +
		"  see where antler looked:                     antler context --list\n"
}

// A binary unpacked under a directory with a space in its name still names a
// path the shell reads back as one word.
func TestTheNoProfileExampleIsOneShellWord(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my tools", "examples", "profiles")
	writeTestFile(t, filepath.Join(dir, "github.json"), "{}")
	examplesBeside(t, dir)
	want := "antler profile import '" + filepath.Join(dir, "github.json") + "'"
	if got := noProfilesNextSteps(false); !strings.Contains(got, want) {
		t.Errorf("got:\n%s\nwant a line containing %s", got, want)
	}
}

// With no examples beside the binary -- a bare binary somebody copied --
// there is no example to name, so the line is left out rather than pointing
// at a file that is not there.
func TestTheNoProfileStepsLeaveOutAnExampleThatIsNotThere(t *testing.T) {
	noProfilesHere(t)
	examplesBeside(t)
	var out, errb bytes.Buffer
	if code := Execute([]string{"mine"}, &out, &errb); code != 1 {
		t.Fatalf("exit %d", code)
	}
	want := strings.Replace(wantNoProfiles(t), "  or start from one of antler's examples:      antler profile import "+
		filepath.Join(checkoutExamples(t), "github.json")+"\n", "", 1)
	if errb.String() != want {
		t.Errorf("stderr:\n%s\nwant:\n%s", errb.String(), want)
	}
}

func TestEveryCommandWithNoProfileNamesTheWayOut(t *testing.T) {
	for _, args := range [][]string{
		{"whoami"},
		{"mine"},
		{"pr", "list"},
		{"issue", "EXAMPLE-1"},
		{"log"},
		{"context"},
		{"status"},
		{"status", "--json"},
		{"board", "list"},
		{"issue", "fields"},
		{"skill", "emit"},
		{"skill", "emit", "--org", "acme"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			noProfilesHere(t)
			var out, errb bytes.Buffer
			code := Execute(args, &out, &errb)
			if code != 1 {
				t.Errorf("exit %d, want 1 (stdout %q)", code, out.String())
			}
			if want := wantNoProfiles(t); errb.String() != want {
				t.Errorf("stderr:\n%s\nwant:\n%s", errb.String(), want)
			}
			if out.Len() != 0 {
				t.Errorf("stdout should be empty, got %q", out.String())
			}
		})
	}
}

// context --list is the command the message sends people to, so it has to
// answer with where it looked -- an empty listing and exit 0 was the dead end
// itself.
func TestContextListWithNoProfileSaysWhereItLookedAndWhatNext(t *testing.T) {
	noProfilesHere(t)
	extra := t.TempDir()
	t.Setenv("ANTLER_PROFILE_PATH", extra)
	var out, errb bytes.Buffer
	if code := Execute([]string{"context", "--list"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	user := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "antler", "profiles")
	want := "\n" +
		"  searched for profiles in\n" +
		"    " + user + "  (your profiles; not there yet)\n" +
		"    " + extra + "  ($ANTLER_PROFILE_PATH)\n" +
		"\n" +
		"  no profiles found, so there is nothing to act on\n" +
		"  connect your servers, a question at a time:  antler setup\n" +
		"  or install a profile you were given:         antler profile import <file>\n" +
		"  or start from one of antler's examples:      antler profile import " + filepath.Join(checkoutExamples(t), "github.json") + "\n"
	if out.String() != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out.String(), want)
	}
}

// With profiles installed the listing still says where it looked, after what
// it found.
func TestContextListNamesTheSearchPathBesideWhatItFound(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	awayFromAnyMarker(t)
	var out, errb bytes.Buffer
	if code := Execute([]string{"context", "--list"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	got := out.String()
	if !strings.Contains(got, "\n  searched for profiles in\n    "+testMainProfileDir+"  (your profiles)\n") {
		t.Errorf("no search path in:\n%s", got)
	}
	if strings.Contains(got, "antler setup") {
		t.Errorf("a machine with profiles is told to set one up:\n%s", got)
	}
}

func TestConfigInitWithNoProfileEndsOnTheNextStep(t *testing.T) {
	path := noProfilesHere(t)
	var out, errb bytes.Buffer
	if code := Execute([]string{"config", "--init"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	want := "wrote " + path + "\n" + strings.TrimPrefix(wantNoProfiles(t), "antler: ")
	if out.String() != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out.String(), want)
	}
}

// An organisation that fills no role status reports on is not a failure, but
// it is not a dead end either: the line names what to run.
func TestStatusForAnOrganisationWithNoReportableRoleNamesTheFix(t *testing.T) {
	noProfilesHere(t)
	dir := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "antler", "profiles")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	profile := `{"schema": "3.7", "name": "wikionly", "confidential": false,
	  "sources": {"wikionly-confluence": {"kind": "confluence", "host": "wiki.example.invalid",
	    "credentialKey": "wikionly-confluence-token", "contract": "confluence-dc-10"}},
	  "organisations": {"wikionly": {"roles": {"wiki": "wikionly-confluence"}}}}`
	if err := os.WriteFile(filepath.Join(dir, "wikionly.json"), []byte(profile), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := Execute([]string{"status"}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	want := "\nthis organisation fills no role status can report on: status reads the issues and code roles\n" +
		"  see what it fills:                       antler context\n" +
		"  connect a tracker or a code host to it:  antler setup\n"
	if out.String() != want {
		t.Errorf("stdout:\n%s\nwant:\n%s", out.String(), want)
	}
}

// The credential and profile listings are the other places a stranger looks
// first, and they named only a file to import, or nothing at all.
func TestTheCredentialAndProfileCommandsWithNoProfileNameTheWayOut(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code int
	}{
		{[]string{"auth", "list"}, 0},
		{[]string{"auth", "test"}, 1},
		{[]string{"auth", "setup"}, 1},
		{[]string{"profile", "list"}, 0},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			noProfilesHere(t)
			var out, errb bytes.Buffer
			code := Execute(tc.args, &out, &errb)
			if code != tc.code {
				t.Errorf("exit %d, want %d: %s%s", code, tc.code, out.String(), errb.String())
			}
			if got := out.String() + errb.String(); !strings.Contains(got, "  connect your servers, a question at a time:  antler setup\n") {
				t.Errorf("no way out in:\n%s", got)
			}
		})
	}
}

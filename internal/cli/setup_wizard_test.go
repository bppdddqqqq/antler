package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// wizardLog is what a wizard test reads back: every prompt asked, in order,
// and the Env whose stdout holds what was printed between them.
type wizardLog struct {
	env     *Env
	prompts []string
	// at, when set, is called with each prompt before it is answered, so a
	// test can look at the disk at the moment a question is asked.
	at func(prompt string)
}

func (l *wizardLog) stdout() string { return stdoutOf(l.env) }

// asked is whether any prompt contained sub.
func (l *wizardLog) asked(sub string) bool {
	for _, p := range l.prompts {
		if strings.Contains(p, sub) {
			return true
		}
	}
	return false
}

// wizardEnv is workspaceEnv at a terminal, its two prompt seams answering
// from secrets and lines in order. A prompt with no answer left fails the
// test, naming it -- but never a secret, which no failure message carries.
// An answer of io.EOF's text, "<EOF>", is Ctrl-D at that prompt.
func wizardEnv(t *testing.T, srv *fakeHosts, secrets, lines []string) (*Env, *wizardLog) {
	t.Helper()
	env := workspaceEnv(t, srv)
	env.StdinIsTTY = true
	log := &wizardLog{env: env}
	env.readLineForTest = func(prompt string) (string, error) {
		log.prompts = append(log.prompts, prompt)
		if log.at != nil {
			log.at(prompt)
		}
		if len(lines) == 0 {
			t.Fatalf("unexpected question %q; asked so far %q\nstdout:\n%s", prompt, log.prompts, log.stdout())
		}
		l := lines[0]
		lines = lines[1:]
		if l == "<EOF>" {
			return "", io.EOF
		}
		return l, nil
	}
	env.readSecretForTest = func(prompt string) (string, error) {
		log.prompts = append(log.prompts, prompt)
		if len(secrets) == 0 {
			t.Fatalf("unexpected secret prompt %q; asked so far %q", prompt, log.prompts)
		}
		s := secrets[0]
		secrets = secrets[1:]
		if s == "<EOF>" {
			return "", io.EOF
		}
		return s, nil
	}
	t.Cleanup(func() {
		if len(lines) > 0 && !t.Failed() {
			t.Errorf("%d answers were never asked for: %q", len(lines), lines)
		}
		if len(secrets) > 0 && !t.Failed() {
			t.Errorf("%d secret answers were never asked for", len(secrets))
		}
	})
	return env, log
}

// Review focus 1: from an agent or a pipe the wizard refuses at once, before
// any question, naming the commands that do each step without one.
func TestTheWizardRefusesWithoutATerminal(t *testing.T) {
	profileHome(t)
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", t.TempDir())
	out, errb, code := runAntler(t, "setup")
	if code == 0 {
		t.Fatalf("exit 0 without a terminal\nstdout:\n%s", out)
	}
	for _, want := range []string{"needs a terminal", "antler setup add", "antler auth add"} {
		if !strings.Contains(errb, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errb)
		}
	}
	if out != "" {
		t.Errorf("a question was printed with no terminal to answer it:\n%s", out)
	}
}

func TestAskManyTakesNumbersOrFallsBack(t *testing.T) {
	profileHome(t)
	options := []string{"Jira", "Confluence", "GitHub (github.com)", "GitLab (gitlab.com)",
		"GitLab on your company's own server", "Bitbucket (your company's own server)"}
	for _, c := range []struct {
		name  string
		lines []string
	}{
		{"spaces", []string{"1 3"}},
		{"commas and a duplicate", []string{"1,1,3"}},
		{"a word, then one question each", []string{"jira", "y", "n", "y", "n", "n", "n"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			env, log := wizardEnv(t, nil, nil, c.lines)
			got, err := env.askMany("What do you use?", options)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, []int{0, 2}) {
				t.Fatalf("got %v, want [0 2]; prompts %q", got, log.prompts)
			}
		})
	}
}

// Ctrl-D ends the wizard wherever it is asked, with nothing written: the
// error is its own sentence and still io.EOF underneath. Every question of a
// first run is tried in turn -- the products, what runs the builds, the
// address, the email, the token, the project, the name and the preview itself.
func TestCtrlDAtAnyPromptStopsTheWizard(t *testing.T) {
	answers := []string{"1 2", "", "example.atlassian.net", "person@example.invalid", "<token>", "1", "", "y"}
	for stop := range answers {
		t.Run(fmt.Sprintf("at question %d", stop+1), func(t *testing.T) {
			dir := profileHome(t)
			var lines, secrets []string
			for i, a := range answers[:stop+1] {
				switch {
				case i == stop && a == "<token>":
					secrets = append(secrets, "<EOF>")
				case i == stop:
					lines = append(lines, "<EOF>")
				case a == "<token>":
					secrets = append(secrets, "tok")
				default:
					lines = append(lines, a)
				}
			}
			srv := detectServer(t, cloudSiteAnswers(t, basicAuth("person@example.invalid", "tok")))
			env, log := wizardEnv(t, srv, secrets, lines)
			err := runSetup(env, Spec{}, flagLookup{}, nil)
			if !errors.Is(err, io.EOF) {
				t.Fatalf("err = %v, want io.EOF underneath\nstdout:\n%s", err, log.stdout())
			}
			if !strings.Contains(err.Error(), "setup stopped; nothing more was written") {
				t.Errorf("err = %v", err)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("the profile directory holds %d files", len(entries))
			}
			if _, err := os.Stat(config.Path()); err == nil {
				t.Errorf("%s was written", config.Path())
			}
			if entries, _ := os.ReadDir(filepath.Dir(dir)); len(entries) != 0 {
				t.Errorf("the config directory holds %d entries", len(entries))
			}
			vaultEmpty(t, env)
		})
	}
}

// Amendment 13: the wizard asks questions an MCP client cannot answer, and
// detection probes any host it is given; neither is a tool, and neither is
// reached by a guessed name.
func TestSetupIsNotAnMCPTool(t *testing.T) {
	profileHome(t)
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", t.TempDir())
	names := toolNames(t)
	for _, n := range []string{"antler_setup", "antler_setup_detect"} {
		if names[n] {
			t.Errorf("%s is an MCP tool", n)
		}
	}
	if excludedFromMCP["setup"] != "it asks questions at a terminal, which an MCP client does not have" {
		t.Fatalf("setup is excluded for %q", excludedFromMCP["setup"])
	}
	if _, _, err := mcpDispatch(context.Background(), "antler_setup", map[string]any{}); err == nil ||
		!strings.Contains(err.Error(), "no such tool") {
		t.Fatalf("a guessed tool name ran: %v", err)
	}
}

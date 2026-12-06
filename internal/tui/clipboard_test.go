package tui

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

// fakeMachine is a clipboardEnv with nothing real behind it: which programs
// are on PATH, which of them fail, and the environment. It records what was
// run, so no test runs a real clipboard program.
type fakeMachine struct {
	goos  string
	env   map[string]string
	have  []string
	fails []string
	ran   []string
	got   string
}

func (f *fakeMachine) clip() clipboardEnv {
	return clipboardEnv{
		goos:   f.goos,
		getenv: func(k string) string { return f.env[k] },
		lookPath: func(name string) (string, error) {
			if slices.Contains(f.have, name) {
				return "/usr/bin/" + name, nil
			}
			return "", errors.New("not found")
		},
		run: func(name string, args []string, stdin string) error {
			f.ran = append(f.ran, strings.TrimSpace(name+" "+strings.Join(args, " ")))
			if slices.Contains(f.fails, name) {
				return errors.New("exit status 1")
			}
			f.got = stdin
			return nil
		},
	}
}

// G-S10: pbcopy on a Mac; wl-copy, then xclip, then xsel elsewhere, passing
// over one that fails; and the terminal (OSC 52) when none takes it or the
// session is remote, where a local program fills a clipboard nobody sees.
func TestACopyGoesToTheFirstClipboardThatTakesIt(t *testing.T) {
	for _, c := range []struct {
		name    string
		machine fakeMachine
		via     string
		ran     []string
	}{
		{"a Mac", fakeMachine{goos: "darwin", have: []string{"pbcopy", "xclip"}}, "pbcopy", []string{"pbcopy"}},
		{"Wayland", fakeMachine{goos: "linux", have: []string{"wl-copy", "xclip", "xsel"}}, "wl-copy", []string{"wl-copy"}},
		{"X11 with xclip", fakeMachine{goos: "linux", have: []string{"xclip", "xsel"}}, "xclip",
			[]string{"xclip -selection clipboard"}},
		{"X11 with only xsel", fakeMachine{goos: "linux", have: []string{"xsel"}}, "xsel",
			[]string{"xsel --clipboard --input"}},
		{"wl-copy outside Wayland, then xsel", fakeMachine{goos: "linux", have: []string{"wl-copy", "xsel"},
			fails: []string{"wl-copy"}}, "xsel", []string{"wl-copy", "xsel --clipboard --input"}},
		{"no program at all", fakeMachine{goos: "linux"}, viaTerminal, nil},
		{"every program failing", fakeMachine{goos: "linux", have: []string{"xclip"}, fails: []string{"xclip"}},
			viaTerminal, []string{"xclip -selection clipboard"}},
		{"Windows", fakeMachine{goos: "windows"}, viaTerminal, nil},
		{"over SSH, though pbcopy is there", fakeMachine{goos: "darwin", have: []string{"pbcopy"},
			env: map[string]string{"SSH_TTY": "/dev/ttys004"}}, viaTerminal, nil},
		{"over SSH by its connection", fakeMachine{goos: "linux", have: []string{"xclip"},
			env: map[string]string{"SSH_CONNECTION": "192.0.2.1 50000 192.0.2.2 22"}}, viaTerminal, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := c.machine
			via, err := m.clip().copy("antler pr 823")
			if err != nil {
				t.Fatal(err)
			}
			if via != c.via {
				t.Errorf("the copy went via %q, want %q", via, c.via)
			}
			if !slices.Equal(m.ran, c.ran) {
				t.Errorf("ran %q, want %q", m.ran, c.ran)
			}
			if via != viaTerminal && m.got != "antler pr 823" {
				t.Errorf("%s was handed %q", via, m.got)
			}
		})
	}
}

// OSC 52 goes through the program's own output -- the frame -- and nowhere
// else, so it cannot tear a frame the renderer is drawing; the frame keeps its
// shape around it; the status line says the terminal carried it; and the
// sequence is let go once it has been drawn.
func TestARemoteCopyIsWrittenIntoTheFrameAsOSC52(t *testing.T) {
	opts := demoOptions(t)
	opts.copyFn = func(string) (string, error) { return viaTerminal, nil }
	s := newSessionHolding(t, opts, 80, 24, func(msg tea.Msg) bool {
		_, done := msg.(osc52DoneMsg)
		return done
	})
	s.press("2", "j", "enter", "y")
	want := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("antler pr 823 --repo PROJ/repo-one")) + "\x07"
	if !strings.Contains(s.m.View(), want) {
		t.Fatalf("the frame does not carry the OSC 52 sequence %q:\n%q", want, s.m.View())
	}
	s.assertFrame(t)
	if !strings.Contains(s.m.status, "(via the terminal, OSC 52)") {
		t.Fatalf("status = %q, want it to say the terminal carried it", s.m.status)
	}
	s.send(osc52DoneMsg{gen: s.m.osc52Gen})
	if strings.Contains(s.m.View(), "\x1b]52;") {
		t.Fatal("the sequence is still in the frame after its hold ended")
	}
	// An earlier copy's hold ending does not cut a later one's short.
	s.press("y")
	s.send(osc52DoneMsg{gen: s.m.osc52Gen - 1})
	if !strings.Contains(s.m.View(), "\x1b]52;") {
		t.Fatal("an earlier copy's hold ended the later one's")
	}
}

// With nothing marked and no command on the status line, y copies what the
// help says it does: the antler command that reads the row.
func TestYCopiesTheRowsAntlerCommand(t *testing.T) {
	for _, c := range []struct {
		name string
		keys []string
		want string
	}{
		{"a pull request row", []string{"2", "j", "enter"}, "antler pr 823 --repo PROJ/repo-one"},
		{"a pull request's overview", []string{"2", "j", "enter", "enter"}, "antler pr 823 --repo PROJ/repo-one"},
		{"a pull request's diff row", []string{"2", "j", "enter", "enter", "j"}, "antler pr diff 823 --repo PROJ/repo-one"},
		{"a pull request's comments row", []string{"2", "j", "enter", "enter", "j", "j"}, "antler pr comments 823 --repo PROJ/repo-one"},
		{"an issue row", []string{"1", "enter"}, "antler issue PROJ-100"},
	} {
		t.Run(c.name, func(t *testing.T) {
			opts := demoOptions(t)
			var copied string
			opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
			s := newSession(t, opts, 100, 24)
			s.press(c.keys...)
			s.press("y")
			if copied != c.want {
				t.Fatalf("y copied %q, want %q", copied, c.want)
			}
			if want := "copied: " + c.want + " (via pbcopy)"; s.m.status != want {
				t.Fatalf("status = %q, want %q", s.m.status, want)
			}
		})
	}
	// A row with no command says so, rather than copying the status line's
	// "2 rows, just now".
	opts := demoOptions(t)
	copied := "nothing"
	opts.copyFn = func(text string) (string, error) { copied = text; return "pbcopy", nil }
	s := newSession(t, opts, 100, 24)
	s.press("y")
	if copied != "nothing" || !strings.Contains(s.m.status, "nothing to copy") {
		t.Fatalf("y on the root menu copied %q, status %q", copied, s.m.status)
	}
	if got := helpText(); !strings.Contains(got, "y            copy the row's antler command") {
		t.Fatalf("the help does not say what y copies:\n%s", got)
	}
}

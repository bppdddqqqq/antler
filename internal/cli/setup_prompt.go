package cli

import (
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/bppdddqqqq/antler/internal/render"
)

// The wizard's questions. Every one goes through env.readLine or
// env.readSecret -- the seams `antler auth add` already answers through -- so
// a test drives the wizard as it drives auth, and no prompt here can read a
// pipe: readLine refuses without a terminal, and the wizard refuses before
// its first question anyway.
//
// Plain lines, not a form (the design's "left to the builder"): a number, a
// y or n, an address. Each prompt says what Enter does.

// setupStopped turns a read that ended the dialogue -- Ctrl-D, or the
// terminal gone -- into the wizard's own sentence, still io.EOF underneath.
// It stops the wizard wherever it is asked, and since nothing is written
// before a preview's yes, nothing after the stop is either.
func setupStopped(err error) error {
	if errors.Is(err, io.EOF) {
		return inputClosedError{"setup stopped; nothing more was written"}
	}
	return err
}

// errNoAnswer is three answers in a row that were not one the question
// takes. Asking a fourth time would loop on a stuck key; stopping writes
// nothing the person did not see.
func errNoAnswer(what string) error {
	return noAnswerError{what}
}

// noAnswerError ends the wizard, as Ctrl-D does: the menu does not carry on
// past it to ask the next thing.
type noAnswerError struct{ what string }

func (e noAnswerError) Error() string {
	return fmt.Sprintf("no %s after three tries; setup stopped, nothing more was written", e.what)
}

// ask reads one line; Enter takes def. The prompt is shown with def in
// brackets when there is one: "Name this workspace [acme]: ".
func (e *Env) ask(prompt, def string) (string, error) {
	shown := prompt + ": "
	if def != "" {
		shown = fmt.Sprintf("%s [%s]: ", prompt, render.Line(def))
	}
	got, err := e.readLine(shown)
	if err != nil {
		return "", setupStopped(err)
	}
	got = strings.TrimSpace(got)
	if got == "" {
		return def, nil
	}
	return got, nil
}

// askYes takes y, yes, n or no in any case, and Enter as def, which the
// prompt shows in capitals. Anything else is asked again, three times in all.
func (e *Env) askYes(prompt string, def bool) (bool, error) {
	hint := " [y/N] "
	if def {
		hint = " [Y/n] "
	}
	for range 3 {
		got, err := e.readLine(prompt + hint)
		if err != nil {
			return false, setupStopped(err)
		}
		switch strings.ToLower(strings.TrimSpace(got)) {
		case "":
			return def, nil
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		}
		fmt.Fprintln(e.Stdout, "  y or n, please")
	}
	return false, errNoAnswer("y or n")
}

// printOptions is a question's title and its options, numbered from 1.
func (e *Env) printOptions(title string, options []string) {
	fmt.Fprintln(e.Stdout, title)
	for i, o := range options {
		fmt.Fprintf(e.Stdout, "  %d) %s\n", i+1, render.Line(o))
	}
}

// askChoice is one of options, by its number or as it is written (a
// workspace's name, "none"); the index is from 0.
func (e *Env) askChoice(title string, options []string) (int, error) {
	return e.askChoiceOrNone(title, options, "")
}

// askChoiceOrNone is askChoice where Enter is an answer too: none, which the
// prompt names, and which typed out is the same answer; it is -1. With none
// empty, Enter answers nothing, as askChoice's does.
func (e *Env) askChoiceOrNone(title string, options []string, none string) (int, error) {
	e.printOptions(title, options)
	prompt := "  number: "
	if none != "" {
		prompt = fmt.Sprintf("  number (Enter for %s): ", none)
	}
	for range 3 {
		got, err := e.readLine(prompt)
		if err != nil {
			return -1, setupStopped(err)
		}
		got = strings.TrimSpace(got)
		if none != "" && (got == "" || strings.EqualFold(got, none)) {
			return -1, nil
		}
		if n, err := strconv.Atoi(got); err == nil && n >= 1 && n <= len(options) {
			return n - 1, nil
		}
		for i, o := range options {
			if got != "" && strings.EqualFold(got, o) {
				return i, nil
			}
		}
		fmt.Fprintf(e.Stdout, "  a number from 1 to %d, please\n", len(options))
	}
	return -1, errNoAnswer("number")
}

// askMany is any of options: numbers on one line, separated by spaces or
// commas, a number given twice counted once. A line that is not that -- a
// product typed by name, a number past the list -- is not guessed at: each
// option is asked as its own yes or no instead (A1), which every terminal
// can answer. An empty line is no option at all. The indexes are from 0, in
// list order.
func (e *Env) askMany(title string, options []string) ([]int, error) {
	return e.askManyNoted(title, options, "")
}

// askManyNoted is askMany with a note said under the options.
func (e *Env) askManyNoted(title string, options []string, note string) ([]int, error) {
	e.printOptions(title, options)
	if note != "" {
		fmt.Fprintln(e.Stdout, note)
	}
	got, err := e.readLine("  numbers: ")
	if err != nil {
		return nil, setupStopped(err)
	}
	if picked, ok := parseNumbers(got, len(options)); ok {
		return picked, nil
	}
	fmt.Fprintln(e.Stdout, "  Then one at a time:")
	var picked []int
	for i, o := range options {
		yes, err := e.askYes("  "+render.Line(o)+"?", false)
		if err != nil {
			return nil, err
		}
		if yes {
			picked = append(picked, i)
		}
	}
	return picked, nil
}

// parseNumbers reads "1 3", "1,3" or "1, 1, 3" as indexes from 0, sorted and
// without repeats; ok is false for anything else.
func parseNumbers(line string, n int) ([]int, bool) {
	fields := strings.FieldsFunc(line, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	seen := map[int]bool{}
	picked := []int{}
	for _, f := range fields {
		k, err := strconv.Atoi(f)
		if err != nil || k < 1 || k > n {
			return nil, false
		}
		if !seen[k-1] {
			seen[k-1] = true
			picked = append(picked, k-1)
		}
	}
	sort.Ints(picked)
	return picked, true
}

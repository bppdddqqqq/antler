//go:build darwin || linux

package term

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"golang.org/x/sys/unix"
)

// ReadSecret prompts on out and reads one line from f with echo turned off.
//
// It exists because `antler auth add` has to get a token from a person, and every
// other channel is forbidden: a --token flag puts it in argv, an environment
// variable puts it in the shell's environment and often its history, and a
// pipe puts it in whatever produced the pipe. The prompt is the only place a
// secret can arrive that leaves no copy behind.
//
// Not a terminal is a REFUSAL rather than a plain read. Reading a piped value
// here would work, which is exactly the problem: it would make the forbidden
// channel the convenient one.
func ReadSecret(f *os.File, out io.Writer, prompt string) (string, error) {
	if !IsTerminal(f) {
		// Its own sentence, not the prompt's: the label it would have shown
		// -- "  token (not echoed): " -- read as garbage in the middle of an
		// error (W5).
		return "", fmt.Errorf("reading a secret with echo off needs a terminal, and stdin is not one.\n" +
			"  A token supplied through a pipe or a variable is a token in a shell history,\n" +
			"  which is the thing a credential store exists to prevent")
	}
	fd := int(f.Fd())
	before, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return "", fmt.Errorf("could not read the terminal state: %w", err)
	}
	after := *before
	after.Lflag &^= unix.ECHO
	// ICANON and ISIG stay on: the line editor and ^C keep working, so a
	// person who changes their mind at the prompt can still leave.
	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &after); err != nil {
		return "", fmt.Errorf("could not turn echo off: %w", err)
	}

	// Restore on every path, including a signal. A process killed with echo
	// off leaves the user's terminal silently typing nothing, which is a
	// thing they then have to know to fix with `stty sane`.
	restore := func() { _ = unix.IoctlSetTermios(fd, ioctlWriteTermios, before) }
	defer restore()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	defer signal.Stop(sig)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-sig:
			restore()
			fmt.Fprintln(out)
			os.Exit(130)
		case <-done:
		}
	}()

	fmt.Fprint(out, prompt)
	line, err := bufio.NewReader(f).ReadString('\n')
	// The newline the user pressed was not echoed, so the cursor is still on
	// the prompt line; move it on before anything else prints.
	fmt.Fprintln(out)
	if err != nil && line == "" {
		// Wrapped, not reworded into "nothing was entered": Ctrl-D ends the
		// dialogue, where an empty line only passes on one question, and a
		// caller has to be able to tell the two apart.
		return "", fmt.Errorf("input closed: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}

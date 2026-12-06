//go:build darwin

package secret

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// A pseudo-terminal, because security(1) will not take a secret any other way.
//
// Its own help says so: "Use of the -p or -w options is insecure. Specify -w as
// the last option to be prompted." Passing the value as a flag puts it in argv,
// which rail 1 forbids; piping it to stdin was measured and silently stores an
// EMPTY password, which is worse than failing. The only remaining channel is
// the interactive prompt, and the only way to drive that from a program is to
// give the program a terminal.
//
// This is the hand-written unsafe.Pointer ioctl the dependency table declined
// to take on for wincred, taken on here deliberately: the alternative was the
// master key in argv, and the key unlocks every credential the vault holds.
// It is ~30 lines, it is exercised by TestTheKeyringRoundTripsThroughThePrompt
// on a real Mac, and it is the whole reason no token in this toolchain is ever
// a process argument.
//
// ptsname has no x/sys wrapper on darwin: TIOCPTYGNAME fills a 128-byte buffer,
// so the ioctl is issued directly.
func ptsname(f *os.File) (string, error) {
	var buf [128]byte
	_, _, errno := unix.Syscall(unix.SYS_IOCTL, f.Fd(),
		uintptr(unix.TIOCPTYGNAME), uintptr(unsafe.Pointer(&buf[0])))
	if errno != 0 {
		return "", errno
	}
	n := 0
	for n < len(buf) && buf[n] != 0 {
		n++
	}
	return string(buf[:n]), nil
}

// answerPrompt runs security(1) with a terminal of our own and types value at
// whatever it asks. The value goes down the pty, never into argv.
//
// security asks twice when it wants confirmation and once otherwise, so the
// value is offered up to twice; a spare line lands in a terminal nobody reads.
func answerPrompt(args []string, value string) error {
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("could not open a terminal to prompt on: %w", err)
	}
	defer master.Close()
	if err := unix.IoctlSetInt(int(master.Fd()), unix.TIOCPTYGRANT, 0); err != nil {
		return fmt.Errorf("could not grant the terminal: %w", err)
	}
	if err := unix.IoctlSetInt(int(master.Fd()), unix.TIOCPTYUNLK, 0); err != nil {
		return fmt.Errorf("could not unlock the terminal: %w", err)
	}
	name, err := ptsname(master)
	if err != nil {
		return fmt.Errorf("could not name the terminal: %w", err)
	}
	slave, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return fmt.Errorf("could not open the terminal: %w", err)
	}
	defer slave.Close()

	cmd := exec.Command("/usr/bin/security", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not run security(1): %w", err)
	}

	// The prompt has to be consumed or security blocks writing it. What it
	// says is never inspected and never surfaced: it echoes nothing secret,
	// but a log of a credential prompt is not a thing worth starting.
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			if _, err := master.Read(buf); err != nil {
				return
			}
		}
	}()

	go func() {
		for i := 0; i < 2; i++ {
			time.Sleep(300 * time.Millisecond)
			if _, err := master.WriteString(value + "\r"); err != nil {
				return
			}
		}
	}()

	err = cmd.Wait()
	master.Close()
	<-done
	return err
}

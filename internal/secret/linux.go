//go:build linux

package secret

import (
	"bytes"
	"fmt"
	"os/exec"
	"strings"
)

type linuxKeyring struct {
	lookup func(service string) (string, error)
	store  func(service, value string) error
	clear  func(service string) error
}

// openKeyring uses secret-tool, the Secret Service CLI present wherever
// gnome-keyring or KWallet is. The service name is an attribute, never the
// secret: reads take it on stdout and writes take it on STDIN, so nothing
// sensitive reaches argv on this platform either.
func openKeyring() keyring {
	return linuxKeyring{
		lookup: func(service string) (string, error) {
			out, err := exec.Command("secret-tool", "lookup", "service", service).Output()
			return string(out), err
		},
		store: func(service, value string) error {
			cmd := exec.Command("secret-tool", "store", "--label="+service, "service", service)
			cmd.Stdin = strings.NewReader(value)
			var errb bytes.Buffer
			cmd.Stderr = &errb
			if err := cmd.Run(); err != nil {
				return fmt.Errorf("%w: %s", err, strings.TrimSpace(errb.String()))
			}
			return nil
		},
		clear: func(service string) error {
			return exec.Command("secret-tool", "clear", "service", service).Run()
		},
	}
}

func (k linuxKeyring) get(service string) (string, error) {
	out, err := k.lookup(service)
	if err != nil {
		return "", fmt.Errorf("no Secret Service item for service %q.\n"+
			"  Create it with:  secret-tool store --label=%q service %q", service, service, service)
	}
	tok := strings.TrimSpace(out)
	if tok == "" {
		return "", fmt.Errorf("Secret Service item %q is empty", service)
	}
	return tok, nil
}

func (k linuxKeyring) put(service, value string) error {
	if err := k.store(service, value); err != nil {
		return fmt.Errorf("could not store Secret Service item %q: %w", service, err)
	}
	return nil
}

func (k linuxKeyring) remove(service string) error {
	if err := k.clear(service); err != nil {
		return fmt.Errorf("could not delete Secret Service item %q: %w", service, err)
	}
	return nil
}

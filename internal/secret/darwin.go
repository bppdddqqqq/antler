//go:build darwin

package secret

import (
	"fmt"
	"os/exec"
	"os/user"
	"strings"
)

type darwinKeyring struct {
	account string
	run     func(args []string) ([]byte, error)
	// write is separated the same way run is, so a test can drive the
	// put/remove paths without a real Keychain or a real terminal.
	write func(args []string, value string) error
}

func openKeyring() keyring {
	acct := ""
	if u, err := user.Current(); err == nil {
		acct = u.Username
	}
	return darwinKeyring{
		account: acct,
		run: func(args []string) ([]byte, error) {
			return exec.Command("/usr/bin/security", args...).Output()
		},
		write: answerPrompt,
	}
}

// darwinArgs is separated so a test can assert the exact call shape without
// running security(1). It must stay identical to the Python implementation's:
// existing Keychain items were created with account = $USER.
func darwinArgs(account, service string) []string {
	return []string{"find-generic-password", "-a", account, "-s", service, "-w"}
}

// darwinAddArgs ends with a valueless -w, which is what makes security prompt.
// A -w carrying the value would put the secret in argv; see pty_darwin.go.
func darwinAddArgs(account, service string) []string {
	return []string{"add-generic-password", "-U", "-a", account, "-s", service, "-w"}
}

func (k darwinKeyring) get(service string) (string, error) {
	out, err := k.run(darwinArgs(k.account, service))
	if err != nil {
		return "", fmt.Errorf("no Keychain item for service %q.\n"+
			"  Create it with:  security add-generic-password -U -a \"$USER\" -s %q", service, service)
	}
	tok := strings.TrimSpace(string(out))
	if tok == "" {
		return "", fmt.Errorf("Keychain item %q is empty", service)
	}
	return tok, nil
}

func (k darwinKeyring) put(service, value string) error {
	if err := k.write(darwinAddArgs(k.account, service), value); err != nil {
		return fmt.Errorf("could not store Keychain item %q: %w", service, err)
	}
	// security reports success for a prompt that was cancelled or answered
	// empty, which is the failure setup-tokens.sh has warned about since it
	// was written. Confirm something landed rather than trusting the status.
	got, err := k.get(service)
	if err != nil {
		return fmt.Errorf("Keychain item %q was not stored: %w", service, err)
	}
	if got != value {
		return fmt.Errorf("Keychain item %q came back different from what was stored", service)
	}
	return nil
}

func (k darwinKeyring) remove(service string) error {
	if _, err := k.run([]string{"delete-generic-password", "-a", k.account, "-s", service}); err != nil {
		return fmt.Errorf("could not delete Keychain item %q: %w", service, err)
	}
	return nil
}

//go:build windows

package secret

import (
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/danieljoos/wincred"
)

type windowsKeyring struct {
	lookup func(service string) (string, error)
	store  func(service, value string) error
	clear  func(service string) error
}

// Open reads from Credential Manager. cmdkey is the documented way to *create*
// the item but cannot read one back -- `cmdkey /list` prints the target and the
// username, never the secret -- so the read goes through CredRead. The service
// name is the target name; the secret never reaches argv.
// Writing needs no prompt and no pty here: wincred is a direct API, so the
// value is handed to CredWrite in memory and never becomes an argument.
func openKeyring() keyring {
	return windowsKeyring{
		lookup: func(service string) (string, error) {
			cred, err := wincred.GetGenericCredential(service)
			if err != nil {
				return "", err
			}
			return decodeBlob(cred.CredentialBlob), nil
		},
		store: func(service, value string) error {
			cred := wincred.NewGenericCredential(service)
			cred.CredentialBlob = []byte(value)
			cred.UserName = service
			return cred.Write()
		},
		clear: func(service string) error {
			cred, err := wincred.GetGenericCredential(service)
			if err != nil {
				return err
			}
			return cred.Delete()
		},
	}
}

// decodeBlob reads the two shapes a CredentialBlob arrives in. cmdkey writes
// UTF-16LE, other writers write plain bytes, and Credential Manager records no
// encoding, so the blob has to be sniffed: an odd length cannot be UTF-16, and
// a NUL in an even-length blob means it is.
func decodeBlob(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	if len(b)%2 != 0 {
		return string(b)
	}
	hasNUL := false
	for _, c := range b {
		if c == 0 {
			hasNUL = true
			break
		}
	}
	if !hasNUL {
		return string(b)
	}
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return string(utf16.Decode(u))
}

func (k windowsKeyring) get(service string) (string, error) {
	out, err := k.lookup(service)
	if err != nil {
		return "", fmt.Errorf("no Credential Manager item for service %q.\n"+
			"  Create it with:  cmdkey /add:%s /user:%%USERNAME%% /pass", service, service)
	}
	tok := strings.TrimSpace(out)
	if tok == "" {
		return "", fmt.Errorf("Credential Manager item %q is empty", service)
	}
	return tok, nil
}

func (k windowsKeyring) put(service, value string) error {
	if err := k.store(service, value); err != nil {
		return fmt.Errorf("could not store Credential Manager item %q: %w", service, err)
	}
	return nil
}

func (k windowsKeyring) remove(service string) error {
	if err := k.clear(service); err != nil {
		return fmt.Errorf("could not delete Credential Manager item %q: %w", service, err)
	}
	return nil
}

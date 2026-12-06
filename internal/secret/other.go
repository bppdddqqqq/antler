//go:build !darwin && !linux && !windows

package secret

import "fmt"

// A platform with no credential store this has been taught. It fails closed:
// refusing is the only safe answer, because the alternatives are a plaintext
// file or an environment variable, and the package's first rail forbids both.
type unsupportedKeyring struct{}

func openKeyring() keyring { return unsupportedKeyring{} }

func (unsupportedKeyring) get(string) (string, error) {
	return "", fmt.Errorf("no credential store is implemented for this platform")
}
func (unsupportedKeyring) put(string, string) error {
	return fmt.Errorf("no credential store is implemented for this platform")
}
func (unsupportedKeyring) remove(string) error {
	return fmt.Errorf("no credential store is implemented for this platform")
}

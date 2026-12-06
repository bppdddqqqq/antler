//go:build windows

package secret

import (
	"errors"
	"strings"
	"testing"
)

func TestWindowsReportsAMissingItemWithACreateHint(t *testing.T) {
	k := windowsKeyring{lookup: func(string) (string, error) { return "", errors.New("element not found") }}
	_, err := k.get("example-service-pat")
	if err == nil || !strings.Contains(err.Error(), "cmdkey /add") {
		t.Fatalf("error must tell the user how to create the item, got %v", err)
	}
}

func TestWindowsRejectsAnEmptyItem(t *testing.T) {
	k := windowsKeyring{lookup: func(string) (string, error) { return "   ", nil }}
	if _, err := k.get("svc"); err == nil {
		t.Fatal("an empty item must be an error")
	}
}

func TestWindowsReturnsTheToken(t *testing.T) {
	k := windowsKeyring{lookup: func(svc string) (string, error) {
		if svc != "svc" {
			t.Fatalf("looked up %q", svc)
		}
		return "tok\n", nil
	}}
	got, err := k.get("svc")
	if err != nil || got != "tok" {
		t.Fatalf("got %q, %v", got, err)
	}
}

// The blob Credential Manager hands back is UTF-16 when cmdkey wrote it and
// plain bytes when something else did. decodeBlob has to read both, or a token
// stored by the documented cmdkey /add line comes back as "t\x00o\x00k".
func TestDecodeBlobReadsUTF16AndPlainBytes(t *testing.T) {
	utf16 := []byte{'t', 0, 'o', 0, 'k', 0}
	if got := decodeBlob(utf16); got != "tok" {
		t.Fatalf("utf16 blob decoded to %q, want tok", got)
	}
	if got := decodeBlob([]byte("tok")); got != "tok" {
		t.Fatalf("plain blob decoded to %q, want tok", got)
	}
}

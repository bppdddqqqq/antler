//go:build linux

package secret

import (
	"errors"
	"strings"
	"testing"
)

func TestLinuxReportsAMissingItemWithACreateHint(t *testing.T) {
	k := linuxKeyring{lookup: func(string) (string, error) { return "", errors.New("no such item") }}
	_, err := k.get("example-service-pat")
	if err == nil || !strings.Contains(err.Error(), "secret-tool store") {
		t.Fatalf("error must tell the user how to create the item, got %v", err)
	}
}

func TestLinuxRejectsAnEmptyItem(t *testing.T) {
	k := linuxKeyring{lookup: func(string) (string, error) { return "   ", nil }}
	if _, err := k.get("svc"); err == nil {
		t.Fatal("an empty item must be an error")
	}
}

func TestLinuxReturnsTheToken(t *testing.T) {
	k := linuxKeyring{lookup: func(svc string) (string, error) {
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

// Rail 1 on the write path: secret-tool takes the value on stdin, so a write
// that round-trips proves argv never carried it.
func TestLinuxPutAndRemoveGoThroughTheStore(t *testing.T) {
	held := map[string]string{}
	k := linuxKeyring{
		lookup: func(s string) (string, error) {
			v, ok := held[s]
			if !ok {
				return "", errors.New("absent")
			}
			return v, nil
		},
		store: func(s, v string) error { held[s] = v; return nil },
		clear: func(s string) error { delete(held, s); return nil },
	}
	if err := k.put("svc", "tok"); err != nil {
		t.Fatal(err)
	}
	if got, err := k.get("svc"); err != nil || got != "tok" {
		t.Fatalf("got %q, %v", got, err)
	}
	if err := k.remove("svc"); err != nil {
		t.Fatal(err)
	}
	if _, err := k.get("svc"); err == nil {
		t.Fatal("item still readable after remove")
	}
}

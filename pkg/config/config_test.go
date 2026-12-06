package config

import (
	"os"
	"path/filepath"
	"testing"
)

func writeTemp(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadUsesBuiltinsWhenFileAbsent(t *testing.T) {
	c, err := Load(filepath.Join(t.TempDir(), "missing.json"))
	if err != nil {
		t.Fatalf("a missing config is not an error: %v", err)
	}
	if c.MaxChars != 6000 {
		t.Fatalf("MaxChars = %d, want the built-in 6000", c.MaxChars)
	}
}

func TestUserFileOverridesBuiltin(t *testing.T) {
	c, err := Load(writeTemp(t, `{"maxChars": 120}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxChars != 120 {
		t.Fatalf("MaxChars = %d, want 120 from the user file", c.MaxChars)
	}
}

func TestMergeIsShallowPerTopLevelKey(t *testing.T) {
	c, err := Load(writeTemp(t, `{"bitbucket": {"project": "OTHER"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Bitbucket.Project != "OTHER" {
		t.Fatalf("project = %q, want OTHER", c.Bitbucket.Project)
	}
	if c.MaxChars != 6000 {
		t.Fatal("an unrelated top-level key must keep its built-in value")
	}
}

func TestUnreadableConfigIsAnError(t *testing.T) {
	if _, err := Load(writeTemp(t, `{not json`)); err == nil {
		t.Fatal("a malformed config must be reported, not silently ignored")
	}
}

func TestExistsDistinguishesAbsentFromPresent(t *testing.T) {
	if Exists(filepath.Join(t.TempDir(), "missing.json")) {
		t.Fatal("a missing config must not report as present")
	}
	if !Exists(writeTemp(t, `{}`)) {
		t.Fatal("a present config must report as present")
	}
	if Exists(t.TempDir()) {
		t.Fatal("a directory is not a config file")
	}
}

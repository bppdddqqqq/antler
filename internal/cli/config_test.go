package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// `antler config --init` used to dump the merged effective view -- every
// project key, repo list and field override the active profile resolved --
// into a file a person might commit or paste into a ticket. The starter is
// now exactly the one thing no profile can supply: which organisation is
// active, so the file is safe to create without exposing anything else the
// profile resolved.
func TestConfigInitWritesOnlyTheDefaultOrganisation(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("ANTLER_CONFIG", cfgPath)
	t.Setenv("ANTLER_PROFILE_PATH", fixtureProfileDir(t, "example.json"))
	t.Setenv("ANTLER_PROJECT", "example-project")

	var out, errOut bytes.Buffer
	if code := Execute([]string{"config", "--init"}, &out, &errOut); code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errOut.String())
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("wrote invalid JSON: %v\n%s", err, raw)
	}
	if len(got) != 1 || got["defaultOrganisation"] != "example" {
		t.Fatalf("wrote %v, want exactly {\"defaultOrganisation\": \"example\"}", got)
	}
}

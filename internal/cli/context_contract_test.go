package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// TestTheShippedProfilesPinTheThreeDecidedContracts: which shipped sources pin
// a contract is read from the profiles themselves rather than spelled here --
// a shipped source's name is that organisation's configuration, not this
// test's. The count is pinned instead: there are three -- two Atlassian Cloud
// and the CI server, whose contract is the only way to select its adapter --
// and a fourth has to fail here and be justified. That is a fact about the
// shipped profiles, so it goes with them: withShippedProfiles installs them
// as the only profiles on the search path, and skips in a tree without them.
func TestTheShippedProfilesPinTheThreeDecidedContracts(t *testing.T) {
	withShippedProfiles(t, "")
	t.Setenv("ANTLER_PROFILE_PATH", "")
	declared := contractDeclarations(t)
	if len(declared) != 3 {
		t.Fatalf("%d shipped sources declare a contract, not the 3 that were decided: %v", len(declared), declared)
	}
}

// contractDeclarations is every source on the current search path whose
// profile pins it to a contract, read from the profile documents.
func contractDeclarations(t *testing.T) map[string]bool {
	t.Helper()
	docs, _, err := config.Discover()
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, d := range docs {
		for name, s := range d.Sources {
			if s.Contract != "" {
				out[name] = true
			}
		}
	}
	return out
}

// The contract a source resolves to, and whether it ASSERTED it, both reach
// the JSON: doctor.sh's version report has to tell "asserts nothing yet" from
// "asserts this and the server disagrees", and those send a reader to
// different places.
//
// Driven through Execute against the acme fixture profile, exactly like
// TestContextListJSONCarriesWhatTheSetupScriptsNeed. A golden rendered from
// the shipped profile would put a real host in this file, which the boundary
// scanner would rightly fire on.
func TestContextListJSONCarriesTheContractAndWhetherItIsPinned(t *testing.T) {
	profiles := t.TempDir()
	raw, err := os.ReadFile("../../tests/fixtures/context/acme-profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	// What is listed is the suite's profiles, which TestMain installed, plus
	// the acme fixture. Which of those sources pin a contract is read from
	// the same documents, so the pinned arm is graded against what the
	// profiles say rather than against a list kept here. The suite's
	// house-cloud-jira pins jira-cloud, which is what exercises pinned=true.
	declaresContract := contractDeclarations(t)
	if len(declaresContract) == 0 {
		t.Fatal("no listed source pins a contract; the pinned=true arm would go unexercised")
	}

	var out, errOut bytes.Buffer
	Execute([]string{"context", "--list", "--json"}, &out, &errOut)
	if errOut.Len() > 0 {
		t.Fatalf("stderr: %s", errOut.String())
	}
	var doc struct {
		Sources []struct {
			Name     string `json:"name"`
			Kind     string `json:"kind"`
			Contract string `json:"contract"`
			Pinned   bool   `json:"pinned"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("parsing --json: %v\n%s", err, out.String())
	}
	if len(doc.Sources) == 0 {
		t.Fatal("no sources in the document; the fixture profile did not load")
	}
	// A kind this build implements must carry the contract it resolves to, so
	// doctor.sh has something to compare a probe against. A kind it does not
	// implement carries an empty one -- which is the honest answer, not a
	// failure: the fixture's github source arrives in phase 8, and until then
	// `antler context --list` must still LIST it rather than dropping the source
	// somebody is running the command to debug.
	// github joined in phase 8. The unimplemented arm is exercised by the acme
	// fixture's "gerrit" source, which is what that stand-in exists for.
	implemented := map[string]bool{
		"jira": true, "bitbucket": true, "confluence": true, "gitlab": true, "github": true,
	}
	sawImplemented, sawUnimplemented, sawPinned := 0, 0, 0
	for _, s := range doc.Sources {
		if implemented[s.Kind] {
			sawImplemented++
			if s.Contract == "" {
				t.Errorf("source %q (kind %q) carries no contract; doctor.sh cannot report a version without one", s.Name, s.Kind)
			}
		} else {
			sawUnimplemented++
			if s.Contract != "" {
				t.Errorf("source %q is kind %q, which no contract serves, yet it reports contract %q",
					s.Name, s.Kind, s.Contract)
			}
		}
		// Pinned iff the source declared a contract. The acme fixture
		// declares none; the suite's house-cloud declares one, because an
		// Atlassian Cloud source IS Cloud and nothing can derive that from a
		// hostname without guessing.
		if s.Pinned {
			sawPinned++
		}
		if s.Pinned != (s.Contract != "" && declaresContract[s.Name]) {
			t.Errorf("source %q: pinned = %v, contract = %q", s.Name, s.Pinned, s.Contract)
		}
	}
	// Both arms must actually have been exercised, or this test is asserting
	// half of what it claims.
	if sawImplemented == 0 || sawUnimplemented == 0 || sawPinned == 0 {
		t.Fatalf("fixture exercised %d implemented, %d unimplemented and %d pinned sources; all three arms are needed",
			sawImplemented, sawUnimplemented, sawPinned)
	}
}

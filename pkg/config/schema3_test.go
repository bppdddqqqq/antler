package config

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// TestASchemaTwoProfileLoadsUnpinned is D11's guarantee from the reader's end:
// a schema-2 document keeps loading, and its sources come back asserting
// nothing. An installed checkout has schema-2 profiles, and there is no
// migration to run -- the zero value IS the unpinned answer.
func TestASchemaTwoProfileLoadsUnpinned(t *testing.T) {
	raw := []byte(`{"schema":2,"name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k"}}}`)
	d, err := parseDocument(raw, "test")
	if err != nil {
		t.Fatalf("schema 2 must still load: %v", err)
	}
	s := d.Sources["s"]
	if s.Contract != "" || s.Version != "" {
		t.Errorf("schema 2 source came back pinned: contract=%q version=%q", s.Contract, s.Version)
	}
}

func TestASchemaThreeProfileCarriesContractAndVersion(t *testing.T) {
	raw := []byte(`{"schema":3,"name":"p","sources":{"s":{"kind":"jira","host":"h.invalid","credentialKey":"k","contract":"jira-dc-11","version":"11.2.1"}}}`)
	d, err := parseDocument(raw, "test")
	if err != nil {
		t.Fatalf("schema 3 must load: %v", err)
	}
	s := d.Sources["s"]
	if s.Contract != "jira-dc-11" || s.Version != "11.2.1" {
		t.Errorf("contract=%q version=%q, want jira-dc-11/11.2.1", s.Contract, s.Version)
	}
}

func TestAnUnsupportedSchemaIsRefusedNamingWhatIsSupported(t *testing.T) {
	// Both spellings of a newer major are refused the same way.
	for _, doc := range []string{`{"schema":"4.0","name":"p"}`, `{"schema":4,"name":"p"}`} {
		_, err := parseDocument([]byte(doc), "test")
		if err == nil {
			t.Fatalf("%s: an unsupported schema must be refused", doc)
		}
		if !strings.Contains(err.Error(), "reads up to "+CurrentSchema.String()) {
			t.Errorf("refusal %q does not say which schemas are supported", err)
		}
		// A profile is installed configuration and can come from a newer
		// antler (#258): the refusal says which side is behind.
		if !strings.Contains(err.Error(), "update antler") {
			t.Errorf("refusal %q does not say the profile is newer than this antler", err)
		}
	}
	_, err := parseDocument([]byte(`{"schema":1,"name":"p"}`), "test")
	if err == nil || !strings.Contains(err.Error(), "reads schema 2 to "+CurrentSchema.String()) {
		t.Errorf("an old schema's refusal does not name what is read: %v", err)
	}
	if err != nil && strings.Contains(err.Error(), "update antler") {
		t.Errorf("an OLD schema is not a newer antler's: %v", err)
	}
}

// TestTheContractReachesTheTarget pins that Source.Target() carries Contract.
// Source.Target() exists precisely because four call sites built that literal
// by hand and a fifth field is one that gets forgotten in one of them.
//
// Version is deliberately NOT carried: it drives nothing, and a field on
// Target is a field something will eventually branch on.
func TestTheContractReachesTheTargetAndTheVersionDoesNot(t *testing.T) {
	tg := Source{Name: "s", Kind: "jira", Host: "h.invalid", CredentialKey: "k",
		Contract: "jira-cloud", Version: "11.2.1"}.Target()
	if tg.Contract != "jira-cloud" {
		t.Errorf("Target.Contract = %q, want jira-cloud", tg.Contract)
	}
	// If a Version field ever appears on Target, something is about to branch
	// on it -- which is the one thing D2 says a version must never do.
	if strings.Contains(structFields(tg), "Version") {
		t.Error("Target grew a Version field; behaviour must never come from a version")
	}
}

// TestNoShippedProfileClaimsAServerVersion is D11 enforced rather than
// intended, and it enforces the half that needs enforcing.
//
// A VERSION asserts which release a server runs. Nobody knows that without
// asking the server, so a plausible-looking number in a profile would have
// every downstream check grading against something nobody measured. That is
// the move this design must not make.
//
// A CONTRACT asserts which deployment a source is, which the operator who
// configured it knows for certain and nothing else can derive. Declaring it is
// the point of the field -- the alternative is guessing from a hostname, which
// breaks on a custom domain and on a vanity host, in opposite directions. So a
// contract is allowed here; a version is not.
func TestNoShippedProfileClaimsAServerVersion(t *testing.T) {
	// The checkout's profiles, not Discover(): with nothing embedded,
	// Discover reads the developer's own profile directory, which is not
	// what a "shipped" check is about and differs on every machine.
	docs := shippedProfiles(t)
	checked := 0
	for _, d := range docs {
		for name, s := range d.Sources {
			checked++
			if s.Version != "" {
				t.Errorf("profile %s source %q claims version %q; nobody measured it, and every "+
					"downstream check would grade against it (D11)", d.Name, name, s.Version)
			}
			// A declared contract must at least be one this build knows, or
			// every command against that source refuses.
			if s.Contract != "" && !knownContractID(s.Contract) {
				t.Errorf("profile %s source %q declares contract %q, which no contract id matches",
					d.Name, name, s.Contract)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no sources checked; this test would assert nothing")
	}
}

// structFields is a tiny reflection helper so the Target assertion above reads
// as a property rather than as a hardcoded field list.
func structFields(v any) string {
	return regexp.MustCompile(`\s+`).ReplaceAllString(
		strings.Join(fieldNames(v), " "), " ")
}

func fieldNames(v any) []string {
	rt := reflect.TypeOf(v)
	out := make([]string, 0, rt.NumField())
	for i := 0; i < rt.NumField(); i++ {
		out = append(out, rt.Field(i).Name)
	}
	return out
}

// knownContractID mirrors the ids internal/cli's contract table carries.
// Duplicated deliberately: pkg/config sits BELOW internal/cli and must
// not import it, and a profile naming a contract nobody implements is a defect
// worth catching here rather than at the first command that uses the source.
// TestTheContractIdsHereMatchTheRegistry in internal/cli fails if the two
// lists drift.
func knownContractID(id string) bool {
	for _, known := range []string{
		"jira-dc-11", "jira-cloud",
		"bitbucket-dc-10", "bitbucket-cloud",
		"confluence-dc-10", "confluence-cloud",
		"gitlab-saas-v4", "github-saas-v3", "github-actions-saas-v3", "jenkins-2",
	} {
		if id == known {
			return true
		}
	}
	return false
}

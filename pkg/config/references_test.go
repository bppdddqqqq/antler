package config

import (
	"strings"
	"testing"
)

func refDoc(t *testing.T, origin, raw string) *Document {
	t.Helper()
	d, err := ParseProfile([]byte(raw), origin)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// refParent is an installed profile declaring organisation "parent" over a
// source of its own.
const refParent = `{"schema": "3.2", "name": "parent",
  "sources": {"parent-jira": {"kind": "jira", "host": "jira.parent.example", "credentialKey": "parent-jira-pat"}},
  "organisations": {"parent": {"roles": {"issues": "parent-jira"}}}}`

// Phase 4 ruling 6: at install a broken lineage is a hard refusal, one line
// per organisation of the profile's, naming the chain; an extends naming an
// installed organisation is fine.
func TestUnresolvedReferencesRefusesABrokenLineage(t *testing.T) {
	parent := refDoc(t, "/i/parent.json", refParent)

	ok := refDoc(t, "/i/child.json", `{"schema": "3.2", "name": "child",
  "organisations": {"child": {"extends": "parent"}}}`)
	if bad := UnresolvedReferences(ok, []*Document{parent}); len(bad) != 0 {
		t.Fatalf("extending an installed organisation is refused: %q", bad)
	}

	nobody := refDoc(t, "/i/child.json", `{"schema": "3.2", "name": "child",
  "organisations": {"child": {"extends": "nobody"}}}`)
	bad := UnresolvedReferences(nobody, []*Document{parent})
	if len(bad) != 1 || !strings.HasPrefix(bad[0], `organisation "child" extends "nobody", which no profile declares`) ||
		strings.Count(bad[0], "does not resolve") != 1 ||
		!strings.HasSuffix(bad[0], "; install the profile or pack declaring it first") {
		t.Fatalf("an extends naming nothing installed = %q", bad)
	}

	// A cycle split over the profile and an installed one.
	other := refDoc(t, "/i/other.json", `{"schema": "3.2", "name": "other",
  "organisations": {"b": {"extends": "a"}}}`)
	cyc := refDoc(t, "/i/cyc.json", `{"schema": "3.2", "name": "cyc",
  "organisations": {"a": {"extends": "b"}}}`)
	bad = UnresolvedReferences(cyc, []*Document{other})
	if len(bad) != 1 || !strings.Contains(bad[0], `organisations "a", "b" extend each other (a -> b -> a)`) ||
		strings.Contains(bad[0], "install the profile") {
		t.Fatalf("a cycle with an installed document = %q", bad)
	}

	// A chain past four ancestors.
	chain := refDoc(t, "/i/chain.json", `{"schema": "3.2", "name": "chain",
  "sources": {"s": {"kind": "jira", "host": "jira.chain.example", "credentialKey": "chain-pat"}},
  "organisations": {"e": {"roles": {"issues": "s"}}, "d": {"extends": "e"}, "c": {"extends": "d"}, "b": {"extends": "c"}, "a": {"extends": "b"}}}`)
	long := refDoc(t, "/i/t.json", `{"schema": "3.2", "name": "t",
  "organisations": {"t": {"extends": "a"}}}`)
	bad = UnresolvedReferences(long, []*Document{chain})
	if len(bad) != 1 || !strings.Contains(bad[0], "(t -> a -> b -> c -> d -> e)") {
		t.Fatalf("a chain past the limit = %q", bad)
	}

	// The profile itself among others (a pack validates each of its documents
	// against a universe holding it) is the same answer, not a clash with
	// itself.
	if bad := UnresolvedReferences(ok, []*Document{ok, parent}); len(bad) != 0 {
		t.Fatalf("the document among others = %q", bad)
	}
}

// Carried from Task 2's review: an overlay declares nothing, so it is not an
// organisation a project may belong to.
func TestUnresolvedReferencesDoesNotCountAnOverlayAsAnOrganisation(t *testing.T) {
	overlay := refDoc(t, "/i/fields.json", `{"schema": "3.2", "name": "fields",
  "organisations": {"ghost": {"defaults": {"jira": {"project": "G"}}}}}`)
	d := refDoc(t, "/i/p.json", `{"schema": "3.2", "name": "p",
  "projects": {"web": {"organisation": "ghost"}}}`)
	bad := UnresolvedReferences(d, []*Document{overlay})
	if len(bad) != 1 || !strings.Contains(bad[0], `project "web" belongs to organisation "ghost", which no profile declares`) {
		t.Fatalf("a project bound to an overlay-only organisation = %q", bad)
	}
}

// A cycle inside one profile is one root cause, so one line.
func TestUnresolvedReferencesSaysAnInDocumentCycleOnce(t *testing.T) {
	cyc := refDoc(t, "/i/cyc.json", `{"schema": "3.2", "name": "cyc",
  "organisations": {"a": {"extends": "b"}, "b": {"extends": "a"}}}`)
	bad := UnresolvedReferences(cyc, nil)
	if len(bad) != 1 || bad[0] != `organisations "a", "b" extend each other (a -> b -> a); none of them resolves` {
		t.Fatalf("an in-document cycle = %q", bad)
	}
}

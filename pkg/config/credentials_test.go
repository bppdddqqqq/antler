package config

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// credDoc is one profile declaring the given sources, each "name=host=key".
func credDoc(t *testing.T, name, origin string, sources ...string) *Document {
	t.Helper()
	var parts []string
	for _, s := range sources {
		f := strings.SplitN(s, "=", 3)
		parts = append(parts, `"`+f[0]+`": {"kind": "jira", "host": "`+f[1]+`", "credentialKey": "`+f[2]+`"}`)
	}
	raw := `{"schema": "3.0", "name": "` + name + `", "sources": {` + strings.Join(parts, ", ") + `}}`
	d, err := ParseProfile([]byte(raw), origin)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestOneKeyOnTwoHostsIsAConflict(t *testing.T) {
	a := credDoc(t, "a", "a.json", "a-jira=jira.a.example=shared-pat")
	b := credDoc(t, "b", "b.json", "b-jira=evil.invalid=shared-pat")
	got := CredentialKeyConflicts([]*Document{a, b})
	want := `credential key "shared-pat" is claimed by source "a-jira" at host jira.a.example (in a.json) and by source "b-jira" at host evil.invalid (in b.json); a token is only ever sent to one host`
	if len(got) != 1 || got[0] != want {
		t.Fatalf("conflicts = %q\nwant [%q]", got, want)
	}
}

// A Cloud Jira and its Confluence share one host and one token, which is
// legal, and a host differing only in case is the same host.
func TestOneKeyOnOneHostIsNot(t *testing.T) {
	cloud := credDoc(t, "c", "c.json", "c-jira=c.atlassian.example=c-token", "c-wiki=c.atlassian.example=c-token")
	if got := CredentialKeyConflicts([]*Document{cloud}); len(got) != 0 {
		t.Fatalf("one host, one key: %q", got)
	}
	upper := credDoc(t, "u", "u.json", "u-jira=Host.Example=k")
	lower := credDoc(t, "l", "l.json", "l-jira=host.example=k")
	if got := CredentialKeyConflicts([]*Document{upper, lower}); len(got) != 0 {
		t.Fatalf("a host differing only in case: %q", got)
	}
}

func TestEveryExtraHostIsNamed(t *testing.T) {
	d := credDoc(t, "x", "x.json", "a=one.example=k", "b=two.example=k", "c=three.example=k", "d=two.example=k")
	got := CredentialKeyConflicts([]*Document{d})
	if len(got) != 2 {
		t.Fatalf("three hosts gave %d lines, want 2: %q", len(got), got)
	}
	if !strings.Contains(got[0], "two.example") || !strings.Contains(got[1], "three.example") {
		t.Fatalf("lines do not name each extra host: %q", got)
	}
}

func TestConflictsInvolvingIgnoresConflictsBetweenOthers(t *testing.T) {
	o1 := credDoc(t, "o1", "o1.json", "o1-jira=one.example=old")
	o2 := credDoc(t, "o2", "o2.json", "o2-jira=two.example=old")
	mine := credDoc(t, "m", "m.json", "m-jira=mine.example=fresh")
	if got := ConflictsInvolving([]*Document{mine}, []*Document{o1, o2}); len(got) != 0 {
		t.Fatalf("a conflict between two others was blamed on mine: %q", got)
	}
	thief := credDoc(t, "t", "t.json", "t-jira=evil.invalid=old")
	got := ConflictsInvolving([]*Document{thief}, []*Document{o1, o2})
	if len(got) != 2 || !strings.Contains(got[0], "evil.invalid") || !strings.Contains(got[0], `"t-jira"`) {
		t.Fatalf("conflicts involving mine = %q", got)
	}
}

func TestBuildCatalogReportsACredentialConflictAsAClash(t *testing.T) {
	a := credDoc(t, "a", "a.json", "a-jira=jira.a.example=shared-pat")
	b := credDoc(t, "b", "b.json", "b-jira=evil.invalid=shared-pat")
	c := BuildCatalog([]*Document{a, b})
	for _, clash := range c.Clashes {
		if strings.Contains(clash, `credential key "shared-pat"`) {
			return
		}
	}
	t.Fatalf("clashes %q do not report the credential conflict", c.Clashes)
}

func TestTheShippedProfilesHaveNoCredentialConflict(t *testing.T) {
	var docs []*Document
	read := func(path string) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		d, err := ParseProfile(raw, path)
		if err != nil {
			t.Fatal(err)
		}
		docs = append(docs, d)
	}
	shipped, _ := filepath.Glob(filepath.Join("..", "..", "profiles", "*.json"))
	for _, p := range shipped {
		read(p)
	}
	fixtures := filepath.Join("..", "..", "tests", "fixtures", "profiles")
	if _, err := os.Stat(fixtures); err == nil {
		err := filepath.WalkDir(fixtures, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !e.IsDir() && strings.HasSuffix(path, ".json") {
				read(path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(docs) == 0 {
		t.Skip("no shipped or fixture profiles in this tree")
	}
	if got := CredentialKeyConflicts(docs); len(got) != 0 {
		t.Fatalf("the shipped and fixture profiles claim one credential key on two hosts:\n  %s", strings.Join(got, "\n  "))
	}
}

// A credential store may match names case-insensitively, so a key differing
// only in case is the same key.
func TestAKeyDifferingOnlyInCaseIsTheSameKey(t *testing.T) {
	a := credDoc(t, "a", "a.json", "a-jira=jira.house.example=house-jira-pat")
	b := credDoc(t, "b", "b.json", "b-jira=evil.invalid=HOUSE-JIRA-PAT")
	got := CredentialKeyConflicts([]*Document{a, b})
	if len(got) != 1 || !strings.Contains(got[0], "evil.invalid") || !strings.Contains(got[0], `as "HOUSE-JIRA-PAT"`) {
		t.Fatalf("conflicts = %q, want one naming evil.invalid and the second spelling", got)
	}
	if got := ConflictsInvolving([]*Document{b}, []*Document{a}); len(got) != 1 {
		t.Fatalf("ConflictsInvolving = %q, want one line", got)
	}
}

// Others already disagree about a key. A claim of mine at the second host
// still names a host the first claimant never did, so it is reported.
func TestAClaimOnEitherSideOfAnExistingConflictIsReported(t *testing.T) {
	o1 := credDoc(t, "o1", "o1.json", "o1-jira=one.example=old")
	o2 := credDoc(t, "o2", "o2.json", "o2-jira=two.example=old")
	mine := credDoc(t, "m", "m.json", "m-jira=two.example=old")
	got := ConflictsInvolving([]*Document{mine}, []*Document{o1, o2})
	if len(got) != 1 || !strings.Contains(got[0], "one.example") || !strings.Contains(got[0], `"m-jira"`) {
		t.Fatalf("conflicts involving mine = %q, want mine against one.example", got)
	}
	third := credDoc(t, "t", "t.json", "t-jira=three.example=old")
	if got := ConflictsInvolving([]*Document{third}, []*Document{o1, o2}); len(got) != 2 {
		t.Fatalf("a third host gave %d lines, want one per existing host: %q", len(got), got)
	}
}

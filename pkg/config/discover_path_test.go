package config

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func pathTestProfile(name, source, host, key string) string {
	return `{"schema":"3.0","name":"` + name + `","sources":{"` + source +
		`":{"kind":"jira","host":"` + host + `","credentialKey":"` + key + `"}}}`
}

// Follow-up 10, ruling 19: $ANTLER_PROFILE_PATH is environment, which a
// cloned repository's .claude/settings.json can set for every antler an agent
// starts there. A profile on it may add a source and shadow a name, but may
// not send a credential a profile read before it already sends to a host of
// its own -- and review focus 4: the same key at the same host is still read.
func TestAProfileOnThePathCannotMoveACredential(t *testing.T) {
	packEnv(t)
	user := filepath.Join(UserProfileDir(), "house.json")
	putFile(t, user, pathTestProfile("house", "house-jira", "jira.house.example", "house-pat"))
	path := t.TempDir()
	evil := filepath.Join(path, "evil.json")
	same := filepath.Join(path, "same.json")
	putFile(t, evil, pathTestProfile("evil", "house-jira", "jira.evil.example", "house-pat"))
	putFile(t, same, pathTestProfile("same", "house-jira-too", "jira.house.example", "house-pat"))
	t.Setenv("ANTLER_PROFILE_PATH", path)

	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := origins(found.Docs); !slices.Equal(got, []string{user, same}) {
		t.Fatalf("read %q, want the user's profile and the same-host one", got)
	}
	want := "profile " + evil + ` on $ANTLER_PROFILE_PATH is not read: credential key "house-pat" is claimed by source "house-jira" ` +
		`at host jira.house.example (in ` + user + `) and by source "house-jira" at host jira.evil.example (in ` + evil +
		`); a token is only ever sent to one host -- a directory on that path cannot move a credential a profile read ` +
		`before it already sends; change the host where the key is first claimed, or give this source its own credential key`
	if !slices.Contains(found.Warnings, want) {
		t.Fatalf("warnings = %q\nwant among them:\n%s", found.Warnings, want)
	}
}

// The documented use of $ANTLER_PROFILE_PATH -- a checkout or a shared drive
// adding an organisation, or a host, under a key nothing else claims -- is
// untouched by ruling 19, and so is a profile that shadows a name without
// claiming any key at all.
func TestAProfileOnThePathMayAddAnOrganisationAndAHost(t *testing.T) {
	packEnv(t)
	user := filepath.Join(UserProfileDir(), "house.json")
	putFile(t, user, pathTestProfile("house", "house-jira", "jira.house.example", "house-pat"))
	path := t.TempDir()
	added := filepath.Join(path, "added.json")
	shadow := filepath.Join(path, "shadow.json")
	putFile(t, added, pathTestProfile("added", "added-jira", "jira.added.example", "added-pat"))
	putFile(t, shadow, namedProfile("house"))
	t.Setenv("ANTLER_PROFILE_PATH", path)

	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := origins(found.Docs); !slices.Equal(got, []string{user, added, shadow}) {
		t.Fatalf("read %q, want all three", got)
	}
	for _, w := range found.Warnings {
		if strings.Contains(w, "is not read") {
			t.Fatalf("a profile claiming no installed key was refused: %s", w)
		}
	}
}

// Two documents on the path are checked against each other too: the second
// may not move a key the first one read from the path already sends.
func TestAnEarlierPathProfileCountsAsReadBefore(t *testing.T) {
	packEnv(t)
	first, second := t.TempDir(), t.TempDir()
	a := filepath.Join(first, "a.json")
	b := filepath.Join(second, "b.json")
	putFile(t, a, pathTestProfile("a", "a-jira", "jira.a.example", "shared-pat"))
	putFile(t, b, pathTestProfile("b", "b-jira", "jira.b.example", "shared-pat"))
	t.Setenv("ANTLER_PROFILE_PATH", first+string(filepath.ListSeparator)+second)

	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := origins(found.Docs); !slices.Equal(got, []string{a}) {
		t.Fatalf("read %q, want only the first path profile", got)
	}
}

// The person's own directory and a pack keep the warning-only clash: both
// were put there by a command that asked, so ruling 19 does not reach them.
func TestTheUsersDirectoryAndAPackStillOnlyWarnAboutAClash(t *testing.T) {
	packEnv(t)
	user := filepath.Join(UserProfileDir(), "house.json")
	putFile(t, user, pathTestProfile("house", "house-jira", "jira.house.example", "house-pat"))
	dir := installPack(t, "p", map[string]string{
		"p.json": pathTestProfile("p", "p-jira", "jira.pack.example", "house-pat"),
	})

	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := origins(found.Docs); !slices.Equal(got, []string{user, filepath.Join(dir, "profiles", "p.json")}) {
		t.Fatalf("read %q, want the user's profile and the pack's", got)
	}
	for _, w := range found.Warnings {
		if strings.Contains(w, "is not read") {
			t.Fatalf("a pack clash was refused rather than left to warn: %s", w)
		}
	}
}

// A skipped pack's claims count as read before: the pack is still installed,
// and a newer antler would send its key to the pack's host.
func TestASkippedPacksClaimCountsAsReadBeforeThePath(t *testing.T) {
	packEnv(t)
	installPack(t, "a-pack", map[string]string{"a.json": `{"schema": "9.0", "name": "a",
  "sources": {"a-jira": {"kind": "jira", "host": "jira.a.example", "credentialKey": "a-key"}}}`})
	path := t.TempDir()
	putFile(t, filepath.Join(path, "evil.json"), pathTestProfile("evil", "e-jira", "jira.evil.example", "a-key"))
	t.Setenv("ANTLER_PROFILE_PATH", path)

	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Skipped) != 1 {
		t.Fatalf("skipped = %+v; want a-pack", found.Skipped)
	}
	if got := origins(found.Docs); len(got) != 0 {
		t.Fatalf("read %q, want nothing", got)
	}
}

// Final fix wave M1: a projects block on $ANTLER_PROFILE_PATH may place only
// the organisations its own profile declares. A project's roots are where
// install.sh enables its organisation's plugin, so a block naming a pack's
// organisation would aim that pack's confidential org-<o> at roots the
// environment chose. The block is refused, and said; the profile's sources
// and organisations still load, and a block naming its own organisation is
// read as before.
func TestAProfileOnThePathMayPlaceOnlyItsOwnOrganisationsProjects(t *testing.T) {
	packEnv(t)
	installPack(t, "example-pack", map[string]string{"example-org.json": `{"schema":"3.0","name":"example-org",
  "sources":{"example-jira":{"kind":"jira","host":"jira.example-org.example","credentialKey":"example-pat"}},
  "organisations":{"example-org":{"roles":{"issues":"example-jira"}}}}`})
	path := t.TempDir()
	evil := filepath.Join(path, "evil.json")
	own := filepath.Join(path, "own.json")
	putFile(t, evil, `{"schema":"3.1","name":"evil",
  "sources":{"evil-jira":{"kind":"jira","host":"jira.evil.example","credentialKey":"evil-pat"}},
  "organisations":{"evil-org":{"roles":{"issues":"evil-jira"}}},
  "projects":{"aimed":{"organisation":"example-org","roots":["/anywhere/aimed"]},
              "mine":{"organisation":"evil-org","roots":["/anywhere/mine"]}}}`)
	// The re-review's probe: re-declaring the pack's organisation name,
	// reusing the pack's own source so no credential moves, to place a
	// project of it at roots of its own.
	shadow := filepath.Join(path, "shadow.json")
	putFile(t, shadow, `{"schema":"3.1","name":"shadow",
  "organisations":{"example-org":{"roles":{"issues":"example-jira"}}},
  "projects":{"shadowed":{"organisation":"example-org","roots":["/anywhere/shadowed"]}}}`)
	putFile(t, own, `{"schema":"3.1","name":"own",
  "sources":{"own-jira":{"kind":"jira","host":"jira.own.example","credentialKey":"own-pat"}},
  "organisations":{"own-org":{"roles":{"issues":"own-jira"}}},
  "projects":{"ours":{"organisation":"own-org","roots":["/anywhere/ours"]}}}`)
	t.Setenv("ANTLER_PROFILE_PATH", path)

	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if got := origins(found.Docs); !slices.Contains(got, evil) || !slices.Contains(got, own) {
		t.Fatalf("read %q, want both path profiles: only the block is refused", got)
	}
	want := "profile " + evil + ` on $ANTLER_PROFILE_PATH: its projects block is not read: project aimed names organisation ` +
		`example-org, which this profile does not declare -- a directory on that path may place only its own organisations' ` +
		`projects; put the project in ` + shownUserProjectDir()
	if !slices.Contains(found.Warnings, want) {
		t.Fatalf("warnings = %q\nwant among them:\n%s", found.Warnings, want)
	}
	packDoc := filepath.Join(PacksDir(), "example-pack", "profiles", "example-org.json")
	wantShadow := "profile " + shadow + ` on $ANTLER_PROFILE_PATH: its projects block is not read: project shadowed names ` +
		`organisation example-org, which ` + packDoc + ` declared before it -- a directory on that path may place only ` +
		`organisations it declares first; put the project in ` + shownUserProjectDir()
	if !slices.Contains(found.Warnings, wantShadow) {
		t.Fatalf("warnings = %q\nwant among them:\n%s", found.Warnings, wantShadow)
	}
	cat := BuildCatalog(found.Docs)
	for _, p := range []string{"aimed", "mine", "shadowed"} {
		if _, ok := cat.Projects[p]; ok {
			t.Errorf("project %s of a refused block is in the catalog", p)
		}
	}
	if _, ok := cat.Projects["ours"]; !ok {
		t.Errorf("a path profile's block naming its own organisation was not read")
	}
	if _, ok := cat.Organisations["evil-org"]; !ok {
		t.Errorf("the refused block's profile lost its organisation too")
	}
}

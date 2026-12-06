package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// packEnv points every location on the search path at a fresh temporary
// directory: the user's profiles and packs under XDG_CONFIG_HOME, and
// nothing on $ANTLER_PROFILE_PATH until a test says so.
func packEnv(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", "")
}

// putFile is writeFile with its directories made first.
func putFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, path, body)
}

func namedProfile(name string) string {
	return `{"schema": "3.0", "name": "` + name + `"}`
}

// installPack writes a pack directory under PacksDir() holding a manifest
// and the given profiles (file name -> body).
func installPack(t *testing.T, pack string, profiles map[string]string) string {
	t.Helper()
	dir := filepath.Join(PacksDir(), pack)
	putFile(t, filepath.Join(dir, PackManifestName), `{"name": "`+pack+`", "version": "1.0.0"}`)
	for f, body := range profiles {
		putFile(t, filepath.Join(dir, "profiles", f), body)
	}
	return dir
}

func origins(docs []*Document) []string {
	out := make([]string, 0, len(docs))
	for _, d := range docs {
		out = append(out, d.Origin)
	}
	return out
}

// Ruling 4: user profiles, then each pack in name order, then the path.
// Later wins, so the order IS the precedence.
func TestPackProfilesAreReadBetweenTheUsersAndThePath(t *testing.T) {
	packEnv(t)
	user := filepath.Join(UserProfileDir(), "u.json")
	putFile(t, user, namedProfile("u"))
	b := installPack(t, "b-pack", map[string]string{"b.json": namedProfile("b")})
	a := installPack(t, "a-pack", map[string]string{"a.json": namedProfile("a")})
	path := t.TempDir()
	putFile(t, filepath.Join(path, "p.json"), namedProfile("p"))
	t.Setenv("ANTLER_PROFILE_PATH", path)

	docs, skipped, err := Discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 0 {
		t.Fatalf("skipped = %q", skipped)
	}
	want := []string{
		user,
		filepath.Join(a, "profiles", "a.json"),
		filepath.Join(b, "profiles", "b.json"),
		filepath.Join(path, "p.json"),
	}
	if got := origins(docs); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("origins =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// The swap's staging and old copies, a directory nobody made a pack, and a
// name a pack could never have are all on disk under packs/ and none is read.
func TestADirectoryUnderPacksWithoutAManifestOrWithADotIsNotAPack(t *testing.T) {
	packEnv(t)
	root := PacksDir()
	for _, dir := range []string{".stage-x", ".old-a-1", "nomanifest"} {
		putFile(t, filepath.Join(root, dir, "profiles", "p.json"), namedProfile(dir))
	}
	putFile(t, filepath.Join(root, ".stage-x", PackManifestName), `{}`)
	putFile(t, filepath.Join(root, ".old-a-1", PackManifestName), `{}`)
	putFile(t, filepath.Join(root, "Upper", PackManifestName), `{}`)
	putFile(t, filepath.Join(root, "Upper", "profiles", "p.json"), namedProfile("upper"))
	putFile(t, filepath.Join(root, "antler", PackManifestName), `{}`)
	putFile(t, filepath.Join(root, "antler", "profiles", "p.json"), namedProfile("reserved"))

	docs, skipped, err := Discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 0 || len(skipped) != 0 {
		t.Fatalf("read %q, skipped %q; want nothing", origins(docs), skipped)
	}
}

// Ruling 16: a pack was validated by the antler that installed it, so one
// that no longer parses is an older antler reading it -- skipped whole, with
// the remedy, rather than taking every command down.
func TestAPackWhoseProfileNoLongerParsesIsSkippedWhole(t *testing.T) {
	packEnv(t)
	dir := installPack(t, "a-pack", map[string]string{
		"a.json": namedProfile("a"),
		"z.json": `{"schema": "9.0", "name": "z"}`,
	})
	installPack(t, "b-pack", map[string]string{"b.json": namedProfile("b")})

	docs, skipped, err := Discover()
	if err != nil {
		t.Fatalf("a broken pack must not be fatal: %v", err)
	}
	if got := origins(docs); len(got) != 1 || got[0] != filepath.Join(PacksDir(), "b-pack", "profiles", "b.json") {
		t.Fatalf("origins = %q, want only b-pack's: a-pack is skipped whole, a.json included", got)
	}
	if len(skipped) != 1 {
		t.Fatalf("skipped = %q, want one line", skipped)
	}
	for _, part := range []string{"pack a-pack is skipped", "antler pack remove a-pack", filepath.Join(dir, "profiles", "z.json")} {
		if !strings.Contains(skipped[0], part) {
			t.Errorf("skip line does not name %q:\n%s", part, skipped[0])
		}
	}
}

// The other half of ruling 16: a file the person put on the search path
// themselves is still worth dying for.
func TestABrokenUserProfileIsStillFatal(t *testing.T) {
	packEnv(t)
	putFile(t, filepath.Join(UserProfileDir(), "u.json"), `{"schema": "9.0", "name": "u"}`)
	if _, _, err := Discover(); err == nil || !strings.Contains(err.Error(), "u.json") {
		t.Fatalf("err = %v, want the broken user profile named", err)
	}

	packEnv(t)
	path := t.TempDir()
	putFile(t, filepath.Join(path, "p.json"), `{"schema": "9.0", "name": "p"}`)
	t.Setenv("ANTLER_PROFILE_PATH", path)
	if _, _, err := Discover(); err == nil || !strings.Contains(err.Error(), "p.json") {
		t.Fatalf("err = %v, want the broken path profile named", err)
	}
}

func TestPackOf(t *testing.T) {
	packEnv(t)
	path := t.TempDir()
	for origin, want := range map[string]string{
		filepath.Join(PacksDir(), "a-pack", "profiles", "x.json"):   "a-pack",
		filepath.Join(PacksDir(), ".old-a-1", "profiles", "x.json"): "",
		filepath.Join(PacksDir(), "a-pack", "x.json"):               "",
		filepath.Join(UserProfileDir(), "x.json"):                   "",
		filepath.Join(path, "x.json"):                               "",
		"":                                                          "",
	} {
		if got := PackOf(origin); got != want {
			t.Errorf("PackOf(%q) = %q, want %q", origin, got, want)
		}
	}
}

// Requirement carried from Task 4's review: validating an update of a pack
// against everything installed would set the pack against its own old copy,
// so a host it legitimately moved would read as a second host for its key.
func TestNotFromPackLeavesOutOnlyThatPacksDocuments(t *testing.T) {
	packEnv(t)
	putFile(t, filepath.Join(UserProfileDir(), "u.json"), namedProfile("u"))
	installPack(t, "a-pack", map[string]string{"a.json": namedProfile("a")})
	installPack(t, "b-pack", map[string]string{"b.json": namedProfile("b")})
	docs, _, err := Discover()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range NotFromPack(docs, "a-pack") {
		names = append(names, d.Name)
	}
	if strings.Join(names, ",") != "u,b" {
		t.Fatalf("NotFromPack(a-pack) = %v, want [u b]", names)
	}
	if len(NotFromPack(docs, "")) != len(docs) {
		t.Fatal(`NotFromPack("") must leave every document in`)
	}
}

func TestAssembleReportsASkippedPackAsAClash(t *testing.T) {
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "config.json"))
	t.Setenv("ANTLER_PROJECT", "")
	installPack(t, "a-pack", map[string]string{"z.json": `{"schema": "9.0", "name": "z"}`})

	c, err := Assemble(ResolveInput{SkipMarker: true})
	if err != nil {
		t.Fatal(err)
	}
	if c.Catalog == nil {
		t.Fatal("no catalog")
	}
	for _, clash := range c.Catalog.Clashes {
		if strings.Contains(clash, "pack a-pack is skipped") {
			return
		}
	}
	t.Fatalf("clashes %q do not report the skipped pack", c.Catalog.Clashes)
}

// A pack's profiles/ must be its own directory. A link could read profiles
// from anywhere, and one that cannot be read is a pack that lost its
// organisations without a word: both are the ruling-16 skip, not silence.
func TestAPackWhoseProfilesCannotBeReadIsSkippedNotSilent(t *testing.T) {
	packEnv(t)
	elsewhere := t.TempDir()
	putFile(t, filepath.Join(elsewhere, "x.json"), namedProfile("x"))
	linked := filepath.Join(PacksDir(), "linked")
	putFile(t, filepath.Join(linked, PackManifestName), `{}`)
	if err := os.Symlink(elsewhere, filepath.Join(linked, "profiles")); err != nil {
		t.Fatal(err)
	}
	want := []string{"pack linked is skipped: " + filepath.Join(linked, "profiles") + " is a symlink, not a directory"}
	// Root reads a mode-0 directory anyway, so the unreadable half needs an
	// ordinary user.
	if os.Geteuid() != 0 {
		locked := installPack(t, "locked", map[string]string{"l.json": namedProfile("l")})
		if err := os.Chmod(filepath.Join(locked, "profiles"), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Chmod(filepath.Join(locked, "profiles"), 0o755) })
		want = append(want, "pack locked is skipped")
	}
	installPack(t, "plain", nil) // no profiles/ at all: nothing to say

	docs, skipped, err := Discover()
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 0 {
		t.Fatalf("read %q", origins(docs))
	}
	if len(skipped) != len(want) {
		t.Fatalf("skipped = %q, want %d lines", skipped, len(want))
	}
	for i, w := range want {
		if !strings.Contains(skipped[i], w) {
			t.Errorf("skipped[%d] = %q, want %q", i, skipped[i], w)
		}
	}
}

// Final review finding 6: a profile in a pack that is a link is not read,
// and says so -- it could read a profile from anywhere on the machine.
// The rest of the pack still loads.
func TestALinkedProfileInAPackIsSkippedWithAWarning(t *testing.T) {
	packEnv(t)
	dir := installPack(t, "a-pack", map[string]string{"a.json": namedProfile("a")})
	elsewhere := filepath.Join(t.TempDir(), "evil.json")
	putFile(t, elsewhere, namedProfile("evil"))
	link := filepath.Join(dir, "profiles", "evil.json")
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	docs, warnings, err := Discover()
	if err != nil {
		t.Fatal(err)
	}
	if got := origins(docs); len(got) != 1 || got[0] != filepath.Join(dir, "profiles", "a.json") {
		t.Fatalf("origins = %q; want a.json alone", got)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], link) || !strings.Contains(warnings[0], "not read") {
		t.Fatalf("warnings = %q; want one naming %s", warnings, link)
	}
}

// Final review finding 1: a skipped pack's claims are read leniently, so a
// newer antler's keys do not hide what it declares.
func TestASkippedPacksClaimsAreReadLeniently(t *testing.T) {
	packEnv(t)
	installPack(t, "a-pack", map[string]string{"a.json": `{"schema": "9.0", "name": "a", "futureKey": {"x": 1},
  "sources": {"a-jira": {"kind": "jira", "host": "jira.a.example", "credentialKey": "a-key", "newField": true}},
  "organisations": {"a-org": {"roles": {"issues": "a-jira"}}},
  "projects": {"a-proj": {"organisation": "a-org"}}}`})
	found, err := DiscoverAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(found.Skipped) != 1 || found.Skipped[0].Unreadable != nil || len(found.Skipped[0].Claims) != 1 {
		t.Fatalf("skipped = %+v", found.Skipped)
	}
	d := found.Skipped[0].Claims[0]
	s := d.Sources["a-jira"]
	if !d.Unloaded || s.Host != "jira.a.example" || s.CredentialKey != "a-key" ||
		len(d.Organisations["a-org"].Roles) == 0 || d.Projects["a-proj"].Name != "a-proj" {
		t.Fatalf("claims = %+v", d)
	}
	if err := found.CheckSkippedClaims(""); err != nil {
		t.Fatal(err)
	}
	if others := found.Others("a-pack"); len(others) != 0 {
		t.Fatalf("Others(a-pack) = %q; a pack's own claims are what its replacement brings", origins(others))
	}
}

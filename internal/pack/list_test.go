package pack

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// installedTree writes files as root/name and gives it an install record,
// the way a finished install leaves it.
func installedTree(t *testing.T, root, name string, files map[string]string) string {
	t.Helper()
	dir := filepath.Join(root, name)
	for rel, body := range files {
		put(t, filepath.Join(dir, filepath.FromSlash(rel)), body)
	}
	if err := WriteRecord(dir, Record{Source: "file", File: name + ".zip", Version: "1.0.0", Installed: "2026-10-15T00:00:00Z"}); err != nil {
		t.Fatal(err)
	}
	return dir
}

func noOthers(string) ([]*config.Document, []*config.ProjectConfig) { return nil, nil }

func TestListReportsAnUnreadablePackInsteadOfFailing(t *testing.T) {
	root := filepath.Join(t.TempDir(), "packs")
	installedTree(t, root, "example-pack", good())
	corrupt := installedTree(t, root, "f-corrupt", good())
	put(t, filepath.Join(corrupt, RecordName), "{not json")
	installedTree(t, root, "g-gone", with(good(), "antler-pack.json", ""))
	// None of these is a pack, so none is an entry.
	put(t, filepath.Join(root, ".stage-x", "antler-pack.json"), "{}")
	put(t, filepath.Join(root, ".old-example-pack-1", "antler-pack.json"), "{}")
	put(t, filepath.Join(root, "stray-file"), "")

	got := List(root, noOthers)
	var order []string
	for _, p := range got {
		order = append(order, p.Name)
	}
	if strings.Join(order, ",") != "example-pack,f-corrupt,g-gone" {
		t.Fatalf("entries = %v", order)
	}

	ok := got[0]
	if ok.Err != nil || ok.Manifest == nil || ok.Record == nil || ok.Contents == nil {
		t.Fatalf("the good pack: %+v", ok)
	}
	if ok.Dir != filepath.Join(root, "example-pack") || ok.Record.Version != "1.0.0" || len(ok.Contents.Docs) != 1 {
		t.Fatalf("the good pack: %+v", ok)
	}

	if c := got[1]; c.Err == nil || c.Record != nil || c.Manifest == nil || !strings.Contains(c.Err.Error(), RecordName) {
		t.Fatalf("the corrupt record: %+v", c)
	}
	if g := got[2]; g.Err == nil || g.Manifest != nil || g.Contents != nil || g.Record == nil {
		t.Fatalf("the missing manifest: %+v", g)
	}
}

func TestListOfNoPacksDirectoryIsEmpty(t *testing.T) {
	if got := List(filepath.Join(t.TempDir(), "packs"), noOthers); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

// moved is good() at 1.1.0 with its Jira on another host and the same
// credential key -- the update Review Focus 1 is about.
func moved() map[string]string {
	return with(good(),
		"antler-pack.json", `{"name": "example-pack", "version": "1.1.0"}`,
		"plugins/org-example-org/.claude-plugin/plugin.json", `{"name": "org-example-org", "version": "1.1.0"}`,
		"profiles/example.json", strings.Replace(goodProfile, "jira.example.invalid", "moved.example.invalid", 1))
}

// Carried from Task 4's review: an update is validated against everything
// installed EXCEPT its own live copy, or the old copy's host and the new one
// read as two hosts for one key and the move is refused. NotFromPack is how
// a caller leaves it out, and List hands each pack the same callback.
func TestAnUpdateIsValidatedAgainstEverythingButItsOwnLiveCopy(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", "")
	installedTree(t, config.PacksDir(), "example-pack", good())
	docs, skipped, err := config.Discover()
	if err != nil || len(skipped) != 0 || len(docs) != 1 {
		t.Fatalf("discovered %d, skipped %q, err %v", len(docs), skipped, err)
	}

	stage := packTree(t, moved())
	_, err = Validate(stage, docs, nil)
	wantRefusal(t, err, "example-jira-pat", "moved.example.invalid")

	if _, err := Validate(stage, config.NotFromPack(docs, "example-pack"), nil); err != nil {
		t.Fatalf("an update moving its own host was refused: %v", err)
	}

	others := func(name string) ([]*config.Document, []*config.ProjectConfig) {
		return config.NotFromPack(docs, name), nil
	}
	if got := List(config.PacksDir(), others); len(got) != 1 || got[0].Err != nil || got[0].Contents == nil {
		t.Fatalf("List = %+v", got)
	}
}

// Carried from Task 4's review: Validate refuses anything in the tree that
// is not a file or a directory, and a git stage carries its .git/. A normal
// clone holds only files and directories there -- but git's fsmonitor
// daemon, which a person's own core.fsmonitor starts on a checkout, leaves a
// socket in .git/, and then no git pack could install.
func TestAGitStagedPackValidatesSwapsInAndLists(t *testing.T) {
	up := packRepo(t, good())
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "core.fsmonitor")
	t.Setenv("GIT_CONFIG_VALUE_0", "true")
	ctx := context.Background()
	root := filepath.Join(t.TempDir(), "packs")

	stage, err := Stage(root)
	if err != nil {
		t.Fatal(err)
	}
	commit, _, err := Clone(ctx, up, "", stage)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(stage, nil, nil); err != nil {
		t.Fatalf("a cloned pack does not validate: %v", err)
	}
	a, g, _ := approved(t, false)
	if err := Swap(a, g, root, "example-pack", stage); err != nil {
		t.Fatal(err)
	}
	live := filepath.Join(root, "example-pack")
	if err := WriteRecord(live, Record{Source: "git", URL: up, Commit: commit, Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}

	// The update route: a local clone of the live copy, the way ruling 11
	// stages one.
	next, err := Stage(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := CloneLocal(ctx, live, next, commit, up); err != nil {
		t.Fatal(err)
	}
	if _, err := Validate(next, nil, nil); err != nil {
		t.Fatalf("a locally re-cloned pack does not validate: %v", err)
	}

	if got := List(root, noOthers); len(got) != 1 || got[0].Err != nil || got[0].Record.Commit != commit {
		t.Fatalf("List = %+v", got)
	}
}

// config spells ruling 2 a second time, since it cannot import this
// package; the two must agree on what a pack is called, or a pack could
// install that discovery never reads.
func TestDiscoveryAndCheckNameAgreeOnWhatAPackIsCalled(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, name := range []string{"example-pack", "a", "pack2", "0x", strings.Repeat("a", 63), strings.Repeat("a", 64),
		"antler", "Example", ".hidden", ".stage-x", ".old-a-1", "-a", "a_b", "a.b", ""} {
		origin := filepath.Join(config.PacksDir(), name, "profiles", "p.json")
		read := config.PackOf(origin) == name && name != ""
		if installs := CheckName(name) == nil; installs != read {
			t.Errorf("%q: CheckName accepts it = %v, discovery reads it = %v", name, installs, read)
		}
	}
}

// pack update with no name has to reach a pack an interrupted swap left only
// as an .old- copy, or Recover never runs for it and the organisation stays
// gone; a trash or stage directory, and an .old- whose suffix is not a swap's,
// name nothing.
func TestNamesIncludesAPackOnlyAnOldCopyHolds(t *testing.T) {
	root := filepath.Join(t.TempDir(), "packs")
	installedTree(t, root, "example-pack", good())
	put(t, filepath.Join(root, ".old-example-pack-7", "antler-pack.json"), "{}")
	put(t, filepath.Join(root, ".old-crashed-pack-12", "antler-pack.json"), "{}")
	put(t, filepath.Join(root, ".old-not-a-swap-x", "antler-pack.json"), "{}")
	put(t, filepath.Join(root, ".trash-gone-3", "antler-pack.json"), "{}")
	put(t, filepath.Join(root, ".stage-123", "antler-pack.json"), "{}")
	put(t, filepath.Join(root, "Not-A-Name", "antler-pack.json"), "{}")

	if got := strings.Join(Names(root), ","); got != "crashed-pack,example-pack" {
		t.Fatalf("Names = %s", got)
	}
	if got := Names(filepath.Join(root, "absent")); len(got) != 0 {
		t.Fatalf("Names of a missing root = %v", got)
	}
}

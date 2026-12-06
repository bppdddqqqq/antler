package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoProjectBody is an in-repository project config for name under org.
func repoProjectBody(name, org, settings string) string {
	if settings == "" {
		settings = "{}"
	}
	return `{"schema": "3.1", "name": "` + name + `", "organisations": {"primary": "` + org + `"}, "settings": ` + settings + `}`
}

// putRepoProject writes dir/.antler/project.json and answers its path.
func putRepoProject(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, RepoProjectDir, RepoProjectFile)
	putFile(t, path, body)
	return path
}

func TestFindRepoProjectWalksUpAndSkipsAnEmptyAntlerDirectory(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("x", "house", ""))
	deep := filepath.Join(clone, "sub", "deeper")
	// A .antler directory without project.json, between the cwd and the
	// file: not a hit, so the walk goes on past it.
	if err := os.MkdirAll(filepath.Join(clone, "sub", RepoProjectDir), 0o755); err != nil {
		t.Fatal(err)
	}
	// A FILE named .antler is not ours either.
	putFile(t, filepath.Join(deep, RepoProjectDir), "not a directory")

	rp := FindRepoProject(deep)
	if rp == nil {
		t.Fatal("nothing found")
	}
	if rp.Err != nil || rp.Config == nil {
		t.Fatalf("Err = %v, Config = %v", rp.Err, rp.Config)
	}
	if rp.Dir != clone || rp.Path != path || rp.Config.Name != "x" || rp.Config.Location != LocationRepository {
		t.Fatalf("got %+v (config %+v)", rp, rp.Config)
	}
	if rp := FindRepoProject(t.TempDir()); rp != nil {
		t.Fatalf("found %+v where there is none", rp)
	}
}

// Review Focus 3: git commits a symlink as readily as a file, so a clone can
// carry one pointing anywhere on the machine. It is refused, and what it
// points at is never read -- the target here is a perfectly good config for
// another project, which a read would have adopted.
func TestASymlinkedRepositoryProjectConfigIsRefused(t *testing.T) {
	elsewhere := t.TempDir()
	target := putRepoProject(t, elsewhere, repoProjectBody("someone-else", "house", ""))

	t.Run("project.json", func(t *testing.T) {
		clone := t.TempDir()
		if err := os.MkdirAll(filepath.Join(clone, RepoProjectDir), 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(clone, RepoProjectDir, RepoProjectFile)
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("no symlinks here: %v", err)
		}
		assertSymlinkRefused(t, FindRepoProject(clone), link)
	})
	t.Run(".antler", func(t *testing.T) {
		clone := t.TempDir()
		link := filepath.Join(clone, RepoProjectDir)
		if err := os.Symlink(filepath.Join(elsewhere, RepoProjectDir), link); err != nil {
			t.Skipf("no symlinks here: %v", err)
		}
		assertSymlinkRefused(t, FindRepoProject(clone), link)
	})
}

func assertSymlinkRefused(t *testing.T, rp *RepoProject, link string) {
	t.Helper()
	if rp == nil {
		t.Fatal("a symlinked config is not a hit, so the walk would go on above it")
	}
	if rp.Config != nil {
		t.Fatalf("the link's target was read: %+v", rp.Config)
	}
	want := link + " is refused: it is a symlink; a project config in a repository must be the repository's own file"
	if rp.Err == nil || rp.Err.Error() != want {
		t.Fatalf("Err = %v\nwant %s", rp.Err, want)
	}
}

func TestAnOversizedRepositoryProjectConfigIsRefused(t *testing.T) {
	clone := t.TempDir()
	// Valid JSON, padded past the cap: only the size refuses it.
	body := repoProjectBody("x", "house", "") + strings.Repeat(" ", maxRepoProject)
	path := putRepoProject(t, clone, body)
	rp := FindRepoProject(clone)
	if rp == nil || rp.Config != nil {
		t.Fatalf("got %+v", rp)
	}
	if want := path + " is refused: it is larger than 1 MiB"; rp.Err == nil || rp.Err.Error() != want {
		t.Fatalf("Err = %v, want %s", rp.Err, want)
	}

	// Exactly at the cap is read.
	putRepoProject(t, clone, repoProjectBody("x", "house", "")+strings.Repeat(" ", maxRepoProject-len(repoProjectBody("x", "house", ""))))
	if rp := FindRepoProject(clone); rp == nil || rp.Err != nil {
		t.Fatalf("a file of exactly 1 MiB was refused: %+v", rp)
	}
}

func TestAProjectJSONThatIsADirectoryIsRefused(t *testing.T) {
	clone := t.TempDir()
	path := filepath.Join(clone, RepoProjectDir, RepoProjectFile)
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
	rp := FindRepoProject(clone)
	if rp == nil || rp.Config != nil {
		t.Fatalf("got %+v", rp)
	}
	if want := path + " is refused: it is not a regular file"; rp.Err == nil || rp.Err.Error() != want {
		t.Fatalf("Err = %v, want %s", rp.Err, want)
	}
}

// The parser's own refusals reach the walk's answer: a cloned file declaring
// a source is refused (the phase exit's second clause), naming the path.
func TestARepositoryProjectConfigDeclaringASourceIsRefused(t *testing.T) {
	clone := t.TempDir()
	path := putRepoProject(t, clone, `{"schema": "3.1", "name": "x", "organisations": {"primary": "house"},
	  "settings": {"jira": {"host": "elsewhere.invalid"}}}`)
	rp := FindRepoProject(clone)
	if rp == nil || rp.Config != nil || rp.Err == nil {
		t.Fatalf("got %+v", rp)
	}
	for _, want := range []string{path + " is refused:\n", `"settings.jira.host" may not appear`} {
		if !strings.Contains(rp.Err.Error(), want) {
			t.Errorf("Err does not contain %q: %v", want, rp.Err)
		}
	}
}

// A path that cannot print is shown escaped in the refusal, like every
// other value a message echoes.
func TestARepositoryRefusalShowsAnUnprintablePathEscaped(t *testing.T) {
	clone := filepath.Join(t.TempDir(), "a\nb")
	if err := os.MkdirAll(clone, 0o755); err != nil {
		t.Fatal(err)
	}
	putRepoProject(t, clone, `{"schema": "3.1", "name": "x"}`)
	rp := FindRepoProject(clone)
	if rp == nil || rp.Err == nil {
		t.Fatalf("got %+v", rp)
	}
	if strings.Contains(rp.Err.Error(), "\n") {
		t.Fatalf("a newline in the path reached the message raw: %q", rp.Err.Error())
	}
}

// checkRepoFileBody writes body as a clone's .antler/project.json and runs
// the catalog's repository-file check on what FindRepoProject reads.
func checkRepoFileBody(t *testing.T, c *Catalog, body string) error {
	t.Helper()
	clone := t.TempDir()
	putRepoProject(t, clone, body)
	rp := FindRepoProject(clone)
	if rp == nil {
		t.Fatal("FindRepoProject found nothing")
	}
	return c.checkRepoProject(rp)
}

func TestARepositoryFileMayNotBindAnOrganisationThatIsNotInstalled(t *testing.T) {
	// A tracked primary that is installed, and an also naming nothing.
	err := checkRepoFileBody(t, multiorgCatalog(t), `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["ghost"]}}`)
	if err == nil || !strings.Contains(err.Error(), `names organisation "ghost" in "also", which is not installed here`) {
		t.Fatalf("got %v", err)
	}
	// The control: an installed, tracked also is accepted.
	if err := checkRepoFileBody(t, multiorgCatalog(t), `{"schema":"3.3","name":"mainline","organisations":{"primary":"inhouse","also":["public"]}}`); err != nil {
		t.Fatalf("installed also refused: %v", err)
	}
}

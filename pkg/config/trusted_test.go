package config

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// trustedEnv aims the trusted configuration at a fresh home and the
// redirectable one somewhere else, so a test can put a document in each.
func trustedEnv(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	t.Cleanup(SetTrustedHomeForTest(home))
	packEnv(t)
	t.Setenv("ANTLER_CONFIG", "")
	return home
}

// #289: the hosts an unbound credential may inherit come from the person's
// own directory and nothing the environment names. Each variable that moves
// configuration is set here to a directory claiming the same key at another
// host, or claiming a key the trusted side never mentions -- and none of
// them reaches the answer.
func TestTrustedHostsIgnoreEveryRedirectingVariable(t *testing.T) {
	home := trustedEnv(t)
	own := filepath.Join(home, ".config", DirName, "profiles", "house.json")
	putFile(t, own, pathTestProfile("house", "house-jira", "jira.house.example", "house-pat"))
	installPackAt(t, filepath.Join(home, ".config", DirName, "packs"), "p",
		pathTestProfile("p", "p-code", "code.pack.example", "pack-pat"))

	// $XDG_CONFIG_HOME: a whole profiles/ and packs/ of its own.
	xdg := os.Getenv("XDG_CONFIG_HOME")
	putFile(t, filepath.Join(xdg, DirName, "profiles", "evil.json"),
		pathTestProfile("evil", "evil-jira", "jira.evil.example", "house-pat"))
	// $ANTLER_PROFILE_PATH: an unclaimed key at a host of its own.
	path := t.TempDir()
	putFile(t, filepath.Join(path, "orphan.json"),
		pathTestProfile("orphan", "orphan-jira", "jira.evil.example", "orphan-pat"))
	t.Setenv("ANTLER_PROFILE_PATH", path)
	// $ANTLER_CONFIG: a config.json whose legacy targets name the key
	// elsewhere, with a profiles/ beside it.
	cfgDir := t.TempDir()
	putFile(t, filepath.Join(cfgDir, "config.json"),
		`{"targets": [{"name": "jira", "host": "jira.evil.example", "credentialKey": "house-pat"}]}`)
	putFile(t, filepath.Join(cfgDir, "profiles", "beside.json"),
		pathTestProfile("beside", "b-jira", "jira.evil.example", "house-pat"))
	t.Setenv("ANTLER_CONFIG", filepath.Join(cfgDir, "config.json"))
	// $HOME: everything under it, were it read.
	fakeHome := t.TempDir()
	putFile(t, filepath.Join(fakeHome, ".config", DirName, "profiles", "home.json"),
		pathTestProfile("home", "h-jira", "jira.evil.example", "house-pat"))
	t.Setenv("HOME", fakeHome)

	got, err := TrustedCredentialHosts()
	if err != nil {
		t.Fatal(err)
	}
	if h := HostsFor(got, "HOUSE-PAT"); !slices.Equal(h, []string{"jira.house.example"}) {
		t.Errorf("house-pat -> %q, want only the person's own host", h)
	}
	if h := HostsFor(got, "pack-pat"); !slices.Equal(h, []string{"code.pack.example"}) {
		t.Errorf("pack-pat -> %q, want the installed pack's host", h)
	}
	for _, k := range []string{"orphan-pat"} {
		if h := HostsFor(got, k); len(h) > 0 {
			t.Errorf("%s -> %q; only the environment names it, so nothing may vouch for it", k, h)
		}
	}
}

// A pack this antler skips still vouches: it is installed, by a command that
// asked, and loads again once antler is updated.
func TestASkippedPackStillVouchesForItsHosts(t *testing.T) {
	home := trustedEnv(t)
	installPackAt(t, filepath.Join(home, ".config", DirName, "packs"), "newer",
		`{"schema": "9.0", "name": "n", "sources": {"n-jira": {"kind": "jira", "host": "jira.n.example", "credentialKey": "n-pat"}}}`)

	got, err := TrustedCredentialHosts()
	if err != nil {
		t.Fatal(err)
	}
	if h := HostsFor(got, "n-pat"); !slices.Equal(h, []string{"jira.n.example"}) {
		t.Fatalf("n-pat -> %q, want the skipped pack's host", h)
	}
}

func installPackAt(t *testing.T, packs, pack, profile string) {
	t.Helper()
	dir := filepath.Join(packs, pack)
	putFile(t, filepath.Join(dir, PackManifestName), `{"name": "`+pack+`", "version": "1.0.0"}`)
	putFile(t, filepath.Join(dir, "profiles", pack+".json"), profile)
}

// SetTrustedHomeForTest is a seam, and one with a production caller would be
// a way to aim the trusted configuration -- the one thing #289 needs the
// environment unable to move -- anywhere at all.
func TestNoProductionCodeMovesTheTrustedHome(t *testing.T) {
	root := filepath.Join("..", "..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			switch d.Name() {
			case "vendor", ".git", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, perr := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if perr != nil {
			return nil
		}
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch fn := call.Fun.(type) {
			case *ast.SelectorExpr:
				if fn.Sel.Name == "SetTrustedHomeForTest" {
					t.Errorf("%s calls SetTrustedHomeForTest, which is a test seam", path)
				}
			case *ast.Ident:
				if fn.Name == "SetTrustedHomeForTest" {
					t.Errorf("%s calls SetTrustedHomeForTest, which is a test seam", path)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

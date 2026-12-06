package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// #258's exit criterion, as a test: nothing in the tree embeds a profile. A
// profile is configuration a person installs; one compiled in is an
// organisation in every binary, which an App Store build and a public tree
// must not carry. Any //go:embed of a .json file or of anything named for
// profiles fails here -- a JSON embed is the shape the old one had, and a new
// one is worth a second look whatever it holds.
func TestNoGoFileEmbedsAProfile(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	scanned, scannedPkg := 0, 0
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules", ".claude":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") {
			return nil
		}
		scanned++
		if rel, _ := filepath.Rel(root, path); strings.HasPrefix(filepath.ToSlash(rel), "pkg/") {
			scannedPkg++
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		sc := bufio.NewScanner(f)
		for n := 1; sc.Scan(); n++ {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "//go:embed") {
				continue
			}
			arg := strings.ToLower(strings.TrimPrefix(line, "//go:embed"))
			if strings.Contains(arg, ".json") || strings.Contains(arg, "profile") {
				rel, _ := filepath.Rel(root, path)
				t.Errorf("%s:%d embeds %q; a profile is installed configuration, not part of the binary",
					rel, n, strings.TrimSpace(arg))
			}
		}
		return sc.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	if scanned < 50 {
		t.Fatalf("scanned only %d Go files from %s; the walk is not seeing the tree", scanned, root)
	}
	// pkg/ is the tree an app imports, so it is the last place a profile may
	// be compiled in. Pinned by name, so a change to the walk's root or its
	// skips cannot drop it while the count above stays satisfied.
	if scannedPkg == 0 {
		t.Fatalf("scanned no Go file under %s; the walk has stopped covering the public API",
			filepath.Join(root, "pkg"))
	}
}

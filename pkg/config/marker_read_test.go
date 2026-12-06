package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// readMarkerPromptly is ReadMarkerAt with a deadline, so a reader that
// blocks or streams fails the test rather than hanging the suite.
func readMarkerPromptly(t *testing.T, dir string) (*Marker, error) {
	t.Helper()
	type res struct {
		m   *Marker
		err error
	}
	done := make(chan res, 1)
	go func() {
		m, err := ReadMarkerAt(dir)
		done <- res{m, err}
	}()
	select {
	case r := <-done:
		return r.m, r.err
	case <-time.After(5 * time.Second):
		t.Fatal("ReadMarkerAt did not return within 5s")
		return nil, nil
	}
}

// Final review, finding 2: git commits a symbolic link as readily as a file,
// and a clone carrying .antler.json -> /dev/zero made every command in it --
// MCP tools included -- read until memory ran out. A marker is read only as
// a regular file, without following a link, without blocking on a FIFO, and
// only up to a small cap.
func TestAMarkerThatIsNotASmallRegularFileIsRefusedPromptly(t *testing.T) {
	for _, name := range []string{MarkerName} {
		t.Run(name, func(t *testing.T) {
			t.Run("symlink to /dev/zero", func(t *testing.T) {
				if _, err := os.Stat("/dev/zero"); err != nil {
					t.Skip("no /dev/zero here")
				}
				dir := t.TempDir()
				if err := os.Symlink("/dev/zero", filepath.Join(dir, name)); err != nil {
					t.Skipf("no symlinks here: %v", err)
				}
				if _, err := readMarkerPromptly(t, dir); err == nil || !strings.Contains(err.Error(), "is a symbolic link") {
					t.Fatalf("err = %v", err)
				}
			})
			t.Run("symlink to a regular file", func(t *testing.T) {
				dir := t.TempDir()
				target := filepath.Join(t.TempDir(), "elsewhere.json")
				writeFile(t, target, `{"for": "org:house"}`)
				if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
					t.Skipf("no symlinks here: %v", err)
				}
				if _, err := readMarkerPromptly(t, dir); err == nil || !strings.Contains(err.Error(), "is a symbolic link") {
					t.Fatalf("err = %v", err)
				}
			})
			t.Run("FIFO", func(t *testing.T) {
				dir := t.TempDir()
				if err := mkfifo(filepath.Join(dir, name)); err != nil {
					t.Skipf("no FIFOs here: %v", err)
				}
				if _, err := readMarkerPromptly(t, dir); err == nil || !strings.Contains(err.Error(), "is not a regular file") {
					t.Fatalf("err = %v", err)
				}
			})
			t.Run("oversize", func(t *testing.T) {
				dir := t.TempDir()
				body := `{"for": "org:house", "settings": {"pad": "` + strings.Repeat("x", maxMarker) + `"}}`
				writeFile(t, filepath.Join(dir, name), body)
				if _, err := readMarkerPromptly(t, dir); err == nil || !strings.Contains(err.Error(), "is larger than 64 KiB") {
					t.Fatalf("err = %v", err)
				}
			})
		})
	}
}

// The walk is where every command meets a marker, and it must refuse the
// same way rather than skip past a link to a marker above.
func TestFindMarkerRefusesASymlinkedMarker(t *testing.T) {
	parent := t.TempDir()
	writeFile(t, filepath.Join(parent, MarkerName), `{"for": "org:house"}`)
	child := mkdir(t, parent, "clone")
	if err := os.Symlink(filepath.Join(parent, MarkerName), filepath.Join(child, MarkerName)); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	if m, err := FindMarker(child); err == nil || !strings.Contains(err.Error(), "is a symbolic link") {
		t.Fatalf("got %+v, %v", m, err)
	}
	// A symlinked marker is still removable, which is the remedy.
	if removed, err := RemoveMarker(child); err != nil || len(removed) != 1 {
		t.Fatalf("remove: %v, %v", removed, err)
	}
	if _, err := os.Lstat(filepath.Join(parent, MarkerName)); err != nil {
		t.Fatalf("the link's target went too: %v", err)
	}
}

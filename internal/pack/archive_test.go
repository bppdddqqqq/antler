package pack

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// entry is one archive member a test writes. A Name ending in "/" is a
// directory. Type is a tar type flag; for a zip only tar.TypeSymlink means
// anything, and is spelled with os.ModeSymlink as Finder and Info-ZIP do.
type entry struct {
	Name, Body string
	Mode       os.FileMode
	Link       string
	Type       byte
}

func zipOf(t *testing.T, entries []entry) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.Name, Method: zip.Deflate}
		mode := e.Mode
		if mode == 0 {
			mode = 0o644
		}
		body := e.Body
		switch {
		case strings.HasSuffix(e.Name, "/"):
			mode |= os.ModeDir
		case e.Type == tar.TypeSymlink:
			mode |= os.ModeSymlink
			body = e.Link
		}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "pack.zip")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func tarGzOf(t *testing.T, entries []entry) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		mode := e.Mode
		if mode == 0 {
			mode = 0o644
		}
		typ := e.Type
		if typ == 0 {
			typ = tar.TypeReg
			if strings.HasSuffix(e.Name, "/") {
				typ = tar.TypeDir
			}
		}
		h := &tar.Header{Name: e.Name, Mode: int64(mode.Perm()), Typeflag: typ, Linkname: e.Link, Format: tar.FormatPAX}
		if typ == tar.TypeReg {
			h.Size = int64(len(e.Body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if typ == tar.TypeReg {
			if _, err := tw.Write([]byte(e.Body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "pack.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// newDest is an empty directory inside a parent of its own, so a test can
// see that nothing was written beside it.
func newDest(t *testing.T) (parent, dest string) {
	t.Helper()
	parent = t.TempDir()
	dest = filepath.Join(parent, "dest")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	return parent, dest
}

// tree maps every path under dir to its body ("/" for a directory) and its
// permission bits.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == dir {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			got[filepath.ToSlash(rel)] = "/ " + info.Mode().Perm().String()
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		got[filepath.ToSlash(rel)] = string(b) + " " + info.Mode().Perm().String()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestArchiveKind(t *testing.T) {
	for in, want := range map[string]string{
		"p.zip": "zip", "P.ZIP": "zip", "dir/p-1.0.0.tar.gz": "tar.gz", "p.tgz": "tar.gz",
		"p.tar": "", "p.gz": "", "p": "", "zip": "",
	} {
		if got := ArchiveKind(in); got != want {
			t.Errorf("ArchiveKind(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestExtractAZipAndATarGzGiveTheSameTree(t *testing.T) {
	entries := []entry{
		{Name: "antler-pack.json", Body: `{"name":"example-pack"}`},
		{Name: "profiles/"},
		{Name: "profiles/house.json", Body: "{}"},
		{Name: "plugins/org-house/hooks/run", Body: "#!/bin/sh\n", Mode: 0o755},
		{Name: "./projects/x.json", Body: "[]"},
	}
	want := map[string]string{
		"antler-pack.json":            `{"name":"example-pack"} -rw-r--r--`,
		"profiles":                    "/ -rwxr-xr-x",
		"profiles/house.json":         "{} -rw-r--r--",
		"plugins":                     "/ -rwxr-xr-x",
		"plugins/org-house":           "/ -rwxr-xr-x",
		"plugins/org-house/hooks":     "/ -rwxr-xr-x",
		"plugins/org-house/hooks/run": "#!/bin/sh\n -rwxr-xr-x",
		"projects":                    "/ -rwxr-xr-x",
		"projects/x.json":             "[] -rw-r--r--",
	}
	for kind, archive := range map[string]string{"zip": zipOf(t, entries), "tar.gz": tarGzOf(t, entries)} {
		_, dest := newDest(t)
		if err := Extract(archive, dest, DefaultLimits); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if got := tree(t, dest); !reflect.DeepEqual(got, want) {
			t.Errorf("%s gave\n%v\nwant\n%v", kind, got, want)
		}
	}
}

func TestAFinderZipWithAWrapperAndResourceForksInstalls(t *testing.T) {
	entries := []entry{
		{Name: "example-pack-1.0.0/"},
		{Name: "example-pack-1.0.0/antler-pack.json", Body: "m"},
		{Name: "example-pack-1.0.0/profiles/"},
		{Name: "example-pack-1.0.0/profiles/p.json", Body: "p"},
		{Name: "__MACOSX/"},
		{Name: "__MACOSX/example-pack-1.0.0/"},
		{Name: "__MACOSX/example-pack-1.0.0/._antler-pack.json", Body: "fork"},
		{Name: "example-pack-1.0.0/.DS_Store", Body: "ds"},
		{Name: ".DS_Store", Body: "ds"},
	}
	want := map[string]string{
		"antler-pack.json": "m -rw-r--r--",
		"profiles":         "/ -rwxr-xr-x",
		"profiles/p.json":  "p -rw-r--r--",
	}
	for kind, archive := range map[string]string{"zip": zipOf(t, entries), "tar.gz": tarGzOf(t, entries)} {
		_, dest := newDest(t)
		if err := Extract(archive, dest, DefaultLimits); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if got := tree(t, dest); !reflect.DeepEqual(got, want) {
			t.Errorf("%s gave %v, want %v", kind, got, want)
		}
	}
}

func TestTwoTopLevelDirectoriesAreNotAWrapper(t *testing.T) {
	entries := []entry{
		{Name: "a/antler-pack.json", Body: "m"},
		{Name: "b/x", Body: "x"},
	}
	_, dest := newDest(t)
	if err := Extract(zipOf(t, entries), dest, DefaultLimits); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"a": "/ -rwxr-xr-x", "a/antler-pack.json": "m -rw-r--r--",
		"b": "/ -rwxr-xr-x", "b/x": "x -rw-r--r--",
	}
	if got := tree(t, dest); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// A manifest at the root means the single directory beside it is
	// content, not a wrapper.
	_, dest = newDest(t)
	if err := Extract(zipOf(t, []entry{{Name: "antler-pack.json", Body: "m"}, {Name: "profiles/p.json", Body: "p"}}), dest, DefaultLimits); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "profiles", "p.json")); err != nil {
		t.Errorf("profiles/ was stripped as a wrapper: %v", err)
	}
}

func TestExtractRefusesEveryUnsafeEntry(t *testing.T) {
	good := entry{Name: "antler-pack.json", Body: "m"}
	cases := []struct {
		name   string
		kind   string
		bad    []entry
		entry  string
		reason string
	}{
		{"absolute zip", "zip", []entry{{Name: "/etc/x", Body: "x"}}, "/etc/x", "is an absolute path"},
		{"absolute tar", "tar", []entry{{Name: "/etc/x", Body: "x"}}, "/etc/x", "is an absolute path"},
		{"dotdot zip", "zip", []entry{{Name: "a/../../x", Body: "x"}}, "a/../../x", "climbs out with .."},
		{"dotdot tar", "tar", []entry{{Name: "a/../../x", Body: "x"}}, "a/../../x", "climbs out with .."},
		{"backslash", "zip", []entry{{Name: `a\b`, Body: "x"}}, `a\b`, "contains a backslash"},
		{"drive letter tar", "tar", []entry{{Name: "C:/x", Body: "x"}}, "C:/x", "is an absolute path"},
		{"zip named pipe", "zip", []entry{{Name: "fifo", Mode: os.ModeNamedPipe | 0o644}}, "fifo", "is not a regular file or directory"},
		{"zip device", "zip", []entry{{Name: "dev", Mode: os.ModeDevice | 0o644}}, "dev", "is not a regular file or directory"},
		{"drive letter", "zip", []entry{{Name: "C:/x", Body: "x"}}, "C:/x", "is an absolute path"},
		{"NUL", "zip", []entry{{Name: "a\x00b", Body: "x"}}, "a\x00b", "contains a NUL byte"},
		{"tar symlink", "tar", []entry{{Name: "link", Type: tar.TypeSymlink, Link: "/etc/passwd"}}, "link", "is a symbolic link"},
		{"tar hardlink", "tar", []entry{{Name: "hard", Type: tar.TypeLink, Link: "antler-pack.json"}}, "hard", "is a hard link"},
		{"tar fifo", "tar", []entry{{Name: "fifo", Type: tar.TypeFifo}}, "fifo", "is not a regular file or directory"},
		{"zip symlink", "zip", []entry{{Name: "link", Type: tar.TypeSymlink, Link: "/etc/passwd"}}, "link", "is a symbolic link"},
		{"case collision zip", "zip", []entry{{Name: "profiles/a.json", Body: "a"}, {Name: "Profiles/a.json", Body: "A"}}, "Profiles/a.json", `collides with "profiles/a.json" on a case-insensitive disk`},
		{"case collision tar", "tar", []entry{{Name: "profiles/a.json", Body: "a"}, {Name: "Profiles/a.json", Body: "A"}}, "Profiles/a.json", `collides with "profiles/a.json" on a case-insensitive disk`},
		{"case collision of a parent", "zip", []entry{{Name: "profiles/a.json", Body: "a"}, {Name: "Profiles/b.json", Body: "b"}}, "Profiles/b.json", `collides with "profiles" on a case-insensitive disk`},
		{"exact duplicate", "tar", []entry{{Name: "x", Body: "1"}, {Name: "x", Body: "2"}}, "x", "appears twice"},
		{"file and directory", "zip", []entry{{Name: "x", Body: "1"}, {Name: "x/y", Body: "2"}}, "x/y", `collides with "x", which is a file`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			entries := append([]entry{good}, c.bad...)
			var archive string
			if c.kind == "zip" {
				archive = zipOf(t, entries)
			} else {
				archive = tarGzOf(t, entries)
			}
			parent, dest := newDest(t)
			err := Extract(archive, dest, DefaultLimits)
			want := archive + ": entry " + fmt.Sprintf("%q", c.entry) + " " + c.reason + "; refusing the whole archive"
			if err == nil || err.Error() != want {
				t.Fatalf("got %v\nwant %s", err, want)
			}
			if got := tree(t, dest); len(got) != 0 {
				t.Errorf("a refusal left %v in dest", got)
			}
			if got := tree(t, parent); !reflect.DeepEqual(got, map[string]string{"dest": "/ -rwxr-xr-x"}) {
				t.Errorf("something was written beside dest: %v", got)
			}
		})
	}
}

func TestExtractEnforcesTheLimitsOnBytesActuallyRead(t *testing.T) {
	zeros := strings.Repeat("\x00", 65<<20)
	lim := Limits{MaxFiles: 10, MaxBytes: 64 << 20}
	for kind, archive := range map[string]string{
		"tar.gz": tarGzOf(t, []entry{{Name: "antler-pack.json", Body: "m"}, {Name: "bomb", Body: zeros}}),
		"zip":    zipOf(t, []entry{{Name: "antler-pack.json", Body: "m"}, {Name: "bomb", Body: zeros}}),
	} {
		_, dest := newDest(t)
		err := Extract(archive, dest, lim)
		if err == nil || err.Error() != archive+": more than 64 MiB uncompressed" {
			t.Errorf("%s: %v, want the byte limit", kind, err)
		}
		if got := tree(t, dest); len(got) != 0 {
			var paths []string
			for p := range got {
				paths = append(paths, p)
			}
			t.Errorf("%s: a refusal left %v in dest", kind, paths)
		}
	}

	four := []entry{{Name: "a", Body: "a"}, {Name: "b", Body: "b"}, {Name: "c", Body: "c"}, {Name: "d", Body: "d"}}
	for kind, archive := range map[string]string{"zip": zipOf(t, four), "tar.gz": tarGzOf(t, four)} {
		_, dest := newDest(t)
		err := Extract(archive, dest, Limits{MaxFiles: 3, MaxBytes: 1 << 20})
		if err == nil || err.Error() != archive+": more than 3 entries" {
			t.Errorf("%s: %v, want the entry limit", kind, err)
		}
	}
}

func TestExtractNeedsAnEmptyExistingDestination(t *testing.T) {
	archive := zipOf(t, []entry{{Name: "antler-pack.json", Body: "m"}})
	_, dest := newDest(t)
	if err := os.WriteFile(filepath.Join(dest, "here"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Extract(archive, dest, DefaultLimits); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("a non-empty dest: %v", err)
	}
	if err := Extract(archive, filepath.Join(dest, "missing"), DefaultLimits); err == nil {
		t.Errorf("a missing dest was accepted")
	}
	other := filepath.Join(t.TempDir(), "pack.rar")
	if err := os.WriteFile(other, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, dest = newDest(t)
	if err := Extract(other, dest, DefaultLimits); err == nil || !strings.Contains(err.Error(), ".zip or .tar.gz") {
		t.Errorf("an unknown kind: %v", err)
	}
}

func TestExecutableBitIsKeptAndNothingElse(t *testing.T) {
	entries := []entry{
		{Name: "antler-pack.json", Body: "m", Mode: 0o600},
		{Name: "run", Body: "#!/bin/sh\n", Mode: 0o777},
		{Name: "user-x", Body: "x", Mode: 0o700},
	}
	want := map[string]string{
		"antler-pack.json": "m -rw-r--r--",
		"run":              "#!/bin/sh\n -rwxr-xr-x",
		"user-x":           "x -rwxr-xr-x",
	}
	for kind, archive := range map[string]string{"zip": zipOf(t, entries), "tar.gz": tarGzOf(t, entries)} {
		_, dest := newDest(t)
		if err := Extract(archive, dest, DefaultLimits); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if got := tree(t, dest); !reflect.DeepEqual(got, want) {
			t.Errorf("%s gave %v, want %v", kind, got, want)
		}
	}
}

func TestExtractVerifiedChecksTheSha256(t *testing.T) {
	p := zipOf(t, []entry{{Name: "antler-pack.json", Body: "m"}})
	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])

	for _, want := range []string{"", digest, strings.ToUpper(digest)} {
		_, dest := newDest(t)
		got, err := ExtractVerified(p, want, dest, DefaultLimits)
		if err != nil || got != digest {
			t.Fatalf("ExtractVerified(%q) = %q, %v, want %q", want, got, err, digest)
		}
	}

	other := strings.Repeat("0", 64)
	_, dest := newDest(t)
	_, err = ExtractVerified(p, other, dest, DefaultLimits)
	want := p + ": sha256 is " + digest + ", not the " + other + " that was expected; do not install it"
	if err == nil || err.Error() != want {
		t.Errorf("a mismatch: %v, want %s", err, want)
	}
	if entries, _ := os.ReadDir(dest); len(entries) != 0 {
		t.Errorf("a mismatch extracted %d entries", len(entries))
	}

	for _, bad := range []string{"abc", strings.Repeat("g", 64), strings.Repeat("0", 65)} {
		_, err := ExtractVerified(p, bad, dest, DefaultLimits)
		if err == nil || err.Error() != "--sha256 "+fmt.Sprintf("%q", bad)+" is not 64 hex digits" {
			t.Errorf("ExtractVerified(%q) = %v", bad, err)
		}
	}
}

// Final review finding 5: the bytes extracted are the bytes checked. The
// archive is replaced the moment the snapshot is taken, and what lands is
// still what was hashed.
func TestExtractVerifiedExtractsTheBytesItChecked(t *testing.T) {
	for kind, mk := range map[string]func(*testing.T, []entry) string{"zip": zipOf, "tar.gz": tarGzOf} {
		p := mk(t, []entry{{Name: "antler-pack.json", Body: "checked"}})
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(raw)
		swapped := mk(t, []entry{{Name: "antler-pack.json", Body: "swapped"}})
		snapshotTaken = func() {
			if err := os.Rename(swapped, p); err != nil {
				t.Fatal(err)
			}
		}
		_, dest := newDest(t)
		_, err = ExtractVerified(p, hex.EncodeToString(sum[:]), dest, DefaultLimits)
		snapshotTaken = func() {}
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if got := tree(t, dest)["antler-pack.json"]; !strings.HasPrefix(got, "checked ") {
			t.Errorf("%s: extracted %q, want the checked bytes", kind, got)
		}
	}
}

// gitArchiveTarGz is what `git archive --format=tar.gz --prefix=example-pack/`
// writes, and so what a forge's "download source code (tar.gz)" serves: a pax
// global header carrying the commit, then the tree under one prefix.
func gitArchiveTarGz(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	headers := []*tar.Header{
		{Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader, Format: tar.FormatPAX,
			PAXRecords: map[string]string{"comment": "0123456789abcdef0123456789abcdef01234567"}},
		{Name: "example-pack/", Typeflag: tar.TypeDir, Mode: 0o775},
		{Name: "example-pack/antler-pack.json", Typeflag: tar.TypeReg, Mode: 0o664, Size: 1},
		{Name: "example-pack/profiles/", Typeflag: tar.TypeDir, Mode: 0o775},
		{Name: "example-pack/profiles/p.json", Typeflag: tar.TypeReg, Mode: 0o664, Size: 1},
	}
	for _, h := range headers {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Size > 0 {
			if _, err := tw.Write([]byte("x")); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "example-pack.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAGitArchiveTarballInstalls(t *testing.T) {
	_, dest := newDest(t)
	if err := Extract(gitArchiveTarGz(t), dest, DefaultLimits); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"antler-pack.json": "x -rw-r--r--",
		"profiles":         "/ -rwxr-xr-x",
		"profiles/p.json":  "x -rw-r--r--",
	}
	if got := tree(t, dest); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	// The global header is still an entry as far as the limit goes.
	_, dest = newDest(t)
	if err := Extract(gitArchiveTarGz(t), dest, Limits{MaxFiles: 4, MaxBytes: 1 << 20}); err == nil || !strings.Contains(err.Error(), "more than 4 entries") {
		t.Errorf("five entries under MaxFiles 4: %v", err)
	}
}

func TestAppleDoubleFilesAreSkipped(t *testing.T) {
	// macOS tar czf of a directory whose files carry extended attributes.
	entries := []entry{
		{Name: "._example-pack", Body: "xattrs"},
		{Name: "example-pack/"},
		{Name: "example-pack/._antler-pack.json", Body: "xattrs"},
		{Name: "example-pack/antler-pack.json", Body: "m"},
		{Name: "example-pack/profiles/._p.json", Body: "xattrs"},
		{Name: "example-pack/profiles/p.json", Body: "p"},
		{Name: "example-pack/._plugins/x", Body: "xattrs"},
	}
	want := map[string]string{
		"antler-pack.json": "m -rw-r--r--",
		"profiles":         "/ -rwxr-xr-x",
		"profiles/p.json":  "p -rw-r--r--",
	}
	for kind, archive := range map[string]string{"zip": zipOf(t, entries), "tar.gz": tarGzOf(t, entries)} {
		_, dest := newDest(t)
		if err := Extract(archive, dest, DefaultLimits); err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if got := tree(t, dest); !reflect.DeepEqual(got, want) {
			t.Errorf("%s gave %v, want %v", kind, got, want)
		}
	}
}

func TestATarThatChangesBetweenItsTwoReadsIsRefused(t *testing.T) {
	archive := tarGzOf(t, []entry{{Name: "antler-pack.json", Body: "m"}, {Name: "profiles/p.json", Body: "p"}})
	members, err := scanTar(archive, archive, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	// Stand in for the file being replaced after pass 1: the plan says
	// one thing and the stream says another.
	members[1].name = "profiles/q.json"
	_, dest := newDest(t)
	err = writeTar(archive, archive, dest, members, DefaultLimits)
	if err == nil || !strings.Contains(err.Error(), `the archive changed while being read; entry 1 is no longer "profiles/q.json"`) {
		t.Errorf("got %v", err)
	}
}

// The snapshot ExtractVerified takes is a copy into the temporary directory,
// made before anything is parsed, so it is bounded too: an archive larger
// than any pack within the limits could be is refused before it fills the
// disk. The file here is not even an archive -- the size alone refuses it.
func TestExtractVerifiedRefusesAnArchiveTooLargeToSnapshot(t *testing.T) {
	lim := Limits{MaxFiles: 1, MaxBytes: 10}
	p := filepath.Join(t.TempDir(), "huge.zip")
	if err := os.WriteFile(p, make([]byte, snapshotCap(lim)+1), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := ExtractVerified(p, "", t.TempDir(), lim)
	if err == nil || !strings.Contains(err.Error(), "larger than any pack within the limits") {
		t.Fatalf("ExtractVerified = %v, want the snapshot refused by size", err)
	}
	if got := snapshotCap(DefaultLimits); got <= DefaultLimits.MaxBytes {
		t.Errorf("snapshotCap(DefaultLimits) = %d, not above MaxBytes: a pack at the limit would be refused", got)
	}
}

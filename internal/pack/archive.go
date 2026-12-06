package pack

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Limits bound what an archive may unpack to. Bytes are counted as they are
// read, never taken from a header.
type Limits struct {
	MaxFiles int
	MaxBytes int64
}

// DefaultLimits is ruling 15's: 10,000 entries and 64 MiB uncompressed.
var DefaultLimits = Limits{MaxFiles: 10000, MaxBytes: 64 << 20}

// ArchiveKind is "zip" for .zip, "tar.gz" for .tar.gz/.tgz, "" otherwise.
func ArchiveKind(p string) string {
	lower := strings.ToLower(filepath.Base(p))
	switch {
	case strings.HasSuffix(lower, ".zip") && lower != ".zip":
		return "zip"
	case strings.HasSuffix(lower, ".tar.gz") && lower != ".tar.gz",
		strings.HasSuffix(lower, ".tgz") && lower != ".tgz":
		return "tar.gz"
	}
	return ""
}

// reason is why one archive entry is refused; Extract wraps it with the
// archive and the entry's own name.
type reason string

func (r reason) Error() string { return string(r) }

// entryPath cleans an archive member name to a relative slash path, or says
// why it cannot be one. "" with a nil error means "skip it" (__MACOSX,
// .DS_Store, "./").
func entryPath(name string) (string, error) {
	if strings.ContainsRune(name, 0) {
		return "", reason("contains a NUL byte")
	}
	if strings.Contains(name, `\`) {
		return "", reason("contains a backslash")
	}
	if strings.HasPrefix(name, "/") || (len(name) > 1 && name[1] == ':') {
		return "", reason("is an absolute path")
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return "", reason("climbs out with ..")
		}
	}
	clean := path.Clean(strings.TrimPrefix(name, "./"))
	if clean == "." {
		return "", nil
	}
	parts := strings.Split(clean, "/")
	if parts[0] == "__MACOSX" || parts[len(parts)-1] == ".DS_Store" {
		return "", nil
	}
	// An AppleDouble file (._name) is macOS's copy of another file's extended
	// attributes. `tar czf` writes one for any file carrying xattrs, beside
	// it rather than under __MACOSX/, so a component starting with "._" is
	// skipped wherever it sits -- else ._example-pack defeats the wrapper
	// strip and ._antler-pack.json lands in the tree.
	for _, part := range parts {
		if strings.HasPrefix(part, "._") {
			return "", nil
		}
	}
	return clean, nil
}

// member is one entry that will be written: its place in the archive, the
// cleaned path, and what it is.
type member struct {
	index int
	name  string // as the archive spells it
	typ   byte   // tar's type flag; 0 for a zip member
	rel   string
	dir   bool
	exec  bool
	zf    *zip.File // nil for a tar member, which is read by index instead
}

// Extract writes archive's tree into dest, which must exist and be empty,
// applying ruling 15. It strips one wrapper directory when the root holds
// no antler-pack.json and exactly one directory does.
//
// Every header is read and checked before anything is written, so an unsafe
// entry anywhere refuses the archive with dest still empty. A limit can only
// be found while writing, because bytes are counted as read; then whatever
// was written is removed, and dest is empty again.
func Extract(archive, dest string, lim Limits) error {
	return extract(archive, archive, dest, lim)
}

// ExtractVerified is Extract over one read of archive: it is copied once into
// a private snapshot, hashed as it is copied, and the snapshot is what is
// checked against want ("" for no check) and what is extracted. Hashing the
// file and then extracting it would read it twice -- three times for a
// tar.gz -- and a file replaced in between would install bytes nobody
// checked. It answers the snapshot's sha256, for the install record.
func ExtractVerified(archive, want, dest string, lim Limits) (string, error) {
	if want != "" && !sha256Hex.MatchString(want) {
		return "", fmt.Errorf("--sha256 %q is not 64 hex digits", want)
	}
	dir, err := os.MkdirTemp("", "antler-archive-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	snap := filepath.Join(dir, "archive")
	digest, err := copyHashing(archive, snap, snapshotCap(lim))
	if err != nil {
		return "", err
	}
	if want = strings.ToLower(want); want != "" && digest != want {
		return "", fmt.Errorf("%s: sha256 is %s, not the %s that was expected; do not install it", archive, digest, want)
	}
	snapshotTaken()
	return digest, extract(snap, archive, dest, lim)
}

// snapshotTaken is a test's seam: it runs once the snapshot is hashed, and
// a test replaces the archive there.
var snapshotTaken = func() {}

// snapshotOverhead is what one archive entry may add beyond its own bytes:
// a zip's local header, central-directory record and data descriptor, or a
// tar's 512-byte header plus a pax header for a long name -- each of which
// carries the name, and a name is bounded only loosely. Generous on purpose:
// the cap exists to stop a disk filling, not to measure an archive.
const snapshotOverhead = 8 << 10

// snapshotCap is the largest archive file a pack within lim can be: every
// byte it may unpack to, stored without compression, plus every entry's
// overhead allowance. A file past it is refused before it is copied whole
// into $TMPDIR: short of entry names kilobytes long, such an archive could
// not pass the limits extraction applies anyway.
func snapshotCap(lim Limits) int64 {
	return lim.MaxBytes + int64(lim.MaxFiles)*snapshotOverhead
}

// copyHashing copies src to a new file dst, answering the sha256 of exactly
// the bytes written -- refusing, rather than copying on, a src larger than
// limit bytes.
func copyHashing(src, dst string, limit int64) (string, error) {
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(out, h), io.LimitReader(in, limit+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err == nil && n > limit {
		err = fmt.Errorf("%s is larger than any pack within the limits can be (%d bytes); do not install it", src, limit)
	}
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// extract is Extract reading src and naming archive: its kind and every
// message are archive's, the bytes are src's.
func extract(src, archive, dest string, lim Limits) error {
	if err := emptyDir(dest); err != nil {
		return err
	}
	var (
		members []member
		err     error
	)
	switch ArchiveKind(archive) {
	case "zip":
		zr, oerr := zip.OpenReader(src)
		// ErrInsecurePath comes back WITH a usable reader under
		// GODEBUG=zipinsecurepath=0; entryPath's check is the stricter one.
		if oerr != nil && !errors.Is(oerr, zip.ErrInsecurePath) {
			return fmt.Errorf("%s: %w", archive, oerr)
		}
		defer zr.Close()
		if members, err = scanZip(archive, zr, lim); err == nil {
			err = writeMembers(dest, members, lim, archive, func(m member) (io.ReadCloser, error) { return m.zf.Open() })
		}
	case "tar.gz":
		if members, err = scanTar(src, archive, lim); err == nil {
			err = writeTar(src, archive, dest, members, lim)
		}
	default:
		return fmt.Errorf("%s: not a .zip or .tar.gz archive", archive)
	}
	if err != nil {
		if cerr := emptyOut(dest); cerr != nil {
			err = errors.Join(err, fmt.Errorf("%s could not be emptied after the refusal, so remove it by hand: %w", dest, cerr))
		}
	}
	return err
}

func emptyDir(dest string) error {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	if len(entries) > 0 {
		return fmt.Errorf("%s is not empty; a pack is extracted only into an empty directory", dest)
	}
	return nil
}

// emptyOut removes everything Extract wrote. dest was empty when it started, so
// everything in it is Extract's.
func emptyOut(dest string) error {
	entries, err := os.ReadDir(dest)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, os.RemoveAll(filepath.Join(dest, e.Name())))
	}
	return errors.Join(errs...)
}

func refuse(archive, name string, err error) error {
	return fmt.Errorf("%s: entry %q %s; refusing the whole archive", archive, name, err)
}

func tooMany(archive string, lim Limits) error {
	return fmt.Errorf("%s: more than %d entries", archive, lim.MaxFiles)
}

func tooBig(archive string, lim Limits) error {
	return fmt.Errorf("%s: more than %d MiB uncompressed", archive, lim.MaxBytes>>20)
}

func scanZip(archive string, zr *zip.ReadCloser, lim Limits) ([]member, error) {
	if len(zr.File) > lim.MaxFiles {
		return nil, tooMany(archive, lim)
	}
	p := newPlan()
	for i, f := range zr.File {
		rel, err := entryPath(f.Name)
		if err != nil {
			return nil, refuse(archive, f.Name, err)
		}
		if rel == "" {
			continue
		}
		mode := f.Mode()
		var dir bool
		switch {
		case mode&os.ModeSymlink != 0:
			return nil, refuse(archive, f.Name, reason("is a symbolic link"))
		case mode.IsDir():
			dir = true
		case !mode.IsRegular():
			return nil, refuse(archive, f.Name, reason("is not a regular file or directory"))
		}
		if err := p.add(rel, dir); err != nil {
			return nil, refuse(archive, f.Name, err)
		}
		p.members = append(p.members, member{index: i, name: f.Name, rel: rel, dir: dir, exec: mode&0o111 != 0, zf: f})
	}
	return p.finish(), nil
}

// openTar opens the gzip stream afresh: tar is not seekable, so the headers
// are read on one pass and the bodies on a second.
func openTar(src, archive string) (*tar.Reader, func(), error) {
	f, err := os.Open(src)
	if err != nil {
		return nil, nil, err
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		f.Close()
		return nil, nil, fmt.Errorf("%s: %w", archive, err)
	}
	return tar.NewReader(gz), func() { gz.Close(); f.Close() }, nil
}

// nextTar is tar.Reader.Next, minus ErrInsecurePath: that comes back WITH a
// header under GODEBUG=tarinsecurepath=0, and entryPath's check is the
// stricter one.
func nextTar(tr *tar.Reader) (*tar.Header, error) {
	h, err := tr.Next()
	if errors.Is(err, tar.ErrInsecurePath) {
		err = nil
	}
	return h, err
}

func scanTar(src, archive string, lim Limits) ([]member, error) {
	tr, closer, err := openTar(src, archive)
	if err != nil {
		return nil, err
	}
	defer closer()
	p := newPlan()
	var declared int64
	for i := 0; ; i++ {
		h, err := nextTar(tr)
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", archive, err)
		}
		if i >= lim.MaxFiles {
			return nil, tooMany(archive, lim)
		}
		// tar reads exactly the size a header declares, so skipping a body
		// here decompresses that much. Refusing as soon as the declared sizes
		// pass the limit keeps a gzip bomb from being unpacked once just to be
		// scanned; the bytes are still counted again when they are written.
		if declared += h.Size; declared > lim.MaxBytes {
			return nil, tooBig(archive, lim)
		}
		// git archive -- and so every forge's "download source (tar.gz)" --
		// opens with a pax global header carrying the commit id. It is
		// metadata about the archive, not an entry in it.
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		rel, err := entryPath(h.Name)
		if err != nil {
			return nil, refuse(archive, h.Name, err)
		}
		if rel == "" {
			continue
		}
		var dir bool
		switch h.Typeflag {
		case tar.TypeReg, tar.TypeRegA:
		case tar.TypeDir:
			dir = true
		case tar.TypeSymlink:
			return nil, refuse(archive, h.Name, reason("is a symbolic link"))
		case tar.TypeLink:
			return nil, refuse(archive, h.Name, reason("is a hard link"))
		default:
			return nil, refuse(archive, h.Name, reason("is not a regular file or directory"))
		}
		if err := p.add(rel, dir); err != nil {
			return nil, refuse(archive, h.Name, err)
		}
		p.members = append(p.members, member{index: i, name: h.Name, typ: h.Typeflag, rel: rel, dir: dir, exec: h.Mode&0o111 != 0})
	}
	return p.finish(), nil
}

func writeTar(src, archive, dest string, members []member, lim Limits) error {
	tr, closer, err := openTar(src, archive)
	if err != nil {
		return err
	}
	defer closer()
	// write asks for each member in index order, which is the stream's.
	at := -1
	return writeMembers(dest, members, lim, archive, func(m member) (io.ReadCloser, error) {
		var h *tar.Header
		for at < m.index {
			var err error
			if h, err = nextTar(tr); err != nil {
				if err == io.EOF {
					err = io.ErrUnexpectedEOF
				}
				return nil, fmt.Errorf("%s: %w", archive, err)
			}
			at++
		}
		// Pass 1 checked the header it read, not this one. If the file was
		// replaced in between, what lands here was never checked.
		if h == nil || h.Name != m.name || h.Typeflag != m.typ {
			return nil, fmt.Errorf("%s: the archive changed while being read; entry %d is no longer %q", archive, m.index, m.name)
		}
		return io.NopCloser(tr), nil
	})
}

// plan is the scan's bookkeeping: the members kept, and every path they
// occupy -- each one's ancestors included -- keyed by its lower-cased
// spelling, so two spellings of one path on a case-insensitive disk are seen
// before either is written.
type plan struct {
	members []member
	seen    map[string]occupant
}

type occupant struct {
	path string
	dir  bool
}

func newPlan() *plan { return &plan{seen: map[string]occupant{}} }

func (p *plan) add(rel string, dir bool) error {
	if err := p.claim(rel, dir); err != nil {
		return err
	}
	for parent := path.Dir(rel); parent != "."; parent = path.Dir(parent) {
		if err := p.claim(parent, true); err != nil {
			return err
		}
	}
	return nil
}

func (p *plan) claim(at string, dir bool) error {
	key := strings.ToLower(at)
	prev, ok := p.seen[key]
	switch {
	case !ok:
		p.seen[key] = occupant{at, dir}
		return nil
	case prev.path != at:
		return reason(fmt.Sprintf("collides with %q on a case-insensitive disk", prev.path))
	case !prev.dir && !dir:
		return reason("appears twice")
	case prev.dir != dir:
		if prev.dir {
			return reason(fmt.Sprintf("collides with %q, which is a directory", prev.path))
		}
		return reason(fmt.Sprintf("collides with %q, which is a file", prev.path))
	}
	return nil
}

// finish strips a wrapper: when the root holds no antler-pack.json, and
// every member sits under one top-level directory that does hold one, that
// directory is the archive's wrapper (example-pack-4.2.0/, as a Finder zip
// or a release tarball has) and not part of the pack.
func (p *plan) finish() []member {
	if _, ok := p.seen[strings.ToLower(config.PackManifestName)]; ok {
		return p.members
	}
	var top string
	for _, m := range p.members {
		first := strings.SplitN(m.rel, "/", 2)[0]
		if top == "" {
			top = first
		}
		if first != top {
			return p.members
		}
	}
	if occ, ok := p.seen[strings.ToLower(top)]; !ok || !occ.dir {
		return p.members
	}
	if _, ok := p.seen[strings.ToLower(top+"/"+config.PackManifestName)]; !ok {
		return p.members
	}
	var stripped []member
	for _, m := range p.members {
		rest, ok := strings.CutPrefix(m.rel, top+"/")
		if !ok {
			continue // the wrapper directory's own entry
		}
		m.rel = rest
		stripped = append(stripped, m)
	}
	return stripped
}

// writeMembers creates every member under dest. A directory is 0755; a file is
// 0644, or 0755 when the archive marks it executable (a plugin hook), and
// nothing else of the archive's mode survives. The mode is set after
// creation so the umask cannot change it.
func writeMembers(dest string, members []member, lim Limits, archive string, open func(member) (io.ReadCloser, error)) error {
	remaining := lim.MaxBytes
	for _, m := range members {
		target := filepath.Join(dest, filepath.FromSlash(m.rel))
		if m.dir {
			if err := mkdirs(dest, m.rel); err != nil {
				return err
			}
			continue
		}
		if parent := path.Dir(m.rel); parent != "." {
			if err := mkdirs(dest, parent); err != nil {
				return err
			}
		}
		mode := os.FileMode(0o644)
		if m.exec {
			mode = 0o755
		}
		// O_EXCL is a second guard against a duplicate the scan let through.
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		r, err := open(m)
		if err != nil {
			f.Close()
			return err
		}
		n, err := io.Copy(f, io.LimitReader(r, remaining+1))
		r.Close()
		if err == nil {
			err = f.Chmod(mode)
		}
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return fmt.Errorf("%s: %s: %w", archive, m.rel, err)
		}
		if n > remaining {
			return tooBig(archive, lim)
		}
		remaining -= n
	}
	return nil
}

// mkdirs creates rel under dest one component at a time, each 0755.
func mkdirs(dest, rel string) error {
	at := dest
	for _, part := range strings.Split(rel, "/") {
		at = filepath.Join(at, part)
		err := os.Mkdir(at, 0o755)
		switch {
		case err == nil:
			if err := os.Chmod(at, 0o755); err != nil {
				return err
			}
		case errors.Is(err, os.ErrExist):
			// Only Extract writes here, and it never writes a link, so an
			// existing entry is a directory it made a moment ago -- unless it
			// is a file, which Lstat says and Mkdir's next call would not.
			info, lerr := os.Lstat(at)
			if lerr != nil {
				return lerr
			}
			if !info.IsDir() {
				return fmt.Errorf("%s is not a directory", at)
			}
		default:
			return err
		}
	}
	return nil
}

var sha256Hex = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)

package transport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
)

// downloadChunk is how much of a body is read at a time.
const downloadChunk = 64 * 1024

// ErrTooLarge is returned when a download passes its cap mid-stream.
var ErrTooLarge = errors.New("download exceeds the size cap")

// ErrStalled is a body read through Do -- a download, a CI log -- that
// stopped arriving for longer than the idle window. The host answered and
// then went quiet, so it is not ErrUnreachable; a caller may ask again.
var ErrStalled = errors.New("the transfer stalled")

// Stream writes a binary body to dest and returns how many bytes it wrote.
//
// Deliberately not part of the JSON path: that one's contract is "the body is
// JSON or something is wrong", which is what catches an SSO portal answering
// instead of the API, and it must keep dying on HTML. A binary body cannot go
// through it.
//
// It streams in chunks rather than reading the whole body, because an
// attachment is arbitrarily large, and it writes a temporary sibling and
// renames only on success -- an interrupted download must not leave a truncated
// file that looks like the real thing. The rename replaces a file already at
// dest: that is the same attachment fetched before.
//
// The sibling is created exclusively and, where the platform can say so,
// without following a link, so a name planted where the .part goes -- a link
// to ~/.bashrc -- is refused rather than written through (B2). That makes a
// .part left by a run killed mid-download block every later one, so a regular
// file there is removed first; anything else is left alone and refused. The
// folder dest is in is the caller's to vouch for: with one other accounts can
// write, a name could still be swapped in between the check and the open.
func (c *Client) Stream(ctx context.Context, path string, q url.Values, dest string, maxBytes int64) (int64, error) {
	part := dest + ".part"
	resp, err := c.Do(ctx, "GET", path, q, nil, "*/*")
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()

	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return 0, fmt.Errorf("cannot write %s: %w", dest, err)
	}
	if err := removeStalePart(part); err != nil {
		return 0, err
	}
	fh, err := createPart(part)
	if err != nil {
		return 0, fmt.Errorf("cannot write %s: %w", dest, err)
	}

	var written int64
	buf := make([]byte, downloadChunk)
	fail := func(e error) (int64, error) {
		fh.Close()
		// The partial file goes, rather than being left to look like a
		// complete one on the next run.
		os.Remove(part)
		return 0, e
	}
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if maxBytes > 0 && written > maxBytes {
				return fail(fmt.Errorf("%w: %s", ErrTooLarge, filepath.Base(dest)))
			}
			if _, err := fh.Write(buf[:n]); err != nil {
				return fail(fmt.Errorf("cannot write %s: %w", dest, err))
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			// Not "cannot write": the disk is fine, the download is what
			// stopped, and a stall says which host it was waiting on.
			return fail(fmt.Errorf("download of %s stopped: %w", dest, readErr))
		}
	}
	if err := fh.Close(); err != nil {
		os.Remove(part)
		return 0, fmt.Errorf("cannot write %s: %w", dest, err)
	}
	if err := os.Rename(part, dest); err != nil {
		os.Remove(part)
		return 0, fmt.Errorf("cannot write %s: %w", dest, err)
	}
	return written, nil
}

// removeStalePart clears the way for createPart. Only a regular file is
// taken to be a leftover download and removed; a link, a folder or a pipe at
// that name is not one antler made, so it is neither removed nor written
// through, and the person is told to look.
func removeStalePart(part string) error {
	fi, err := os.Lstat(part)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("cannot write %s: %w", part, err)
	}
	if !fi.Mode().IsRegular() {
		what := "not a regular file"
		if fi.Mode()&fs.ModeSymlink != 0 {
			what = "a symbolic link"
		}
		return fmt.Errorf("%s is %s, not a download antler left, so antler will neither write through it "+
			"nor remove it. Look at it, remove it, and run the command again", part, what)
	}
	if err := os.Remove(part); err != nil {
		return fmt.Errorf("cannot remove the earlier partial download %s: %w", part, err)
	}
	return nil
}

// createPart opens a new .part for writing, owner-only. O_EXCL fails on any
// name already there, a link included even where O_NOFOLLOW does not exist.
func createPart(part string) (*os.File, error) {
	return os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL|oNoFollow, 0o600)
}

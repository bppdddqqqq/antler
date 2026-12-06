package state

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// The pinned-clone registry: every directory `antler context --init` wrote a
// marker into on this machine, so ./install.sh can enable that clone's
// organisation plugin there.
//
// It exists because a marker cannot be discovered any other way. It lives in
// a clone the tool may never have run in, so finding one means walking the
// disk; and recording it when a command RESOLVES through it would make every
// read write state, which `antler status` and the MCP server promise never
// happens. So only the command that writes a marker records it, and only the
// one that removes it forgets it.
//
// It sits beside the seen file rather than in the cache because it cannot be
// re-fetched: a lost registry is a clone whose skills quietly stop loading.

// pinsVersion is the file's own schema.
const pinsVersion = 1

type pinsFile struct {
	Version int      `json:"version"`
	Clones  []string `json:"clones"`
}

// PinsPath is pins.json beside the seen file.
func PinsPath() string {
	return filepath.Join(filepath.Dir(Path()), "pins.json")
}

// LoadPins never fails: a missing file reads as empty, and an unreadable or
// corrupt one warns once on warn and reads as empty -- bookkeeping never fails
// a command. The answer is absolute directories, cleaned, sorted and unique.
func LoadPins(path string, warn io.Writer) []string {
	pins, err := readPins(path)
	if err != nil {
		if warn != nil {
			fmt.Fprintf(warn, "antler: ignoring unreadable %s: %v\n", path, err)
		}
		return []string{}
	}
	return pins
}

// readPins is LoadPins with the error kept, for the writers: a write over a
// file that does not decode would replace every other clone with one.
func readPins(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	var f pinsFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, err
	}
	return normalisePins(f.Clones), nil
}

func normalisePins(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, d := range in {
		if d == "" || !filepath.IsAbs(d) {
			continue
		}
		d = filepath.Clean(d)
		if !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

// RecordPin adds dir, which must be absolute; recording one already there
// changes nothing. It writes a temporary file and renames it over pins.json,
// mode 0600 in a 0700 directory, so an interrupted write leaves the old list.
func RecordPin(path, dir string) error {
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("%q is not an absolute directory", dir)
	}
	pins, err := readPins(path)
	if err != nil {
		return fmt.Errorf("reading %s: %w", path, err)
	}
	return writePins(path, normalisePins(append(pins, dir)))
}

// ForgetPin removes dir and reports whether it was recorded. Nothing is
// written when it was not.
func ForgetPin(path, dir string) (bool, error) {
	pins, err := readPins(path)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", path, err)
	}
	dir = filepath.Clean(dir)
	kept := pins[:0:0]
	for _, p := range pins {
		if p != dir {
			kept = append(kept, p)
		}
	}
	if len(kept) == len(pins) {
		return false, nil
	}
	return true, writePins(path, kept)
}

func writePins(path string, pins []string) error {
	body, err := json.MarshalIndent(pinsFile{Version: pinsVersion, Clones: pins}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(body, '\n'), 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

package pack

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// RecordName is the install record inside a pack's directory (ruling 10).
// antler writes it after a swap; a pack that ships one is refused, so the
// record always says how THIS machine got the pack.
const RecordName = ".antler-install.json"

// Record is where an installed pack came from, so `pack update` knows how to
// fetch it again and `pack list` can say.
type Record struct {
	Source    string `json:"source"` // "git" | "file"
	URL       string `json:"url,omitempty"`
	Ref       string `json:"ref,omitempty"`
	RefKind   string `json:"refKind,omitempty"`
	Commit    string `json:"commit,omitempty"`
	File      string `json:"file,omitempty"` // the archive's basename
	SHA256    string `json:"sha256,omitempty"`
	Version   string `json:"version"`
	Installed string `json:"installed"` // RFC 3339, UTC
}

// Origin is the spec's spelling for `pack list`: "git <url>@<ref>" or
// "file <name>". The URL is DisplayURL's, never carrying userinfo.
func (r Record) Origin() string {
	switch r.Source {
	case "git":
		if r.Ref == "" {
			return "git " + DisplayURL(r.URL)
		}
		return "git " + DisplayURL(r.URL) + "@" + r.Ref
	case "file":
		return "file " + r.File
	}
	return r.Source
}

// ReadRecord reads dir's install record.
func ReadRecord(dir string) (*Record, error) {
	path := filepath.Join(dir, RecordName)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &r, nil
}

// WriteRecord writes dir's install record, 0600: a git URL can carry a
// user name, and the record is nobody else's to read.
func WriteRecord(dir string, r Record) error {
	raw, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(dir, RecordName)
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	// WriteFile applies the mode only when it creates the file.
	return os.Chmod(path, 0o600)
}

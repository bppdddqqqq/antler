package pack

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// Requires is what a pack needs of the antler reading it. Both keys are
// optional.
type Requires struct {
	Antler string `json:"antler,omitempty"` // ">=MAJOR.MINOR[.PATCH]"
	Schema string `json:"schema,omitempty"` // "major.minor"
}

// Manifest is antler-pack.json, the file that makes a directory a pack.
type Manifest struct {
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description,omitempty"`
	Requires    Requires `json:"requires"`
	Parsed      Version  `json:"-"`
}

// manifestKeys and requiresKeys are the json tags written a second time, on
// purpose: Go's decoder matches keys case-insensitively, so DisallowUnknownFields
// alone would load "Name" as name with nobody told. Checking the raw keys
// exactly is what makes the manifest strict.
var (
	manifestKeys = map[string]bool{"name": true, "version": true, "description": true, "requires": true}
	requiresKeys = map[string]bool{"antler": true, "schema": true}
)

// ParseManifest decodes strictly (DisallowUnknownFields), checks the name
// (CheckName) and the version (ParseVersion). origin names the file in errors.
func ParseManifest(raw []byte, origin string) (*Manifest, error) {
	if err := checkManifestKeys(raw, origin); err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("%s: %w", origin, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: more than one JSON value", origin)
	}
	if err := CheckName(m.Name); err != nil {
		return nil, fmt.Errorf("%s: %w", origin, err)
	}
	v, err := ParseVersion(m.Version)
	if err != nil {
		return nil, fmt.Errorf("%s: version %w", origin, err)
	}
	m.Parsed = v
	return &m, nil
}

// checkManifestKeys refuses any key outside the five the manifest takes,
// compared exactly. A value of the wrong JSON type is left to the typed
// decode, which says so in its own words.
func checkManifestKeys(raw []byte, origin string) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return fmt.Errorf("%s: %w", origin, err)
	}
	var bad []string
	for k := range top {
		if !manifestKeys[k] {
			bad = append(bad, k)
		}
	}
	var req map[string]json.RawMessage
	if r, ok := top["requires"]; ok && json.Unmarshal(r, &req) == nil {
		for k := range req {
			if !requiresKeys[k] {
				bad = append(bad, "requires."+k)
			}
		}
	}
	if len(bad) == 0 {
		return nil
	}
	sort.Strings(bad)
	return fmt.Errorf("%s: unknown key %q; it takes name, version, description and requires (antler, schema) -- a pack needing a newer antler says so with requires.antler", origin, bad[0])
}

// packName is ruling 2: the name is both a directory under packs/ and a
// Claude Code marketplace name, and lowercase-only cannot collide with
// another pack's on a case-insensitive disk.
var packName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// CheckName enforces ruling 2.
func CheckName(name string) error {
	if name == "antler" {
		return fmt.Errorf(`pack name "antler" is reserved: it is the marketplace this checkout's own plugins are registered under`)
	}
	if !packName.MatchString(name) {
		return fmt.Errorf("pack name %q is not usable: lowercase letters, digits and '-', starting with a letter or digit, at most 63 characters", name)
	}
	return nil
}

// requiresAntler is ruling 3's one comparator. Leading zeros are refused for
// the reason config's schemaString gives: "02.0" would compare equal to
// "2.0" and read as different text.
var requiresAntler = regexp.MustCompile(`^>=(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:\.(0|[1-9][0-9]*))?$`)

// CheckRequires compares requires against this build. A higher schema minor
// is a warning, and everything else that fails is an error.
func CheckRequires(m *Manifest, antler string, schema config.SchemaVersion) (warnings []string, err error) {
	if need := m.Requires.Antler; need != "" {
		g := requiresAntler.FindStringSubmatch(need)
		if g == nil {
			return nil, fmt.Errorf(`pack %s: requires.antler %q: write it as ">=MAJOR.MINOR", such as ">=3.0"`, m.Name, need)
		}
		var want [3]int
		for i, s := range g[1:] {
			if s == "" {
				continue
			}
			if want[i], err = strconv.Atoi(s); err != nil {
				return nil, fmt.Errorf(`pack %s: requires.antler %q: write it as ">=MAJOR.MINOR", such as ">=3.0"`, m.Name, need)
			}
		}
		have, err := ParseVersion(antler)
		if err != nil {
			return nil, fmt.Errorf("this antler's version %w", err)
		}
		if have.Compare(Version{Major: want[0], Minor: want[1], Patch: want[2]}) < 0 {
			return nil, fmt.Errorf("pack %s needs antler %s; this is %s -- update antler", m.Name, need, antler)
		}
	}
	if s := m.Requires.Schema; s != "" {
		v, _, err := config.ParseSchemaVersion(json.RawMessage(strconv.Quote(s)))
		if err != nil {
			return nil, fmt.Errorf("pack %s: requires.%w", m.Name, err)
		}
		switch {
		case v.Major > schema.Major:
			return nil, fmt.Errorf("pack %s needs profile schema %s; this antler reads up to %s -- update antler", m.Name, v, schema)
		case v.Major == schema.Major && v.Minor > schema.Minor:
			warnings = append(warnings, fmt.Sprintf("pack %s is written for profile schema %s and this antler reads up to %s; keys it does not know will be ignored with a warning", m.Name, v, schema))
		}
	}
	return warnings, nil
}

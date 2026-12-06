// Package state owns ~/.local/state/antler/seen.json: the last-seen marks, the
// watch list and the chase ledger.
//
// Two rails shape the whole package. Every failure here degrades to "treat it as
// empty" rather than returning an error, because a read command must not fail
// because bookkeeping is unwritable. And a write preserves keys this code does
// not understand -- the Python implementation persists the whole dict it loaded,
// and both binaries are installed at once, so a struct holding only the marks
// would delete the watch list and the ping ledger on the first `antler issue`.
package state

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/envvar"
)

// Version is the on-disk schema.
//
// 2 since phase 2: keys are <source>:<local> refs rather than <kind>:<ident>,
// because a kind cannot say which server it meant. internal/state.Migrate
// rewrites a v1 file on load; there is no downgrade path, which is affordable
// only because the Python implementation that shared this file is gone.
const Version = 2

// State keeps the decoded file plus the order its keys arrived in, so a save
// rewrites the same document rather than an alphabetised copy of it. Go's
// map[string]any would sort the keys and make the file churn every time the
// user switched binaries.
type State struct {
	order []string
	raw   map[string]json.RawMessage
}

// Path is $ANTLER_STATE, else antler/seen.json under $XDG_STATE_HOME, else
// under ~/.local/state.
func Path() string {
	if p := envvar.Get("STATE"); p != "" {
		return expandHome(p)
	}
	base := os.Getenv("XDG_STATE_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return filepath.Join(".local", "state", dirName, "seen.json")
		}
		base = filepath.Join(home, ".local", "state")
	}
	return filepath.Join(base, dirName, "seen.json")
}

// Dir is the directory the seen file lives in, for state of antler's own that
// is not the seen file: what lives there cannot be re-fetched, unlike the
// cache's, so clearing the cache never takes it.
func Dir() string {
	return filepath.Dir(Path())
}

// dirName is the directory the seen file lives in, under the state base.
const dirName = "antler"

func expandHome(p string) string {
	if !strings.HasPrefix(p, "~") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// Load never fails. A missing file is silent; anything else is reported once on
// stderr and then treated as empty, so a bad state file costs a warning rather
// than the command.
func Load(path string, warn io.Writer) *State {
	st := &State{raw: map[string]json.RawMessage{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) && warn != nil {
			fmt.Fprintf(warn, "antler: ignoring unreadable %s: %v\n", path, err)
		}
		return st.normalise()
	}
	order, m, err := decodeOrdered(raw)
	if err != nil {
		if warn != nil {
			fmt.Fprintf(warn, "antler: ignoring unreadable %s: %v\n", path, err)
		}
		return (&State{raw: map[string]json.RawMessage{}}).normalise()
	}
	st.order, st.raw = order, m
	return st.normalise()
}

// decodeOrdered reads a JSON object keeping the key order, which encoding/json
// throws away when decoding into a map.
func decodeOrdered(raw []byte) ([]string, map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		// A state file that is not an object is not a state file.
		return nil, map[string]json.RawMessage{}, nil
	}
	order := []string{}
	out := map[string]json.RawMessage{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		key, ok := kt.(string)
		if !ok {
			return nil, nil, fmt.Errorf("non-string key in state file")
		}
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, nil, err
		}
		if _, seen := out[key]; !seen {
			order = append(order, key)
		}
		out[key] = val
	}
	return order, out, nil
}

func (s *State) get(key string) (json.RawMessage, bool) {
	v, ok := s.raw[key]
	return v, ok
}

// setRaw stores an already-encoded value, so a section that was built in a
// particular order keeps it.
func (s *State) setSectionRaw(key string, order []string, m map[string]json.RawMessage) {
	var b bytes.Buffer
	b.WriteByte('{')
	first := true
	for _, k := range order {
		v, ok := m[k]
		if !ok {
			continue
		}
		if !first {
			b.WriteByte(',')
		}
		first = false
		kb, err := marshalNoEscape(k)
		if err != nil {
			return
		}
		b.Write(bytes.TrimSuffix(kb, []byte("\n")))
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	if _, exists := s.raw[key]; !exists {
		s.order = append(s.order, key)
	}
	s.raw[key] = b.Bytes()
}

// numbersOrdered is a section's numeric entries with their order intact. The
// filtering is the shape contract; the order is what stops the file churning.
func (s *State) numbersOrdered(section string) ([]string, map[string]json.RawMessage) {
	order, m, err := decodeOrdered(s.raw[section])
	if err != nil {
		return nil, map[string]json.RawMessage{}
	}
	var kept []string
	out := map[string]json.RawMessage{}
	for _, k := range order {
		var v any
		dec := json.NewDecoder(bytes.NewReader(m[k]))
		dec.UseNumber()
		if dec.Decode(&v) != nil {
			continue
		}
		// A hand-edited string -- or a bool, which is an int in Python but
		// never a timestamp -- must not reach a comparison and kill a read.
		if _, ok := v.(json.Number); !ok {
			continue
		}
		kept = append(kept, k)
		out[k] = m[k]
	}
	return kept, out
}

// upsert adds or updates one numeric entry, keeping an existing key where it
// already sits and appending a new one, which is what Python's dict does.
func (s *State) upsert(section, key string, v int64) {
	order, m := s.numbersOrdered(section)
	if _, exists := m[key]; !exists {
		order = append(order, key)
	}
	m[key] = json.RawMessage(strconv.FormatInt(v, 10))
	s.setSectionRaw(section, order, m)
}

func (s *State) remove(section, key string) {
	order, m := s.numbersOrdered(section)
	if _, exists := m[key]; !exists {
		return
	}
	delete(m, key)
	var kept []string
	for _, k := range order {
		if k != key {
			kept = append(kept, k)
		}
	}
	s.setSectionRaw(section, kept, m)
}

func (s *State) set(key string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	if _, exists := s.raw[key]; !exists {
		s.order = append(s.order, key)
	}
	s.raw[key] = b
}

// normalise is the shape contract: every map is optional on disk and mandatory
// in memory. A key that is present but the wrong type is replaced where it sits,
// so it keeps its position; a missing one is appended, which is what Python's
// setdefault does.
func (s *State) normalise() *State {
	// The order matters and is Python's: setdefault("version") first, then
	// seen, watch and ping in the order _normalise_state touches them. A fresh
	// file written by either implementation has to look the same, or switching
	// binaries rewrites it for no reason.
	if _, ok := s.get("version"); !ok {
		s.set("version", Version)
	}
	seenOrder, seenVals := s.numbersOrdered("seen")
	s.setSectionRaw("seen", seenOrder, seenVals)
	if _, ok := decodeStrings(s.raw["watch"]); !ok {
		s.set("watch", []string{})
	}
	pingOrder, pingVals := s.numbersOrdered("ping")
	s.setSectionRaw("ping", pingOrder, pingVals)
	return s
}

// numberMap filters the values that feed a timestamp comparison. A hand-edited
// string -- or a stray bool, which is an int in Python but never a timestamp --
// must not reach that comparison and kill a read.
func (s *State) numberMap(key string) map[string]json.Number {
	out := map[string]json.Number{}
	raw, ok := s.get(key)
	if !ok {
		return out
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return out
	}
	for k, v := range m {
		if n, ok := v.(json.Number); ok {
			out[k] = n
		}
	}
	return out
}

func decodeStrings(raw json.RawMessage) ([]string, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, false
	}
	return out, true
}

// Seen returns the marks as epoch millis.
func (s *State) Seen() map[string]int64 { return s.asMillis("seen") }

// Ping returns the chase ledger as epoch millis.
func (s *State) Ping() map[string]int64 { return s.asMillis("ping") }

func (s *State) asMillis(key string) map[string]int64 {
	out := map[string]int64{}
	for k, n := range s.numberMap(key) {
		if f, err := n.Float64(); err == nil {
			out[k] = int64(f)
		}
	}
	return out
}

// Watch returns the pinned refs.
func (s *State) Watch() []string {
	v, _ := decodeStrings(s.raw["watch"])
	return v
}

// SetSeen records one mark, keeping "seen" where it already sits in the file and
// the mark where it already sits inside it.
func (s *State) SetSeen(key string, when int64) { s.upsert("seen", key, when) }

// SetPing records one chase mark.
func (s *State) SetPing(key string, when int64) { s.upsert("ping", key, when) }

// DeletePing clears one, leaving the rest in order.
func (s *State) DeletePing(key string) { s.remove("ping", key) }

// Marshal renders the file the way Python's json.dump(indent=2) does, in the
// original key order, with a trailing newline.
func (s *State) Marshal() ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("{\n")
	for i, key := range s.order {
		val, ok := s.raw[key]
		if !ok {
			continue
		}
		if i > 0 {
			b.WriteString(",\n")
		}
		k, err := marshalNoEscape(key)
		if err != nil {
			return nil, err
		}
		b.WriteString("  ")
		b.Write(bytes.TrimSuffix(k, []byte("\n")))
		b.WriteString(": ")
		pretty, err := indentValue(val)
		if err != nil {
			return nil, err
		}
		b.Write(pretty)
	}
	b.WriteString("\n}\n")
	return b.Bytes(), nil
}

func marshalNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// indentValue re-indents one value to sit under a two-space key, matching
// json.dump(indent=2).
//
// json.Indent rather than a decode-and-re-encode, because the latter goes
// through a Go map and sorts: the marks inside "seen" came out alphabetised
// while Python kept the order they were first recorded in, and the file churned
// every time the two binaries took turns.
func indentValue(raw json.RawMessage) ([]byte, error) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, raw, "  ", "  "); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// Save writes through a temporary sibling: a crash must not leave a truncated
// seen.json. A failure is reported and swallowed, for the same reason Load never
// fails.
//
// The FIRST save that turns a v1 file into v2 backs up the v1 bytes to
// path+".v1.bak", once, before the rename. The Python build some of this
// team's machines still run off PATH during the v1->v2 cutover can only read
// v1 -- Migrate has no downgrade path -- so this is the one faithful copy a
// person can point Python back at without losing what it had recorded.
func (s *State) Save(path string, warn io.Writer) {
	body, err := s.Marshal()
	if err != nil {
		if warn != nil {
			fmt.Fprintf(warn, "antler: could not save %s: %v\n", path, err)
		}
		return
	}
	backupV1Once(path, body, warn)
	tmp := path + ".tmp"
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		if warn != nil {
			fmt.Fprintf(warn, "antler: could not save %s: %v\n", path, err)
		}
		return
	}
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		if warn != nil {
			fmt.Fprintf(warn, "antler: could not save %s: %v\n", path, err)
		}
		return
	}
	if err := os.Rename(tmp, path); err != nil && warn != nil {
		fmt.Fprintf(warn, "antler: could not save %s: %v\n", path, err)
	}
}

// backupV1Once copies the v1 bytes still on disk to path+".v1.bak" the first
// time a save is about to replace them with v2, so the copy is the LAST v1
// state a person had rather than whatever migrateKey happened to produce.
//
// Every precondition degrades to "do nothing" rather than an error, matching
// this package's own rule that bookkeeping never fails a read (or, here, a
// write that merely happens to migrate): no existing file means there is
// nothing to preserve, a file that will not decode is not confidently a v1
// state file, and a backup that already exists is left alone so a SECOND
// migrating save (there is at most one) cannot clobber the original with
// whatever the file looked like by the time it ran.
func backupV1Once(path string, newBody []byte, warn io.Writer) {
	existing, err := os.ReadFile(path)
	if err != nil {
		return
	}
	oldVersion, ok := decodedVersion(existing)
	if !ok || oldVersion != 1 {
		return
	}
	newVersion, ok := decodedVersion(newBody)
	if !ok || newVersion != 2 {
		return
	}
	bak := path + ".v1.bak"
	if _, err := os.Stat(bak); err == nil {
		return
	}
	if err := os.WriteFile(bak, existing, 0o600); err != nil && warn != nil {
		fmt.Fprintf(warn, "antler: could not back up %s to %s before migrating it: %v\n", path, bak, err)
	}
}

// decodedVersion reads a document's "version" key. Absent reads as 1 -- the
// same default (*State).normalise uses for a file that predates the key
// existing at all -- and ok is false only when the bytes do not decode as a
// JSON object, which means "not a state file" rather than "a v1 one".
func decodedVersion(raw []byte) (version int, ok bool) {
	var probe struct {
		Version *int `json:"version"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return 0, false
	}
	if probe.Version == nil {
		return 1, true
	}
	return *probe.Version, true
}

// ---------- the timestamp funnel ----------

var isoOffset = regexp.MustCompile(`([+-]\d\d):(\d\d)$`)

var epochFormats = []string{
	"2006-01-02T15:04:05.999999-0700",
	"2006-01-02T15:04:05-0700",
	"2006-01-02T15:04:05.999999",
	"2006-01-02T15:04:05",
}

// Epoch puts Bitbucket's epoch-millis and Jira's ISO-8601 stamps on one scale.
// Everything that compares timestamps goes through here, so a disagreement
// anywhere else is impossible rather than merely unlikely. Unparseable is 0,
// which reads as "no information" downstream.
func Epoch(v any) int64 { return epochIn(v, time.Local) }

func epochIn(v any, loc *time.Location) int64 {
	switch n := v.(type) {
	case nil:
		return 0
	case int:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	case json.Number:
		if f, err := n.Float64(); err == nil {
			return int64(f)
		}
		return 0
	}
	s, ok := v.(string)
	if !ok {
		return 0
	}
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	s = isoOffset.ReplaceAllString(strings.ReplaceAll(s, "Z", "+0000"), "$1$2")
	for _, f := range epochFormats {
		// A stamp with no zone is resolved against this machine's zone, as
		// Python's naive datetime.astimezone() does.
		t, err := time.ParseInLocation(f, s, loc)
		if err != nil {
			continue
		}
		return t.UnixMilli()
	}
	return 0
}

// SetWatch replaces the pinned refs, keeping "watch" where it already sits in
// the file.
func (s *State) SetWatch(refs []string) {
	if refs == nil {
		refs = []string{}
	}
	s.set("watch", refs)
}

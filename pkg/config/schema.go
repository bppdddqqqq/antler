package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// SchemaVersion is a profile's declared schema, major.minor.
//
// A minor adds: a new optional field, a new section option, a new allowed
// value -- so a document of a higher minor of a major this build reads still
// loads. A major changes: a removed or renamed field, a changed meaning, a
// field becoming required -- so a higher major is refused.
type SchemaVersion struct{ Major, Minor int }

func (v SchemaVersion) String() string { return fmt.Sprintf("%d.%d", v.Major, v.Minor) }

// Less orders by major, then minor.
func (v SchemaVersion) Less(w SchemaVersion) bool {
	if v.Major != w.Major {
		return v.Major < w.Major
	}
	return v.Minor < w.Minor
}

// CurrentSchema is the newest schema this build reads.
var CurrentSchema = SchemaVersion{3, 7}

// oldestSchemaMajor is the oldest major still read.
//
// There is no v1 shim: the Go port was unreleased and the only profile that
// ever existed at 1 was migrated with the change that introduced 2.
//
// 3 added Source.Contract and Source.Version. A schema-2 document needs no
// migration and gets none -- it simply leaves both empty, which is D11's
// unpinned case, so the zero value IS the answer. That is why both majors
// load rather than 2 being rewritten on read. 2 was only ever spelled as an
// integer, so 2.0 is the only version of it there is.
const oldestSchemaMajor = 2

// schemaString is the string spelling: no leading zero, no sign, no third
// part. "03.0" and "3.00" would compare equal to "3.0" and read as different
// text, which is a disagreement nobody should have to notice.
var schemaString = regexp.MustCompile(`^([1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

// ParseSchemaVersion reads the raw "schema" value. legacy is true for the
// integer spelling (2, 3), which every profile written before minors existed
// carries and which the unknown-key walk treats leniently.
func ParseSchemaVersion(raw json.RawMessage) (v SchemaVersion, legacy bool, err error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return v, false, fmt.Errorf(`missing "schema"; write it as "major.minor", such as "3.0"`)
	}
	notAVersion := fmt.Errorf(`schema %s is not a version; write it as "major.minor", such as "3.0"`, showValue(string(raw)))
	switch {
	case raw[0] == '"':
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return v, false, notAVersion
		}
		m := schemaString.FindStringSubmatch(s)
		if m == nil {
			return v, false, notAVersion
		}
		maj, err1 := strconv.Atoi(m[1])
		min, err2 := strconv.Atoi(m[2])
		if err1 != nil || err2 != nil {
			return v, false, notAVersion
		}
		return SchemaVersion{maj, min}, false, nil
	case raw[0] == '-' || (raw[0] >= '0' && raw[0] <= '9'):
		var n json.Number
		if json.Unmarshal(raw, &n) != nil {
			return v, false, notAVersion
		}
		// 3.1 and 3.10 are the same number, so a number with a fraction
		// cannot carry a minor; say how to write what was meant.
		if bytes.ContainsAny(raw, ".eE") {
			return v, false, fmt.Errorf(`schema %s is a number; write it as a string, "%s"`, showValue(string(raw)), showValue(string(raw)))
		}
		maj, err := strconv.Atoi(string(raw))
		if err != nil || maj < 0 {
			return v, false, notAVersion
		}
		return SchemaVersion{maj, 0}, true, nil
	default:
		return v, false, notAVersion
	}
}

// profileKey is one key a profile may carry. Path uses "*" for a map entry:
// "sources.*.host". Since is the schema that introduced it.
type profileKey struct {
	Path  string
	Since SchemaVersion
}

// profileKeys is every key a profile may carry, and the schema that
// introduced it. It is the decoder's json tags written down a second time on
// purpose: Go's decoder matches keys case-insensitively and drops unknown
// ones without a word, so "credentialkey" would load as credentialKey and
// "requestPerSecond" would vanish. "schema" is here although Document.Schema
// is json:"-", because parseDocument reads it from the raw value.
//
// The contents of "defaults" and "settings" are not listed: they are settings
// sections keyed by source kind, and their keys belong to each command.
var profileKeys = []profileKey{
	{"schema", SchemaVersion{3, 0}},
	{"name", SchemaVersion{3, 0}},
	{"confidential", SchemaVersion{3, 0}},
	{"description", SchemaVersion{3, 0}},
	{"sources", SchemaVersion{3, 0}},
	{"organisations", SchemaVersion{3, 0}},
	{"projects", SchemaVersion{3, 0}},

	{"sources.*.kind", SchemaVersion{3, 0}},
	{"sources.*.host", SchemaVersion{3, 0}},
	{"sources.*.credentialKey", SchemaVersion{3, 0}},
	{"sources.*.contract", SchemaVersion{3, 0}},
	{"sources.*.version", SchemaVersion{3, 0}},
	{"sources.*.public", SchemaVersion{3, 0}},
	{"sources.*.sharedDomain", SchemaVersion{3, 0}},
	{"sources.*.requestsPerSecond", SchemaVersion{3, 0}},

	{"organisations.*.roles", SchemaVersion{3, 0}},
	{"organisations.*.alwaysShowFields", SchemaVersion{3, 0}},
	{"organisations.*.defaults", SchemaVersion{3, 0}},
	{"organisations.*.trace", SchemaVersion{3, 1}},
	{"organisations.*.extends", SchemaVersion{3, 2}},

	{"projects.*.organisation", SchemaVersion{3, 0}},
	{"projects.*.roots", SchemaVersion{3, 0}},
	{"projects.*.settings", SchemaVersion{3, 0}},
}

// schemaTwoReadsAs is the key set a schema-2 document is checked against.
// 3 only added two optional fields (contract, version), which a schema-2
// document was already allowed to carry, so 2 reads with 3.0's keys.
var schemaTwoReadsAs = SchemaVersion{3, 0}

// knownProfileKeys is the set of paths readable at v: every key introduced in
// v's major at or below min(v, CurrentSchema).
func knownProfileKeys(v SchemaVersion) map[string]bool {
	if v.Major == oldestSchemaMajor {
		v = schemaTwoReadsAs
	}
	return knownKeysAt(profileKeys, v)
}

// knownKeysAt is the set of paths in keys readable at v: every key
// introduced in v's major at or below min(v, CurrentSchema).
func knownKeysAt(keys []profileKey, v SchemaVersion) map[string]bool {
	if CurrentSchema.Less(v) {
		v = CurrentSchema
	}
	known := map[string]bool{}
	for _, k := range keys {
		if k.Since.Major == v.Major && !v.Less(k.Since) {
			known[k.Path] = true
		}
	}
	return known
}

// showValue is untrusted text -- a key path, a value, a file name -- as a
// message prints it: as written when every rune is printable, quoted (so
// escaped) otherwise. Such text is a document author's, and a newline, a
// carriage return, a line separator or a bidi override in it would otherwise
// let it forge a line of antler's own format -- in a warning a project config
// in a clone prints on every command. render.Guard does not stop this: it
// passes newlines on purpose. Ordinary text is unchanged, so no existing
// message moves. Every value a message in this package echoes from a
// document goes through here (or through %q).
func showValue(p string) string {
	if strings.ContainsFunc(p, unsafeRune) {
		return strconv.Quote(p)
	}
	return p
}

// ShowValue is showValue for a printer outside this package: anything that
// prints a value this package read from a document -- Catalog.Origin, a
// Document's Origin or Name -- shows it through here.
func ShowValue(s string) string { return showValue(s) }

// unsafeRune is the one definition of a rune that may not reach a message
// raw, or a name or a file name a document or a pack supplies: anything
// unicode.IsPrint refuses -- controls, line and paragraph separators, format
// characters such as a bidi override, and every space but U+0020. showValue
// quotes on it; a project config's primary and roots, and a pack's file
// names, are refused on it. One predicate, so "shown escaped" and
// "refused" can never disagree about a rune.
func unsafeRune(r rune) bool { return !unicode.IsPrint(r) }

// SafeName reports whether s holds no rune unsafeRune refuses.
func SafeName(s string) bool { return !strings.ContainsFunc(s, unsafeRune) }

// showValues is showValue over a list.
func showValues(ps []string) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = showValue(p)
	}
	return out
}

// shownError is an error whose text has been through showValue, still
// unwrapping to the original. encoding/json's type errors name the field
// by its full path, map keys included, so a decode error echoes the
// document's own key names.
type shownError struct{ err error }

func (e shownError) Error() string { return showValue(e.err.Error()) }
func (e shownError) Unwrap() error { return e.err }

// showErr wraps err so that its text is shown as showValue shows a value.
func showErr(err error) error {
	if err == nil {
		return nil
	}
	return shownError{err}
}

// keyTable is one kind of document as the key walk sees it. Profiles and
// project configs share the walk, so a key refused by spelling, by case or by
// repetition in one is refused the same way in the other.
type keyTable struct {
	// noun names the document's own top level in a hint: "the profile".
	noun string
	keys []profileKey
	// sections are the top-level keys whose objects are key-checked, and the
	// noun a hint names that object by.
	sections map[string]string
	// keyed marks a section that is a map of named entries, each an object
	// whose fields are checked (sources.<n>.<field>, pattern "sources.*.f").
	// A section not marked is ONE object whose fields are checked
	// (organisations.<field>).
	keyed map[string]bool
	// deepDuplicates are sections in which a repeated key is refused at
	// every depth, not only where the key walk checks names. See
	// duplicateKeys for why profiles have none.
	deepDuplicates map[string]bool
}

// keyedSections are the top-level maps whose entries are key-checked, and
// the noun a refusal names an entry by.
var keyedSections = map[string]string{
	"sources":       "a source",
	"organisations": "an organisation",
	"projects":      "a project",
}

// profileTable is the profile document for the key walk.
var profileTable = keyTable{
	noun:     "the profile",
	keys:     profileKeys,
	sections: keyedSections,
	keyed:    map[string]bool{"sources": true, "organisations": true, "projects": true},
}

// walkKeys calls visit for every key at the top level and in each of tbl's
// sections, with its concrete path ("sources.acme-jira.credentialkey") and
// its table pattern ("sources.*.credentialkey"). The pattern is built here
// rather than parsed back out of the path, because an entry's name may
// itself hold a dot.
//
// A section or entry that is not a JSON object is skipped rather than
// reported: the typed decode refuses it with its own error, and saying so
// twice would bury the real problem under a second one.
func walkKeys(top map[string]json.RawMessage, tbl keyTable, visit func(path, pattern, key string)) {
	fieldsOf := func(raw json.RawMessage, path, pattern string) {
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil {
			return
		}
		for f := range fields {
			visit(path+"."+f, pattern+"."+f, f)
		}
	}
	for k, raw := range top {
		visit(k, k, k)
		if _, ok := tbl.sections[k]; !ok {
			continue
		}
		if !tbl.keyed[k] {
			fieldsOf(raw, k, k)
			continue
		}
		var entries map[string]json.RawMessage
		if json.Unmarshal(raw, &entries) != nil {
			continue
		}
		for name, entry := range entries {
			fieldsOf(entry, k+"."+name, k+".*")
		}
	}
}

// unknownKeys returns the concrete paths not in known, sorted. Only a known
// top-level section is descended into: an unknown one is reported whole.
func unknownKeys(top map[string]json.RawMessage, tbl keyTable, known map[string]bool) []string {
	var bad []string
	walkKeys(top, tbl, func(path, pattern, _ string) {
		section, _, nested := strings.Cut(pattern, ".")
		if nested && !known[section] {
			return
		}
		if !known[pattern] {
			bad = append(bad, path)
		}
	})
	sort.Strings(bad)
	return bad
}

// caseVariantKeys returns one line per key that differs from a key this
// build decodes ONLY in case, sorted. Go's decoder folds case, so such a key
// is read into the field whatever the key walk says about it: warning that
// it is "ignored" -- at a higher minor, or under the integer spelling's
// leniency -- would be false, and "Trace" would opt an organisation in. It
// is compared with every key in the table, whatever its Since, because the
// decoder fills a field without asking which schema introduced it.
//
// The comparison is strings.EqualFold because encoding/json's own folding
// is documented as identical to bytes.EqualFold. ToLower is NOT the same:
// the long s (U+017F) and the Kelvin sign (U+212A) survive it, while the
// decoder folds them to "s" and "k", so "hoſt" would override "host".
func caseVariantKeys(top map[string]json.RawMessage, tbl keyTable) []string {
	exact := map[string]bool{}
	for _, k := range tbl.keys {
		exact[k.Path] = true
	}
	var lines []string
	walkKeys(top, tbl, func(path, pattern, _ string) {
		if exact[pattern] {
			return
		}
		for _, k := range tbl.keys {
			if !strings.EqualFold(pattern, k.Path) {
				continue
			}
			field := k.Path[strings.LastIndexByte(k.Path, '.')+1:]
			lines = append(lines, fmt.Sprintf("%s: keys are case-sensitive; write it as %q", showValue(path), field))
			return
		}
	})
	sort.Strings(lines)
	return lines
}

// duplicateKeys returns one line per key that appears more than once in one
// object -- "sources.s.host: appears twice" -- at each level the key walk
// covers: the top level, the entry names of a keyed section, and each
// entry's -- or an unkeyed section's -- own fields. Sorted, each once, with
// the path already passed through showValue, since a line is only printed.
//
// In a deepDuplicates section a key that differs from a sibling only by
// case folding is refused too ("...: repeats \"a\" in another case"): a
// command that decodes the section into a struct reads either through
// encoding/json's folding, so it is a repeat by another spelling.
//
// The raw map the walk reads keeps only the LAST of a repeated key, while
// encoding/json decodes every one -- merging a repeated object into the same
// struct -- so an earlier block would be decoded and never key-checked.
// Inside a profile's defaults and settings a repeat is not judged here, as
// their keys are not: they belong to each command, and a profile is
// something a person chose to install. A project config is different: one
// in a clone is untrusted input somebody reviews before using, and a repeat
// inside its settings means the value reviewed (the first) is not the value
// applied (the last), so tbl.deepDuplicates checks its settings at every
// depth.
//
// Malformed JSON yields nothing: the caller has already decoded the
// document once, and its own error is the one worth reading.
func duplicateKeys(raw []byte, tbl keyTable) []string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	found := map[string]string{} // path -> what is wrong with it
	// value consumes one JSON value. level says what its keys are: 0 the top
	// level, 1 a section's entry names, 2 an entry's fields, 3 checked at
	// this and every depth below, -1 unchecked.
	var value func(path string, level int) error
	value = func(path string, level int) error {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		switch tok {
		case json.Delim('{'):
			seen := map[string]bool{}
			var keys []string // in order, for the case-fold check
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return err
				}
				k, _ := kt.(string)
				child, childLevel := k, -1
				if level > 0 {
					child = path + "." + k
				}
				switch level {
				case 0:
					if _, ok := tbl.sections[k]; ok {
						childLevel = 2
						if tbl.keyed[k] {
							childLevel = 1
						}
					}
					if tbl.deepDuplicates[k] {
						childLevel = 3
					}
				case 1:
					childLevel = 2
				case 3:
					childLevel = 3
				}
				if level >= 0 {
					if seen[k] {
						found[child] = "appears twice"
					} else if level == 3 {
						for _, prev := range keys {
							if strings.EqualFold(prev, k) {
								found[child] = fmt.Sprintf("repeats %s in another case; keys are case-sensitive", strconv.Quote(prev))
								break
							}
						}
					}
					seen[k] = true
					keys = append(keys, k)
				}
				if err := value(child, childLevel); err != nil {
					return err
				}
			}
			_, err = dec.Token() // the closing brace
			return err
		case json.Delim('['):
			elem := -1
			if level == 3 {
				elem = 3
			}
			for dec.More() {
				if err := value(path, elem); err != nil {
					return err
				}
			}
			_, err = dec.Token()
			return err
		}
		return nil
	}
	if value("", 0) != nil {
		return nil
	}
	paths := make([]string, 0, len(found))
	for p := range found {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = showValue(p) + ": " + found[p]
	}
	return out
}

// knownKeysHint names the object an unknown path sits in and the keys that
// object takes, quoted: "a source takes \"contract\", \"credentialKey\", ...".
func knownKeysHint(path string, tbl keyTable, known map[string]bool) string {
	noun, prefix := tbl.noun, ""
	if i := strings.IndexByte(path, '.'); i >= 0 {
		section := path[:i]
		noun, prefix = tbl.sections[section], section+"."
		if tbl.keyed[section] {
			prefix += "*."
		}
	}
	var keys []string
	for k := range known {
		rest, ok := strings.CutPrefix(k, prefix)
		if ok && !strings.Contains(rest, ".") {
			keys = append(keys, `"`+rest+`"`)
		}
	}
	sort.Strings(keys)
	return noun + " takes " + strings.Join(keys, ", ")
}

// checkProfileKeys applies the key walk's verdict for a document at v: nil
// warnings and nil error when every key is known; warnings for a newer minor
// or the lenient integer spelling; a refusal naming every unknown key
// otherwise.
func checkProfileKeys(top map[string]json.RawMessage, v SchemaVersion, legacy bool, origin string) ([]string, error) {
	origin = showValue(origin)
	// Refused at every schema, before any leniency below: a case variant
	// is decoded, so it cannot honestly be called ignored.
	if variants := caseVariantKeys(top, profileTable); len(variants) > 0 {
		return nil, fmt.Errorf("profile %s, schema %s:\n  %s", origin, v, strings.Join(variants, "\n  "))
	}
	known := knownProfileKeys(v)
	bad := unknownKeys(top, profileTable, known)
	if len(bad) == 0 {
		return nil, nil
	}
	switch {
	case CurrentSchema.Less(v):
		return []string{higherMinorWarning("profile", origin, v, bad)}, nil
	case legacy:
		// Ruling 1: an integer schema was written before keys were checked,
		// and an installed copy of one carries a dead key today. Refusing it
		// would take every command down, the re-import included.
		var warnings []string
		for _, k := range bad {
			warnings = append(warnings, fmt.Sprintf(`profile %s: %s is not a profile key and is ignored; a profile that says "schema": "%s" has it refused, so check its spelling`,
				origin, showValue(k), CurrentSchema))
		}
		return warnings, nil
	default:
		return nil, unknownKeysError("profile", origin, v, bad, func(k string) string {
			return knownKeysHint(k, profileTable, known)
		})
	}
}

// higherMinorWarning is the one warning a document of a newer minor gets for
// the keys this build cannot read. A newer minor only adds optional keys, so
// what this build cannot read is ignored -- and said, because ignoring it
// silently is how a setting stops applying with nobody knowing why. kind is
// "profile" or "project config".
func higherMinorWarning(kind, origin string, v SchemaVersion, bad []string) string {
	return fmt.Sprintf("%s %s is schema %s and this antler reads up to %s; ignoring %s -- an antler that reads schema %s understands them",
		kind, origin, v, CurrentSchema, strings.Join(showValues(bad), ", "), v)
}

// unknownKeysError refuses every unknown key at a minor this build knows,
// one per line, each with hint's answer.
func unknownKeysError(kind, origin string, v SchemaVersion, bad []string, hint func(path string) string) error {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: unknown keys at schema %s (a typo?):", kind, origin, v)
	for _, k := range bad {
		fmt.Fprintf(&b, "\n  %s -- %s", showValue(k), hint(k))
	}
	return fmt.Errorf("%s", b.String())
}

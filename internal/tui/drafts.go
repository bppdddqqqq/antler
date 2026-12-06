package tui

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// Drafts are what a person typed for a write that did not go out (G-S1): the
// send failed, the preview refused, or the modal was closed before the write
// was sent. Before them, "any key to close" threw the text away, and the
// editor's temp file was already gone.
//
// A draft is local scratch, never shared state, so no gate stands in front of
// it -- the same reasoning that makes a download a read. It holds ONLY what
// was typed above the scissors line: under it a template may quote a parent
// comment or diff lines, which is server content, and the editor's temp file
// for the life of one edit is the one place this tool puts that on disk
// (--no-quote-context closes it). A draft outlives the edit, so it must not
// carry any.

// DraftStore is where drafts are kept: Dir is the state directory's
// antler/drafts, or "" to keep none, and Org is the acting organisation's
// name, which a draft for one of its rows is filed under. internal/cli
// answers both -- this package cannot import internal/state
// (TestTheTUICannotAdvanceASeenMark) -- and both are the session's.
type DraftStore struct {
	Dir string
	Org string
}

// draftRef names a draft: the organisation, the action and its target. Not
// the clone the TUI was started in, so two clones of one organisation share
// it. org is "" for the acting organisation, as everywhere in this package,
// and DraftStore.Org names it when the file is chosen.
type draftRef struct {
	org    string
	action string
	// target is what the action is on, as a person would name it: a pull
	// request ("PROJ/repo#823"), a comment on it ("PROJ/repo#823/501"), a
	// line ("PROJ/repo#823 src/app.go:40"), a branch or a project.
	target string
	// base is, for a write that REPLACES the server's text rather than adding
	// to it -- an edit -- the hash of the text its template was built on
	// (editBase), and "" for every other. It is not part of the name: it is
	// kept in the draft, and a draft is offered only while the server's text
	// still hashes the same. Offered after a teammate's rewrite, a draft of an
	// edit became the edit's text, and a title-only change sent the old
	// description back over the new one, with nothing on screen to say so
	// (C1). A comment or a create adds; there is nothing of the server's for
	// it to undo.
	base string
}

// editBase is the base a draft of an edit is kept against: the pull
// request's title and description as the template was built from them.
func editBase(title, description string) string {
	sum := sha256.Sum256([]byte(title + "\x00" + description))
	return hex.EncodeToString(sum[:])
}

func (r draftRef) zero() bool { return r.action == "" }

// path is the file r is kept in, or "" when the store keeps nothing. The
// name leads with the action and the target, so a person listing the
// directory can tell the drafts apart; the hash is what makes it unique,
// since the readable half is cut and its punctuation folded.
//
// An edit's name ends with its base as well, so a draft of an edit begun on
// one version of the text never overwrites one begun on another: with one
// file per action and target, the newer edit's unsent text replaced the
// older draft that was not offered, and a person who had not copied from it
// lost it.
func (s DraftStore) path(r draftRef) string {
	stem := s.stem(r)
	if stem == "" {
		return ""
	}
	if r.base != "" {
		return stem + "-" + r.base[:min(12, len(r.base))] + ".md"
	}
	return stem + ".md"
}

// stem is the path of every draft of r's action and target, less its base and
// its extension, or "" when the store keeps nothing.
func (s DraftStore) stem(r draftRef) string {
	if s.Dir == "" || r.zero() {
		return ""
	}
	org := r.org
	if org == "" {
		org = s.Org
	}
	sum := sha256.Sum256([]byte(org + "\x00" + r.action + "\x00" + r.target))
	slug := draftSlug(r.action + "-" + r.target)
	return filepath.Join(s.Dir, slug+"-"+hex.EncodeToString(sum[:])[:12])
}

// draftSlug is s with everything but letters, digits, dots and dashes turned
// into a dash, cut to a length a directory listing can show.
func draftSlug(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := b.String()
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}

// A draft that needs more said about it than its text starts with one line of
// antler's own, which loadDraft takes off again:
//
//	<!-- antler draft: base=<editBase> may-have-gone-out -->
//
// base is draftRef.base. may-have-gone-out marks text whose write may have
// reached the server -- one still in flight when the TUI quit, or a send the
// transport answered with ErrMayHaveLanded -- so that sending it again may
// post it twice (M3). In the file rather than beside it, so the text and what
// is said about it are renamed into place together. A draft with nothing said
// about it has no such line, and is the text alone.
const (
	draftHeaderOpen  = "<!-- antler draft:"
	draftHeaderClose = "-->"
	draftMaySent     = "may-have-gone-out"
)

// keptDraft is a draft as it was read back.
type keptDraft struct {
	text, path string
	// base is the base it was kept against ("" for text that adds).
	base string
	// maySent is whether its write may already have gone out.
	maySent bool
}

// draftHeader is the line a draft with something said about it starts with,
// or "".
func draftHeader(base string, maySent bool) string {
	var fields []string
	if base != "" {
		fields = append(fields, "base="+base)
	}
	if maySent {
		fields = append(fields, draftMaySent)
	}
	if len(fields) == 0 {
		return ""
	}
	return draftHeaderOpen + " " + strings.Join(fields, " ") + " " + draftHeaderClose + "\n"
}

// readDraftHeader takes a draft's header line off raw, if it starts with one.
func readDraftHeader(raw string) (d keptDraft) {
	d.text = raw
	first, rest, _ := strings.Cut(raw, "\n")
	first = strings.TrimRight(first, "\r")
	if !strings.HasPrefix(first, draftHeaderOpen) || !strings.HasSuffix(first, draftHeaderClose) {
		return d
	}
	for _, f := range strings.Fields(strings.TrimSuffix(strings.TrimPrefix(first, draftHeaderOpen), draftHeaderClose)) {
		if v, ok := strings.CutPrefix(f, "base="); ok {
			d.base = v
		}
		if f == draftMaySent {
			d.maySent = true
		}
	}
	d.text = rest
	return d
}

// mayHaveLanded is whether a write that failed may have reached the server
// anyway: the transport's own word for a send it cannot vouch for either way.
func mayHaveLanded(err error) bool { return errors.Is(err, transport.ErrMayHaveLanded) }

// saveDraft keeps text as r's draft, readable by nobody else, and answers
// where. maySent marks a write that may already have gone out. It is written
// beside its final name and renamed over it, so a failure part-way leaves the
// last draft whole rather than half of this one.
func saveDraft(s DraftStore, r draftRef, text string, maySent bool) (string, error) {
	path := s.path(r)
	if path == "" {
		return "", nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	part := path + ".part"
	if err := os.WriteFile(part, []byte(draftHeader(r.base, maySent)+text), 0o600); err != nil {
		os.Remove(part)
		return "", err
	}
	// WriteFile keeps an existing file's mode, so a .part left behind by
	// another umask is made 0600 here rather than trusted.
	if err := os.Chmod(part, 0o600); err != nil {
		os.Remove(part)
		return "", err
	}
	if err := os.Rename(part, path); err != nil {
		os.Remove(part)
		return "", err
	}
	return path, nil
}

// loadDraft is r's draft, if there is one: for an edit, the newest kept
// against r's base. A draft that cannot be read is no draft: bookkeeping
// never stops the editor opening. Whether it may be offered is the caller's
// to judge (offers).
func loadDraft(s DraftStore, r draftRef) (keptDraft, bool) {
	if r.base != "" {
		for _, d := range editDrafts(s, r) {
			if d.base == r.base {
				return d, true
			}
		}
		return keptDraft{}, false
	}
	return readDraft(s.path(r))
}

// readDraft is the draft kept in path, if it holds one.
func readDraft(path string) (keptDraft, bool) {
	if path == "" {
		return keptDraft{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return keptDraft{}, false
	}
	d := readDraftHeader(string(raw))
	if strings.TrimSpace(d.text) == "" {
		return keptDraft{}, false
	}
	d.path = path
	return d, true
}

// editDrafts is every draft of r's edit, whatever base it was kept against,
// newest first; none for text that adds. A draft kept before an edit's base
// was in its name is among them, under the name without one.
func editDrafts(s DraftStore, r draftRef) []keptDraft {
	stem := s.stem(r)
	if r.base == "" || stem == "" {
		return nil
	}
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		return nil
	}
	name := filepath.Base(stem)
	type dated struct {
		keptDraft
		at time.Time
	}
	var found []dated
	for _, e := range entries {
		n := e.Name()
		if !strings.HasSuffix(n, ".md") || (n != name+".md" && !strings.HasPrefix(n, name+"-")) {
			continue
		}
		d, ok := readDraft(filepath.Join(s.Dir, n))
		if !ok {
			continue
		}
		var at time.Time
		if info, err := e.Info(); err == nil {
			at = info.ModTime()
		}
		found = append(found, dated{d, at})
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].at.After(found[j].at) })
	out := make([]keptDraft, len(found))
	for i, f := range found {
		out[i] = f.keptDraft
	}
	return out
}

// olderDrafts is every draft of r's edit kept against another base than r's,
// newest first: text edited from a version of the pull request that is no
// longer the server's, which is never offered and never deleted for the
// person.
func olderDrafts(s DraftStore, r draftRef) []keptDraft {
	var out []keptDraft
	for _, d := range editDrafts(s, r) {
		if d.base != r.base {
			out = append(out, d)
		}
	}
	return out
}

// offers is whether d may be offered as r's text: always for text that adds,
// and for an edit only while the server's text is still what d was edited
// from. A draft of an edit kept before bases were recorded has none, and is
// not offered either: nothing says what it would undo.
func (d keptDraft) offers(r draftRef) bool { return d.base == r.base }

// dropDraft deletes r's draft, once its text went out or was emptied; one
// that is not there is already gone. A draft of an edit from before the
// server's text changed is not r's to drop: it was never offered, so what
// went out was not it, and the person was told where it is kept.
func dropDraft(s DraftStore, r draftRef) {
	if r.base != "" {
		for _, d := range editDrafts(s, r) {
			if d.base == r.base {
				os.Remove(d.path)
			}
		}
		return
	}
	if path := s.path(r); path != "" {
		os.Remove(path)
	}
}

// draftText is what a draft keeps of a saved buffer: what is above the
// scissors line, and nothing from it down (see the top of this file).
func draftText(raw string) string {
	text := strings.TrimRight(aboveScissors(raw), "\n \t")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return text + "\n"
}

// draftNote is written under the scissors of a template opened on a draft,
// so the person sees where the text came from and how to be rid of it.
const draftNote = "# Above is a draft you saved earlier (%s). " +
	"Delete everything above the scissors line and save to discard it."

// maySentNote leads that note for a draft whose write may already have gone
// out: sent again unchecked, a comment is posted twice on a shared server.
const maySentNote = "# This write may have gone out; check before sending."

// olderDraftNote is written under the scissors of an edit opened while a
// draft of it from before the server's text changed is kept.
const olderDraftNote = "# A draft of this edit from before the description changed is in %s%s. " +
	"It is not used: sent, it would undo that change. " +
	"Text you leave unsent here is kept beside it."

// withDraft is template with what is above its scissors line replaced by a
// draft, and the note saying so under the line.
func withDraft(template string, d keptDraft) string {
	note := fmt.Sprintf(draftNote, shortPath(d.path))
	if d.maySent {
		note = maySentNote + "\n" + note
	}
	_, below, ok := cutAtScissors(template)
	if !ok {
		return strings.TrimRight(d.text, "\n") + "\n\n" + template
	}
	return strings.TrimRight(d.text, "\n") + "\n\n" + scissors + "\n" + note + "\n" + below
}

// withOlderDraft is an edit's template with a note under its scissors line
// saying where the drafts it did not open on are: the newest by name, and how
// many more.
func withOlderDraft(template string, older []keptDraft) string {
	above, below, ok := cutAtScissors(template)
	if !ok || len(older) == 0 {
		return template
	}
	more := ""
	if n := len(older) - 1; n > 0 {
		more = fmt.Sprintf(" (%d older beside it)", n)
	}
	return above + scissors + "\n" + fmt.Sprintf(olderDraftNote, shortPath(older[0].path), more) + "\n" + below
}

// unkeptNote heads text from an edit that failed, quoted under the scissors
// of that edit reopened on the server's newer text when no draft could hold
// it: never sent from there, and still there to copy from.
const unkeptNote = "# The text of the edit that failed, from before the description changed, " +
	"which no draft holds (it is not sent from here):"

// withUnkeptText is an edit's template with raw's text quoted under its
// scissors line, headed by unkeptNote.
func withUnkeptText(template, raw string) string {
	text := draftText(raw)
	above, below, ok := cutAtScissors(template)
	if !ok || text == "" {
		return template
	}
	lines := []string{unkeptNote}
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		lines = append(lines, "# > "+l)
	}
	return above + scissors + "\n" + strings.Join(append(lines, "#"), "\n") + "\n" + below
}

// cutAtScissors is template above its scissors line (with the line break
// before it) and everything after that line.
func cutAtScissors(template string) (above, below string, ok bool) {
	lines := strings.Split(template, "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) == scissors {
			return strings.Join(lines[:i], "\n") + "\n", strings.Join(lines[i+1:], "\n"), true
		}
	}
	return template, "", false
}

// olderDraftStatus is the status line for an edit opened on the server's
// text, saying where the draft from before it changed is kept.
func olderDraftStatus(path string) string {
	return "a draft from before the description changed is in " + draftsName(path)
}

// draftsName is a draft's file named from the drafts directory, which the
// docs place: a status row has 80 columns at the least, and the state
// directory's whole path took half of them.
func draftsName(path string) string { return "drafts/" + filepath.Base(path) }

// shortPath is path with the home directory as ~, for a status line that has
// one row to say it in.
func shortPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.Join("~", rel)
		}
	}
	return path
}

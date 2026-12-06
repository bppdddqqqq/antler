package tui

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/internal/create"
	"github.com/bppdddqqqq/antler/pkg/forge"
)

// scissors is git's --cleanup=scissors line. Every template -- create,
// comment and edit alike -- keeps everything above it VERBATIM and drops
// everything from it down, instead of dropping every line that starts with #.
// In a description that rule deletes a Markdown heading and, in Jira wiki
// markup, every numbered list item ("# step"), silently. Spec D4; the comment
// and edit templates kept the other rule until an edit was found deleting
// headings from descriptions it never touched.
const scissors = "# ------------------------ >8 ------------------------"

// aboveScissors is raw cut at the scissors line: everything above it, verbatim
// but for CRLF, and nothing from it down. With no scissors line, all of it.
// One cut for every template, so they cannot come to disagree about where it
// is.
func aboveScissors(raw string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) == scissors {
			return strings.Join(lines[:i], "\n")
		}
	}
	return strings.Join(lines, "\n")
}

// errorPrefix marks a refusal written back under the scissors when the editor
// reopens (spec D7). Lines carrying it are replaced, not appended to, so a
// second refusal does not pile up under the first.
const errorPrefix = "# error: "

// retryHint is written under the refusal, because the one way to send the
// text again as it is is not discoverable: saving it unchanged cancels (that
// is what vim's :q looks like), so a refusal that was not the text's fault --
// the host unreachable, a 429 -- would otherwise cost the description on the
// natural retry. withError strips it with the refusal, so it never stacks.
const retryHint = `# To send it again as it is, delete the "# error:" lines and save. ` +
	`To cancel, quit without changing anything.`

// refusedStatus is the status line while the editor is reopened on a refusal:
// retryHint in short, since the status bar is what is on show when the editor
// closes again.
const refusedStatus = `refused -- fix it in the editor, or delete the "# error:" lines to send it again; ` +
	`quit unchanged to cancel`

// prHeaderKeys are the only header keys a pull-request template takes, in the
// order a refusal lists them.
var prHeaderKeys = []string{"Target", "Reviewers", "Groups"}

// headerShaped is a "Key: value" line. A block of them before the first blank
// line is the header; a block with any other line in it is not a header at
// all, which is what lets a template whose header was deleted still read its
// first line as the title.
var headerShaped = regexp.MustCompile(`^\s*[A-Za-z][A-Za-z-]*\s*:`)

// renderPRTemplate is what $EDITOR opens on for a pull-request create. The
// header carries the defaults as plain text, so what is saved is exactly what
// is sent: deleting a pre-filled reviewer removes them.
func renderPRTemplate(repo forge.RepoRef, source string, d create.PRDefaults) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Target: %s\n", d.Target)
	if d.ReviewersKnown {
		fmt.Fprintf(&b, "Reviewers: %s\n", strings.Join(d.Reviewers, ", "))
	}
	b.WriteString("\n\n\n")
	b.WriteString(scissors + "\n")
	fmt.Fprintf(&b, "# Create a pull request in %s from %s.\n", repo, source)
	b.WriteString("# Header: \"Key: value\" lines up to the first blank line.\n")
	target := d.Target
	if target == "" {
		target = "unknown"
	}
	fmt.Fprintf(&b, "#   Target     branch to merge into (repo default: %s)\n", target)
	b.WriteString("#   Reviewers  logins, comma-separated; empty = nobody\n")
	// Said because the defaults depend on the target: a person who changes
	// Target and keeps the pre-filled line sends the old target's reviewers.
	if d.ReviewersKnown {
		fmt.Fprintf(&b, "#              pre-filled with the defaults for %s; delete the line\n", target)
		b.WriteString("#              for the defaults of whichever target you choose\n")
	} else {
		b.WriteString("#              no line = the defaults for whichever target you choose\n")
	}
	if d.HasGroups {
		fmt.Fprintf(&b, "#   Groups     reviewer groups to add: %s\n", groupList(d.Groups))
	}
	b.WriteString("# Then: the first line is the title, the rest is the description.\n")
	b.WriteString("# Lines starting with # above the scissors line are kept.\n")
	b.WriteString("# Leave the title empty, or quit without changing anything, to abort.\n")
	for _, p := range d.Problems {
		fmt.Fprintf(&b, "# could not read %s\n", p)
	}
	return b.String()
}

// groupList is "core (3), qa (2)": by name, with each group's size, which is
// the shape antler pr create's own note uses.
func groupList(groups []forge.ReviewerGroup) string {
	if len(groups) == 0 {
		return "(none)"
	}
	byName := append([]forge.ReviewerGroup{}, groups...)
	sort.Slice(byName, func(i, j int) bool { return byName[i].Name < byName[j].Name })
	parts := make([]string, 0, len(byName))
	for _, g := range byName {
		parts = append(parts, fmt.Sprintf("%s (%d)", g.Name, len(g.Members)))
	}
	return strings.Join(parts, ", ")
}

// renderIssueTemplate is what $EDITOR opens on for an issue create. related,
// when not empty, is the issue the create was started from: it pre-fills
// Related, and the instructions say how to make the new issue its sub-task
// instead -- one key and an editable header cover both.
//
// Type, Parent and Field are offered only where the tracker has issue types:
// a tracker without them would refuse each line, so offering it would invite
// a refusal.
func renderIssueTemplate(d create.IssueDefaults, related string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Project: %s\n", d.Project)
	if d.HasTypes {
		fmt.Fprintf(&b, "Type: %s\n", d.Type)
		b.WriteString("Parent:\n")
	}
	b.WriteString("Assignee:\nLabels:\n")
	fmt.Fprintf(&b, "Related: %s\n", related)
	b.WriteString("Link-Type: Relates\n")
	if d.HasTypes {
		b.WriteString("Field:\n")
	}
	b.WriteString("\n\n\n")
	b.WriteString(scissors + "\n")
	fmt.Fprintf(&b, "# Create an issue in %s.\n", d.Project)
	b.WriteString("# Header: \"Key: value\" lines up to the first blank line.\n")
	if d.HasTypes {
		var types, subtasks []string
		for _, t := range d.Types {
			if t.Subtask {
				subtasks = append(subtasks, t.Name)
			} else {
				types = append(types, t.Name)
			}
		}
		fmt.Fprintf(&b, "#   Type       one of: %s\n", orNone(types))
		fmt.Fprintf(&b, "#   Parent     the parent's key: for a sub-task type (%s), or an epic's for any other\n", orNone(subtasks))
	}
	b.WriteString("#   Assignee   a login; empty = unassigned\n")
	b.WriteString("#   Labels     comma-separated\n")
	b.WriteString("#   Related    keys, comma-separated, linked with Link-Type; repeat the line for more\n")
	if d.HasTypes {
		b.WriteString("#   Field      <field id>=<value>, as antler issue create --field; repeat the line\n")
		if len(d.Required) > 0 {
			var req []string
			for _, f := range d.Required {
				req = append(req, fmt.Sprintf("%s (%s)", f.Name, f.ID))
			}
			fmt.Fprintf(&b, "# %s also requires: %s\n", d.Type, strings.Join(req, ", "))
		}
		if related != "" {
			// "clear Related": left as it is, the sub-task would also be
			// linked to its own parent.
			fmt.Fprintf(&b, "# To make it a sub-task of %s instead: set Type to a sub-task type and Parent to %s, "+
				"and clear Related.\n", related, related)
		}
	}
	b.WriteString("# Then: the first line is the summary, the rest is the description.\n")
	b.WriteString("# Lines starting with # above the scissors line are kept.\n")
	b.WriteString("# Leave the summary empty, or quit without changing anything, to abort.\n")
	for _, p := range d.Problems {
		fmt.Fprintf(&b, "# could not read %s\n", p)
	}
	return b.String()
}

// orNone is names comma-separated, or "(none)" where there are none, so an
// instruction line never ends on an empty list that reads as a cut-off.
func orNone(names []string) string {
	if len(names) == 0 {
		return "(none)"
	}
	return strings.Join(names, ", ")
}

// parseIssueTemplate reads a saved issue template into the request
// `antler issue create` would build from its flags. nil, nil is an abort.
func parseIssueTemplate(raw string) (*create.IssueRequest, error) {
	values, title, body, err := parseTemplate(raw, issueHeader)
	if err != nil || values == nil && title == "" {
		return nil, err
	}
	first := func(k string) string {
		if v := values[k]; len(v) > 0 {
			return v[0]
		}
		return ""
	}
	r := &create.IssueRequest{
		Project: first("Project"), Type: first("Type"), Parent: first("Parent"),
		Assignee: first("Assignee"), Labels: first("Labels"), LinkType: first("Link-Type"),
		Summary: title, Description: body,
	}
	// The flag's own default, so an emptied line means what an omitted
	// --link-type does.
	if r.LinkType == "" {
		r.LinkType = "Relates"
	}
	for _, v := range values["Related"] {
		r.RelatedTo = append(r.RelatedTo, splitList(v)...)
	}
	// The template's own "Field:" line is empty; only a filled one is a pair.
	for _, v := range values["Field"] {
		if v != "" {
			r.Fields = append(r.Fields, v)
		}
	}
	return r, nil
}

// parsePRTemplate reads a saved pull-request template. It returns nil, nil
// for an empty title, which aborts quietly the way an empty comment does.
//
// Repo and Source are left for the caller: they come from the row the create
// was started on, never from text a person could mistype.
func parsePRTemplate(raw string) (*create.PRRequest, error) {
	values, title, body, err := parseTemplate(raw, prHeader)
	if err != nil || values == nil && title == "" {
		return nil, err
	}
	r := &create.PRRequest{Title: title, Body: body}
	if v := values["Target"]; len(v) > 0 {
		r.Target = v[0]
	}
	if v := values["Reviewers"]; len(v) > 0 {
		// Present, even empty, means exactly these: the line was pre-filled
		// with the server's defaults, so keeping it is choosing them and
		// emptying it is choosing nobody.
		r.Reviewers, r.NoDefaultReviewers = splitList(v[0]), true
	}
	if v := values["Groups"]; len(v) > 0 {
		r.Groups = splitList(v[0])
	}
	return r, nil
}

// headerSpec is one template's header vocabulary: the keys it takes, in the
// order a refusal lists them, and which of them may appear more than once.
// One parser serves both templates, so the scissors rule, the refusals and
// the "title typed under the header" check cannot drift between them.
type headerSpec struct {
	keys       []string
	repeatable map[string]bool
}

// canon is key spelled as the spec spells it, or "" for a key this template
// does not take.
func (s headerSpec) canon(key string) string {
	for _, k := range s.keys {
		if strings.EqualFold(k, key) {
			return k
		}
	}
	return ""
}

var prHeader = headerSpec{keys: prHeaderKeys}

// issueHeader repeats Related and Field because each is a list a person grows
// a line at a time, the way antler issue create repeats --related-to and --field.
var issueHeader = headerSpec{
	keys:       []string{"Project", "Type", "Parent", "Assignee", "Labels", "Related", "Link-Type", "Field"},
	repeatable: map[string]bool{"Related": true, "Field": true},
}

// parseTemplate reads a saved create template: the header's values keyed by
// canonical key, each key's values in the order written, then the title and
// body. An empty title is an abort and returns nil, "", "", nil.
func parseTemplate(raw string, spec headerSpec) (values map[string][]string, title, body string, err error) {
	lines := strings.Split(aboveScissors(raw), "\n")
	header, rest, err := splitHeader(lines, spec)
	if err != nil {
		return nil, "", "", err
	}
	values = map[string][]string{}
	for _, line := range header {
		key, value, _ := strings.Cut(line, ":")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		canon := spec.canon(key)
		if canon == "" {
			// Refused rather than ignored: a mistyped "Reviewer:" that was
			// dropped would send the server's defaults, which is not what
			// the person wrote.
			return nil, "", "", fmt.Errorf("unknown header %q -- the known ones are %s. "+
				"A title that looks like \"Word: text\" needs a blank line above it",
				key+":", strings.Join(spec.keys, ", "))
		}
		if _, seen := values[canon]; seen && !spec.repeatable[canon] {
			return nil, "", "", fmt.Errorf("%s: is given twice; keep one", canon)
		}
		values[canon] = append(values[canon], value)
	}
	title, body = splitTitleBody(strings.Join(rest, "\n"))
	if title == "" {
		return nil, "", "", nil
	}
	return values, title, body, nil
}

// splitHeader cuts the header off: the lines before the first blank line,
// when every one of them is "Key: value". A buffer starting with a blank line
// has no header, which is how a title shaped like a header is written.
func splitHeader(lines []string, spec headerSpec) (header, rest []string, err error) {
	if len(lines) == 0 || strings.TrimSpace(lines[0]) == "" {
		return nil, lines, nil
	}
	end := len(lines)
	for i, l := range lines {
		if strings.TrimSpace(l) == "" {
			end = i
			break
		}
	}
	for _, l := range lines[:end] {
		if headerShaped.MatchString(l) {
			continue
		}
		// A block carrying a key this template knows was meant as a header,
		// with the title typed straight under it. Reading the block as the
		// title would send none of the header, with no error -- the silent
		// wrong answer a refusal exists to prevent. ANY line, not only the
		// first: a mistyped first key ("Taget:") must not hide a "Reviewers:"
		// under it.
		if blockHasHeaderKey(lines[:end], spec) {
			return nil, nil, fmt.Errorf("%q is not a \"Key: value\" header line -- "+
				"the header ends at the first blank line, so put a blank line above the title",
				strings.TrimSpace(l))
		}
		return nil, lines, nil
	}
	return lines[:end], lines[end:], nil
}

// blockHasHeaderKey is whether a line of the header-shaped run block opens
// on names one of spec's keys, in any case. Only that leading run: a block
// opening on a title has no header, and "Fix the login" over a description
// line that happens to read "Target: ..." is a title and its description.
func blockHasHeaderKey(block []string, spec headerSpec) bool {
	for _, l := range block {
		if !headerShaped.MatchString(l) {
			return false
		}
		if key, _, _ := strings.Cut(l, ":"); spec.canon(strings.TrimSpace(key)) != "" {
			return true
		}
	}
	return false
}

// splitList is a comma-separated header value with blanks dropped.
func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// withError is the saved buffer with a refusal written under the scissors,
// for the editor to reopen on (spec D7). The text above the scissors is
// returned untouched, because that is what the person typed; a refusal
// already there, and the retry hint under it, is replaced. The hint is also
// stripped when the error lines above it were deleted, which is exactly what
// the hint tells a person to do.
func withError(raw string, err error) string {
	return withRefusal(raw, err, retryHint)
}

// cancelHint is retryHint for a refusal the text cannot be sent past as it
// is -- everything typed went under the scissors line -- so only the way out
// is offered.
const cancelHint = `# To cancel, quit without changing anything.`

// withRefusal is withError with the hint under the refusal chosen: retryHint
// or cancelHint. Either is stripped with the refusal, so a second one does
// not stack under the first.
func withRefusal(raw string, err error, hint string) string {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var errLines []string
	for _, l := range strings.Split(strings.TrimRight(err.Error(), "\n"), "\n") {
		// A blank line would be written as "# error: ", whose trailing space
		// an editor may strip; it adds nothing to the refusal, so drop it.
		if strings.TrimSpace(l) == "" {
			continue
		}
		errLines = append(errLines, errorPrefix+l)
	}
	errLines = append(errLines, hint)
	// Matched without the prefix's trailing space, for the same editor: a
	// line it trimmed must still be recognised as ours, or it piles up.
	ours := strings.TrimRight(errorPrefix, " ")
	for i, l := range lines {
		if strings.TrimSpace(l) != scissors {
			continue
		}
		j := i + 1
		for j < len(lines) && (strings.HasPrefix(lines[j], ours) || lines[j] == retryHint || lines[j] == cancelHint) {
			j++
		}
		out := append([]string{}, lines[:i+1]...)
		out = append(out, errLines...)
		out = append(out, lines[j:]...)
		return strings.Join(out, "\n")
	}
	// The scissors were deleted: put them back at the end, so the refusal
	// cannot become part of the description.
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n\n" +
		scissors + "\n" + strings.Join(errLines, "\n") + "\n"
}

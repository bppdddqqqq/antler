package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/bppdddqqqq/antler/internal/jira"
	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func issueRegistration(c *config.Config) registration {
	// The help text names the always-shown field, and that name comes from the
	// profile: it is a field only this organisation has.
	fieldHelp := "also show this field, by name or id; repeatable."
	if len(c.AlwaysShowFields) > 0 {
		fieldHelp += " " + strings.Join(c.AlwaysShowFields, ", ") + " is always shown"
	}
	return registration{
		spec: Spec{
			Name: "issue",
			Args: []Arg{{Name: "key"}},
			Keys: []KeyArg{{Index: 0, Role: config.RoleIssues}},
			Flags: []Flag{
				{Long: "--field", Kind: StringSlice, Help: fieldHelp},
				{Long: "--pr", Kind: Bool,
					Help: "print only the ids of the pull requests whose branch or title names this key"},
				{Long: "--all-fields", Kind: Bool,
					Help: "print every custom field this issue has a value in, by name and id (Jira only)"},
				{Long: "--repo", Kind: StringSlice,
					Help: "with --pr, the repo to search, as slug or PROJECT/slug; repeatable. Default: remembered repos from config"},
			},
			RawHelp: "For one issue that is the fields this command asks for plus each --field, " +
				"so a custom field not named is absent, not unset: name it with --field <name or id>, " +
				"or read every field with --all-fields --json-raw",
		},
		help: "fetch an issue",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, "fetch an issue", runIssue)
		},
	}
}

func runIssue(env *Env, spec Spec, flags flagLookup, args []string) error {
	ctx := context.Background()
	key := args[0]
	if flags.Bool("pr") {
		return runIssuePRs(ctx, env, flags, strings.ToUpper(key))
	}
	if flags.Bool("all-fields") {
		return runIssueAllFields(ctx, env, key)
	}

	// Resolving --field names to ids stays CLI policy (tracker.Issues' own
	// doc comment says so), and on Jira it talks to /rest/api/2/field
	// directly. It goes through resolveFieldNames rather than jiraClient
	// because a tracker with no custom fields must answer "absent" without
	// opening a client it has no use for -- see that function's own comment.
	// The issue fetch itself goes through the adapter below.
	want := append(append([]string{}, env.Cfg.AlwaysShowFields...), flags.Strings("field")...)
	extra, absent, err := env.resolveFieldNames(ctx, want)
	if err != nil {
		return err
	}
	extraIDs := make([]string, len(extra))
	for i, e := range extra {
		extraIDs[i] = e.ID
	}

	issues, _, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	iss, err := issues.Issue(ctx, key, extraIDs)
	if err != nil {
		return err
	}

	// lastRawer is asserted for rather than declared on tracker.Issues itself:
	// the interface promises a normalised model to every kind of Jira, and the
	// server's own bytes are an escape hatch this adapter happens to still
	// have lying around from the request Issue just made, in the same spirit
	// as gateSender keeping a write's last payload. Nothing below this point
	// touches it -- LastRaw exists for --json-raw and nothing else; every
	// printed line reads iss, the model Issue returned.
	// The escape hatch answers with the server's own payload. Issue already
	// made the one request this command needs, so emitModelOrRaw reads the
	// bytes back off the adapter instead of asking a second time.
	// jiraURL answers the bare key when it cannot build a link; the model
	// says nothing rather than pass that off as a url.
	if u := env.jiraURL(iss.Key); u != iss.Key {
		iss.URL = u
	}
	if handled, err := emitModelOrRaw(env, issues, iss); handled {
		return err
	}

	p := env.painter()
	out := env.Stdout

	fmt.Fprintf(out, "\n%s  %s\n", p.Paint(iss.Key, "bold", "cyan"), render.Line(iss.Summary))
	fmt.Fprintf(out, "  type=%s  status=%s  priority=%s\n",
		iss.Type, statusText(p, iss.Status, iss.StatusCategory), iss.Priority)
	// The creator is said only when it is not the reporter: usually it is,
	// and when it is not, that is the answer to "who filed this first" (#215).
	creator := ""
	if c := displayName(iss.Creator); iss.Creator != nil && c != displayName(iss.Reporter) {
		creator = "  creator=" + person(c)
	}
	fmt.Fprintf(out, "  assignee=%s  reporter=%s%s\n",
		person(displayName(iss.Assignee)), person(displayName(iss.Reporter)), creator)
	if iss.ParentKey != "" {
		fmt.Fprintf(out, "  parent=%s - %s\n", iss.ParentKey, render.Line(iss.ParentTitle))
	}
	if len(iss.Labels) > 0 {
		fmt.Fprintf(out, "  labels=%s\n", strings.Join(iss.Labels, ", "))
	}
	if len(iss.Components) > 0 {
		fmt.Fprintf(out, "  components=%s\n", strings.Join(iss.Components, ", "))
	}
	if len(iss.AffectsVersions) > 0 {
		fmt.Fprintf(out, "  affectsVersions=%s\n", strings.Join(iss.AffectsVersions, ", "))
	}
	if len(iss.FixVersions) > 0 {
		fmt.Fprintf(out, "  fixVersions=%s\n", strings.Join(iss.FixVersions, ", "))
	}
	fmt.Fprintf(out, "  updated=%s\n", clip(iss.Updated, 19))
	fmt.Fprintf(out, "  watchers=%d%s  votes=%d%s\n",
		iss.WatchCount, incl(iss.Watching), iss.VoteCount, incl(iss.HasVoted))
	fmt.Fprintf(out, "  url=%s\n", env.jiraURL(iss.Key))

	if len(iss.Links) > 0 {
		fmt.Fprintf(out, "\n  %s\n", p.Paint("related:", "bold"))
		for _, l := range iss.Links {
			// Padded before painting: escape codes count toward a width.
			fmt.Fprintf(out, "    %-16s %s %s\n",
				l.Label, p.Paint(fmt.Sprintf("%-13s", l.Key), "cyan"), render.Line(l.Summary))
		}
	}

	if len(iss.Subtasks) > 0 {
		fmt.Fprintf(out, "\n  %s\n", p.Paint("subtasks:", "bold"))
		for _, s := range iss.Subtasks {
			fmt.Fprintf(out, "    %s [%s] %s\n",
				p.Paint(s.Key, "cyan"), statusText(p, s.Status, s.StatusCategory), render.Line(s.Summary))
		}
	}

	if len(iss.Attachments) > 0 {
		fmt.Fprintf(out, "\n  %s\n", p.Paint("attachments:", "bold"))
		for _, at := range iss.Attachments {
			id := at.ID
			if id == "" {
				id = "?"
			}
			// The id is here because it is what attachment-get selects on when
			// two files share a name; without it the listing is a dead end.
			fmt.Fprintf(out, "    %-10s %9s  %s\n", id, render.HumanSize(at.Size), at.Filename)
		}
		fmt.Fprintf(out, "    fetch with: antler issue attachment-get %s --all\n", shownKey(iss.Key, key))
	}

	desc := iss.Description.Text()
	fmt.Fprintf(out, "\n%s\n", sectionTitle(p, "description"))
	fmt.Fprintln(out, emptyOr(render.Trunc(desc, env.Opts.MaxChars), desc))

	for _, e := range extra {
		text := iss.Extra[e.ID]
		fmt.Fprintf(out, "\n%s\n", sectionTitle(p, strings.ToLower(e.Name)))
		fmt.Fprintln(out, emptyOr(render.Trunc(text, env.Opts.MaxChars), text))
	}
	for _, name := range absent {
		// Absent is not empty: this instance has no such field at all.
		fmt.Fprintf(out, "\n%s\n", p.Paint(fmt.Sprintf("  (no field named %s here)", pyRepr(name)), "dim"))
	}

	env.markSeen(env.issueRefKeyOrFallback(shownKey(iss.Key, key)), iss.Updated)
	return nil
}

// shownKey is the key to print or record when the server's own answer might
// be empty (a decode gone wrong): fall back to the key the command was given
// rather than print or record nothing under an empty string.
func shownKey(fromServer, asked string) string {
	if fromServer != "" {
		return fromServer
	}
	return asked
}

// displayName is nil-safe: an issue with no assignee or reporter has iss.
// Assignee/Reporter as nil, and person("") is what the unassigned case has
// always printed.
func displayName(u *tracker.User) string {
	if u == nil {
		return ""
	}
	return u.DisplayName
}

// ---------- small shared helpers ----------

func str(v any) string { s, _ := v.(string); return s }

func num(v any) int64 {
	switch n := v.(type) {
	case json.Number:
		i, _ := n.Int64()
		return i
	case float64:
		return int64(n)
	}
	return 0
}

func incl(v any) string {
	if b, _ := v.(bool); b {
		return " (incl. you)"
	}
	return ""
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

func list_(v any) []any { l, _ := v.([]any); return l }

func strList(v any) []string {
	out := []string{}
	for _, x := range list_(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func namesOf(v any) []string {
	out := []string{}
	for _, x := range list_(v) {
		m, _ := x.(map[string]any)
		if s, ok := m["name"].(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// sizeOf renders a byte count from whatever shape it arrived in: a decoded
// json.Number from a response, or a plain integer computed locally. Missing the
// integer cases printed every downloaded file's size as "?".
func sizeOf(v any) string {
	var i int64
	switch n := v.(type) {
	case json.Number:
		parsed, err := n.Int64()
		if err != nil {
			return render.HumanSize(nil)
		}
		i = parsed
	case float64:
		i = int64(n)
	case int64:
		i = n
	case int:
		i = int64(n)
	default:
		return render.HumanSize(nil)
	}
	return render.HumanSize(&i)
}

func emptyOr(s, raw string) string {
	if raw == "" {
		return "(empty)"
	}
	return s
}

// statusColour is the Python _STATUS_COLOUR map; anything else is cyan.
var statusColour = map[string]string{"new": "blue", "indeterminate": "yellow", "done": "green"}

// statusText colours a status by its category, which tracker.Issue and
// tracker.Subtask both carry precisely so this needs no raw response back.
func statusText(p render.Painter, name, category string) string {
	colour, ok := statusColour[category]
	if !ok {
		colour = "cyan"
	}
	return p.Paint(name, colour)
}

func sectionTitle(p render.Painter, title string) string {
	return p.Paint("--- "+title+" ---", "bold")
}

// pyRepr renders a string the way Python's %r does, which the absent-field
// line prints. Python prefers single quotes.
func pyRepr(s string) string {
	if !strings.Contains(s, "'") {
		return "'" + s + "'"
	}
	b, _ := json.Marshal(s)
	return string(b)
}

func urlValues(pairs ...string) map[string][]string {
	v := map[string][]string{}
	for i := 0; i+1 < len(pairs); i += 2 {
		v[pairs[i]] = []string{pairs[i+1]}
	}
	return v
}

// jiraURL is the browse link for an issue key, built from the profile's host
// rather than from a constant.
//
// It branches on the issues source's KIND for the reason wikiPageURL does:
// /browse/<key> is Jira's route and means nothing on GitLab, where an issue
// lives at <project>/-/issues/<iid>. A link that looks right and goes nowhere
// is the one kind of wrongness a cosmetic line can still cause, and this one
// was found by running `antler issue` against a real GitLab project rather than
// by any test.
//
// No signature change is needed, which is the payoff of D1's key format: a
// GitLab key is <group>/<project>#<iid>, so it already carries everything the
// link needs. A key that does not split stays whatever it was -- a Jira-shaped
// key under a GitLab role is a caller's mistake, not something to guess at.
func (e *Env) jiraURL(key string) string {
	h := e.host(config.RoleIssues)
	if h == "" {
		return key
	}
	// github lands here for the same reason gitlab did, one kind later: this
	// function's own comment says the gitlab branch was found by running the
	// command against a real project rather than by any test, and github was
	// never added. It produced https://api.github.com/browse/<owner>/<repo>#<n>
	// -- the API host and Jira's route, a link that goes nowhere twice over.
	if e.settingSection(config.RoleIssues) == "github" {
		project, iid, ok := strings.Cut(key, "#")
		if !ok || project == "" || iid == "" {
			return key
		}
		// api.github.com serves the API; the browser lives on github.com.
		// A GitHub Enterprise host serves both, so only the SaaS hostname is
		// rewritten -- the same rule githubv3.browserHost applies.
		if strings.EqualFold(h, "api.github.com") {
			h = "github.com"
		}
		return "https://" + h + "/" + project + "/issues/" + iid
	}
	if e.settingSection(config.RoleIssues) != "gitlab" {
		return "https://" + h + "/browse/" + key
	}
	project, iid, ok := strings.Cut(key, "#")
	if !ok || project == "" || iid == "" {
		return key
	}
	return "https://" + h + "/" + project + "/-/issues/" + iid
}

func (e *Env) painter() render.Painter { return render.Painter{Pretty: e.Pretty} }

// jiraClient opens the Jira target and the field resolver together, since every
// Jira read needs both.
func (e *Env) jiraClient() (*transport.Client, *jira.Fields, error) {
	client, s, err := e.client(config.RoleIssues)
	if err != nil {
		return nil, nil, err
	}
	return client, &jira.Fields{
		Client:    client,
		Overrides: e.Cfg.Eff.StringMap(s.Kind, "fields"),
		// Keyed per source: a second Jira source (an Atlassian Cloud site)
		// must not answer a lookup out of this one's cached field-name map.
		CacheKey: s.Name,
	}, nil
}

// jsonField reads one top-level string out of a raw response, for the lines a
// write prints after the server answers.
// jsonNumberField reads a top-level value that may be a number OR a string.
//
// jsonField below reads a string and answers "" for anything else, which is
// right for Jira -- its issue key is a string -- and wrong for GitLab, whose
// iid is a number. The two live side by side rather than one being widened,
// because a caller that means "the key" and a caller that means "the id"
// want different things from a field that is absent.
func jsonNumberField(raw []byte, key string) string {
	m, err := decodeMap(raw)
	if err != nil {
		return ""
	}
	switch v := m[key].(type) {
	case string:
		return v
	case json.Number:
		return v.String()
	}
	return ""
}

func jsonField(raw []byte, key string) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// decodeMap decodes a response body the way a read does, with numbers kept as
// json.Number so a big id does not round-trip through a float.
func decodeMap(raw []byte) (map[string]any, error) {
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// pyStrOf renders a value the way Python's str() does inside a format string,
// which is what a write's closing line prints -- including the literal "None"
// for a field the server left out.
func pyStrOf(v any) string {
	if v == nil {
		return "None"
	}
	return pyStr(v)
}

func parseID(s string) int64 {
	var n int64
	fmt.Sscanf(s, "%d", &n)
	return n
}

// runIssueAllFields answers "which custom fields does this issue use" (#216):
// --json-raw carries no names and --field needs one already known, so finding
// a field meant guessing its name. Every custom field with a value, by name
// and by the id --field also takes.
func runIssueAllFields(ctx context.Context, env *Env, key string) error {
	issues, _, err := env.issues(config.RoleIssues)
	if err != nil {
		return err
	}
	r, ok := issues.(tracker.CustomFieldReader)
	if !ok {
		return fmt.Errorf("this tracker has no custom fields, so --all-fields has nothing to list")
	}
	fields, err := r.CustomFields(ctx, key)
	if err != nil {
		return err
	}
	if handled, err := emitModelOrRaw(env, issues, fields); handled {
		return err
	}
	out := env.Stdout
	if len(fields) == 0 {
		fmt.Fprintf(out, "\n%s: no custom field has a value\n", key)
		return nil
	}
	fmt.Fprintf(out, "\n%s: %d custom field(s) with a value\n", key, len(fields))
	for _, f := range fields {
		fmt.Fprintf(out, "\n  %s  (%s)\n", render.Line(f.Name), f.ID)
		for _, line := range strings.Split(render.Trunc(f.Value, env.Opts.MaxChars), "\n") {
			fmt.Fprintf(out, "    %s\n", line)
		}
	}
	fmt.Fprintf(out, "\n  show one beside the issue:  antler issue %s --field <name or id>\n", key)
	return nil
}

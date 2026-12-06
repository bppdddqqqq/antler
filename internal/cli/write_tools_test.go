package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/spf13/pflag"
)

func TestExactlyTheseFlagsReadABodyFromStdin(t *testing.T) {
	want := map[string]string{
		"issue comment": "--message", "issue create": "--description", "issue edit": "--description",
		"pr comment": "--message", "comment edit": "--message", "pr edit": "--description", "pr create": "--description",
	}
	got := map[string]string{}
	for _, r := range registry(config.Builtin()) {
		for _, f := range r.spec.allFlags() {
			if f.Body {
				key := strings.TrimSpace(r.group + " " + r.spec.Name)
				if _, dup := got[key]; dup {
					t.Fatalf("%s has two body flags; one stdin cannot carry both", key)
				}
				got[key] = f.Long
			}
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("body flags = %v, want %v", got, want)
	}
}

// A new readMessage call site without a Body flag would put its body in the argv.
func TestEveryReadMessageCallSiteIsCounted(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`readMessage\(env,`)
	n := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		n += len(re.FindAll(b, -1))
	}
	if n != 7 {
		t.Fatalf("%d readMessage call sites, want 7: a body flag was added or removed, so update TestExactlyTheseFlagsReadABodyFromStdin too", n)
	}
}

func TestWriteToolsAreTheQueuedWriteCommands(t *testing.T) {
	c := config.Builtin()
	doc := writeToolsOf(registry(c))
	byPath := map[string]writeTool{}
	for _, tl := range doc.Tools {
		key := strings.Join(tl.Path, " ")
		if _, dup := byPath[key]; dup {
			t.Fatalf("two tools for %s", key)
		}
		byPath[key] = tl
		if tl.Name != writeToolName(tl.Path) || strings.Contains(tl.Name, "mcp__") {
			t.Errorf("tool %q for %s", tl.Name, key)
		}
	}
	n := 0
	for _, e := range collectWriteCommands(c).Commands {
		if e.Path[0] == "auth" || strings.HasPrefix(e.Path[0], "__") {
			continue
		}
		n++
		tl, ok := byPath[strings.Join(e.Path, " ")]
		if !ok {
			t.Errorf("no tool for write command %v", e.Path)
			continue
		}
		if tl.Scope != e.Scope {
			t.Errorf("%v scope %q, want %q", e.Path, tl.Scope, e.Scope)
		}
	}
	if len(doc.Tools) != n || n != 46 {
		t.Fatalf("%d tools for %d write commands, want 46 of each", len(doc.Tools), n)
	}
	if writeToolName([]string{"pr", "needs-work"}) != "pr_needs_work" {
		t.Error("hyphen not turned into underscore")
	}
}

func TestAWriteToolOffersNoParameterTheQueueOwns(t *testing.T) {
	regs := registry(config.Builtin())
	doc := writeToolsOf(regs)
	byName := map[string]writeTool{}
	for _, tl := range doc.Tools {
		byName[tl.Name] = tl
	}
	owned := []string{"json", "json_raw", "max_chars", "dry_run", "yes"}
	for _, r := range regs {
		path := []string{r.spec.Name}
		if r.group != "" {
			path = []string{r.group, r.spec.Name}
		}
		tl, ok := byName[writeToolName(path)]
		if !ok {
			continue
		}
		props := tl.InputSchema["properties"].(map[string]any)
		for _, p := range owned {
			if _, has := props[p]; has {
				t.Errorf("%s offers %s", tl.Name, p)
			}
		}
		if req, _ := tl.InputSchema["required"].([]string); req != nil {
			for _, p := range owned {
				for _, q := range req {
					if q == p {
						t.Errorf("%s requires %s", tl.Name, p)
					}
				}
			}
		}
		for _, f := range r.spec.allFlags() {
			if f.Mutates || f.Endless {
				if _, has := props[mcpParamName(f)]; has {
					t.Errorf("%s offers %s", tl.Name, f.Long)
				}
			}
		}
		if _, has := props["for"]; !has {
			t.Errorf("%s lacks for", tl.Name)
		}
	}
	for name, body := range map[string]string{"pr_comment": "message", "issue_create": "description", "pr_approve": ""} {
		tl, ok := byName[name]
		if !ok {
			t.Fatalf("no tool %s", name)
		}
		if tl.Body != body {
			t.Errorf("%s body = %q, want %q", name, tl.Body, body)
		}
	}
	d := byName["pr_comment"].InputSchema["properties"].(map[string]any)["message"].(map[string]any)["description"].(string)
	if !strings.Contains(d, "sent on stdin, never on the command line") {
		t.Errorf("body description lacks the stdin note: %q", d)
	}
}

func TestWriteToolsPrintsItsVersion(t *testing.T) {
	var out, errb bytes.Buffer
	if code := ExecuteTTY([]string{"__write-tools"}, &out, &errb, false); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var doc struct {
		Version int               `json:"version"`
		Tools   []json.RawMessage `json:"tools"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != 1 || len(doc.Tools) != 46 {
		t.Fatalf("version %d, %d tools", doc.Version, len(doc.Tools))
	}
}

func TestAWriteToolCallBecomesItsArgv(t *testing.T) {
	regs := registry(config.Builtin())
	str := func(s string) *string { return &s }
	cases := []struct {
		tool  string
		args  map[string]any
		argv  []string
		stdin *string
	}{
		{"pr_comment", map[string]any{"id": "823", "message": "line one\nline two", "for": "org-b"},
			[]string{"--for", "org-b", "pr", "comment", "823", "--message", "-"}, str("line one\nline two")},
		{"pr_approve", map[string]any{"id": "823"}, []string{"pr", "approve", "823"}, nil},
		// The command's own --project, a Jira project key, not the organisation.
		{"issue_create", map[string]any{"summary": "s", "project": "EXAMPLE", "for": "org-b"},
			[]string{"--for", "org-b", "issue", "create", "--summary", "s", "--project", "EXAMPLE"}, nil},
		{"issue_attach", map[string]any{"key": "K-1", "file": []any{"a.txt", "b.txt"}},
			[]string{"issue", "attach", "K-1", "a.txt", "b.txt"}, nil},
	}
	for _, c := range cases {
		got, err := writeArgv(regs, c.tool, c.args)
		if err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		if got.Version != 1 || !reflect.DeepEqual(got.Argv, c.argv) || !reflect.DeepEqual(got.Stdin, c.stdin) {
			t.Errorf("%s: got %+v, want argv %v stdin %v", c.tool, got, c.argv, c.stdin)
		}
	}
}

func TestABodyIsSentByteForByte(t *testing.T) {
	body := "EOF\n-x\n`a` $(b)\n"
	got, err := writeArgv(registry(config.Builtin()), "pr_comment", map[string]any{"id": "1", "message": body})
	if err != nil {
		t.Fatal(err)
	}
	if got.Stdin == nil || *got.Stdin != body {
		t.Fatalf("stdin = %v, want %q", got.Stdin, body)
	}
	for _, a := range got.Argv {
		if strings.Contains(a, "EOF") || strings.Contains(a, "$(b)") {
			t.Fatalf("body leaked into argv: %v", got.Argv)
		}
	}
	if !reflect.DeepEqual(got.Argv, []string{"pr", "comment", "1", "--message", "-"}) {
		t.Fatalf("argv = %v", got.Argv)
	}
}

func TestAWriteToolCallIsRefused(t *testing.T) {
	regs := registry(config.Builtin())
	cases := []struct {
		name string
		tool string
		args map[string]any
	}{
		{"unknown tool", "pr_frobnicate", map[string]any{}},
		{"a read tool", "pr_list", map[string]any{}},
		{"auth", "auth_add", map[string]any{}},
		{"hidden", "__snapshot", map[string]any{}},
		{"undefined argument", "pr_approve", map[string]any{"id": "1", "colour": "red"}},
		{"yes", "pr_approve", map[string]any{"id": "1", "yes": true}},
		{"dry_run", "pr_approve", map[string]any{"id": "1", "dry_run": true}},
		{"json", "pr_approve", map[string]any{"id": "1", "json": true}},
		{"max_chars", "pr_approve", map[string]any{"id": "1", "max_chars": 5}},
		{"wrong type", "pr_approve", map[string]any{"id": 823}},
		{"non-string body", "pr_comment", map[string]any{"id": "1", "message": 5}},
		{"missing required", "pr_approve", map[string]any{}},
	}
	for _, c := range cases {
		got, err := writeArgv(regs, c.tool, c.args)
		if err == nil {
			t.Errorf("%s: accepted, got %+v", c.name, got)
		}
		if got.Argv != nil || got.Stdin != nil || got.Version != 0 {
			t.Errorf("%s: doc not empty: %+v", c.name, got)
		}
	}
	// A Mutates or Endless flag on a write command must be refused too; the
	// schema omits it, so the unknown-key refusal is what catches it. Probe
	// every write tool, which is a no-op when none has one.
	queued := map[string]bool{}
	for _, wt := range writeToolsOf(regs).Tools {
		queued[wt.Name] = true
	}
	for _, r := range regs {
		for _, f := range r.spec.allFlags() {
			if !f.Mutates && !f.Endless {
				continue
			}
			name := writeToolName(entryFor(r, nil).Path)
			if !queued[name] {
				continue
			}
			if _, err := writeArgv(regs, name, map[string]any{mcpParamName(f): true}); err == nil {
				t.Errorf("%s: %s accepted", name, f.Long)
			}
		}
	}
}

func TestWriteArgvCommandExitCodes(t *testing.T) {
	var out, errb bytes.Buffer
	if code := ExecuteTTY([]string{"__write-argv", "pr_approve", `{"id":"1"}`}, &out, &errb, false); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	var doc writeArgvDoc
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || doc.Version != 1 {
		t.Fatalf("doc %q: %v", out.String(), err)
	}
	if !strings.Contains(out.String(), `"stdin": null`) {
		t.Fatalf("stdin not null: %s", out.String())
	}
	out.Reset()
	errb.Reset()
	if code := ExecuteTTY([]string{"__write-argv", "pr_approve", "not json"}, &out, &errb, false); code != 2 || out.Len() != 0 || errb.Len() == 0 {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), errb.String())
	}
	out.Reset()
	errb.Reset()
	if code := ExecuteTTY([]string{"__write-argv", "pr_list", `{}`}, &out, &errb, false); code != 2 || out.Len() != 0 {
		t.Fatalf("read tool: exit %d, stdout %q", code, out.String())
	}
}

// A value of the wrong type is refused, never read as "absent": a dropped
// `ready: "true"` or `draft: "true"` would queue a different command than the
// one the model asked for.
//
// Graded on the refusal's reason, not only on there being one. The third case
// was issue_attachment_get's `all`, which stayed green after attachment-get
// became a read: it was then refused as "no such write tool", for a reason
// that has nothing to do with the boolean. fields_import's --force is a
// boolean on a write tool that is not a pull request's.
func TestAWrongTypedBooleanIsRefused(t *testing.T) {
	regs := registry(config.Builtin())
	cases := []struct {
		tool string
		args map[string]any
	}{
		{"pr_edit", map[string]any{"id": "1", "ready": "true"}},
		{"pr_create", map[string]any{"draft": "true"}},
		{"fields_import", map[string]any{"path": "fragment.json", "force": 1}},
	}
	for _, c := range cases {
		got, err := writeArgv(regs, c.tool, c.args)
		if err == nil {
			t.Errorf("%s %v: accepted as %v", c.tool, c.args, got.Argv)
		} else if !strings.Contains(err.Error(), "must be a boolean") {
			t.Errorf("%s %v: refused for another reason: %v", c.tool, c.args, err)
		}
	}
}

// A positional that starts with a dash would be parsed as a flag by the
// command it is queued for, past the schema-key check that keeps yes, dry_run
// and json out.
func TestAPositionalValueCannotBecomeAFlag(t *testing.T) {
	regs := registry(config.Builtin())
	cases := []struct {
		tool string
		args map[string]any
	}{
		{"issue_comment", map[string]any{"key": "--for=x", "message": "hi"}},
		{"pr_approve", map[string]any{"id": "--yes"}},
		{"issue_attach", map[string]any{"key": "K-1", "file": []any{"a.txt", "--yes"}}},
	}
	for _, c := range cases {
		got, err := writeArgv(regs, c.tool, c.args)
		if err == nil {
			t.Errorf("%s %v: accepted as %v", c.tool, c.args, got.Argv)
		}
	}
}

// A flag's value is always the next token for pflag, whatever it starts with,
// so specArgv's `--long value` form cannot let a value become a flag. This
// pins that against pflag itself; if it ever fails, emit `--long=value`.
func TestPflagTakesADashedFlagValueAsTheValue(t *testing.T) {
	fs := pflag.NewFlagSet("t", pflag.ContinueOnError)
	s := fs.String("summary", "", "")
	m := fs.String("message", "", "")
	yes := fs.Bool("yes", false, "")
	n := fs.Int("n", 0, "")
	sl := fs.StringSlice("file", nil, "")
	err := fs.Parse([]string{"--summary", "-v", "--message", "--yes", "--n", "-5", "--file", "--yes", "--file", "-x"})
	if err != nil {
		t.Fatal(err)
	}
	if *s != "-v" || *m != "--yes" || *yes || *n != -5 || !reflect.DeepEqual(*sl, []string{"--yes", "-x"}) {
		t.Fatalf("got summary=%q message=%q yes=%v n=%d file=%v", *s, *m, *yes, *n, *sl)
	}
}

// A queued command line is read back as fields by its argv; a positional has
// no name there and a short flag is one letter, so the tool says both.
func TestAWriteToolNamesItsPositionalsAndShortFlags(t *testing.T) {
	doc := writeToolsOf(registry(config.Builtin()))
	anyShort := false
	var comment *writeTool
	for i, tl := range doc.Tools {
		if tl.Name == "pr_comment" {
			comment = &doc.Tools[i]
		}
		props, _ := tl.InputSchema["properties"].(map[string]any)
		for letter, param := range tl.Short {
			anyShort = true
			if strings.HasPrefix(letter, "-") || len(letter) != 1 {
				t.Errorf("%s: short key %q is not a bare letter", tl.Name, letter)
			}
			if _, ok := props[param]; !ok {
				t.Errorf("%s: short %q maps to %q, which the schema does not keep", tl.Name, letter, param)
			}
			if param == "dry_run" || param == "yes" {
				t.Errorf("%s: short %q maps to the gate flag %q", tl.Name, letter, param)
			}
		}
	}
	if comment == nil || !reflect.DeepEqual(comment.Args, []string{"id"}) {
		t.Fatalf("pr_comment = %+v, want Args [id]", comment)
	}
	if !anyShort {
		t.Fatal("no write tool names a short flag")
	}
}

// The queued tool for a merge is generated from the command's Spec, so a flag
// added to the command reaches it with no second place to edit. This pins that
// for --method, whose absence would leave the queue merging by the default
// whatever the caller asked for.
func TestThePRMergeToolOffersTheMergeMethod(t *testing.T) {
	for _, tl := range writeToolsOf(registry(config.Builtin())).Tools {
		if tl.Name != "pr_merge" {
			continue
		}
		props := tl.InputSchema["properties"].(map[string]any)
		m, ok := props["method"].(map[string]any)
		if !ok || m["type"] != "string" {
			t.Fatalf("pr_merge has no string `method` parameter: %v", props)
		}
		return
	}
	t.Fatal("no pr_merge tool")
}

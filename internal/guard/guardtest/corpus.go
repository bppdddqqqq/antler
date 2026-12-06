// Package guardtest runs the write guard's corpus: every case the Python
// guard's two test files held when the guard moved into the binary, with the
// answer the Python gave (tests/fixtures/guard/cases.json). internal/guard runs
// the cases a stub write set can answer; internal/cli runs the rest, with the
// binary's own write set and parser. Between them every case runs: Partition
// puts each in exactly one.
//
// The answers are exact -- the reason text, the list-writes document byte for
// byte -- not only allow/ask/silent, because the Go guard replaced the Python
// one on a proof of identical output.
package guardtest

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/guard"
)

// Path is the corpus, from a test in any internal/<package> directory.
var Path = filepath.Join("..", "..", "tests", "fixtures", "guard", "cases.json")

// Corpus is the recorded cases and the write-set documents they name.
type Corpus struct {
	Documents map[string]any `json:"documents"`
	Cases     []Case         `json:"cases"`
}

// Case is one recorded call and its answer.
type Case struct {
	Origins  []string        `json:"origins"`
	Fn       string          `json:"fn"`
	Command  *string         `json:"command"`
	Terminal bool            `json:"terminal"`
	WriteSet *string         `json:"writeSet"`
	Classify *string         `json:"classify"`
	Doc      *string         `json:"doc"`
	Payload  string          `json:"payload"`
	Load     json.RawMessage `json:"load"`
	Want     json.RawMessage `json:"want"`
	// Divergence, when set, says why this case's answer was changed on
	// purpose after the Python's was recorded.
	Divergence string `json:"divergence"`
}

// Load reads the corpus.
func Load(t *testing.T) Corpus {
	t.Helper()
	data, err := os.ReadFile(Path)
	if err != nil {
		t.Fatalf("the guard's corpus: %v", err)
	}
	var c Corpus
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatalf("the guard's corpus: %v", err)
	}
	return c
}

// Real is what only the binary has: its own write set and its own parser.
type Real struct {
	WriteSet *guard.WriteSet
	Classify guard.Classify
}

// NeedsReal is whether a case can only run against the binary: it names the
// real write set or the real parser, or it is a hook call, whose classify the
// Python guard always asked the binary for.
func (c Case) NeedsReal() bool {
	if c.Fn == "main" || is(c.WriteSet, "real") || is(c.Classify, "real") || is(c.Doc, "real") {
		return true
	}
	var load struct{ Set *string }
	_ = json.Unmarshal(c.Load, &load)
	return is(load.Set, "real")
}

func is(p *string, v string) bool { return p != nil && *p == v }

// Partition splits the corpus into the cases internal/guard runs and those
// internal/cli runs.
func Partition(c Corpus) (stub, real []Case) {
	for _, k := range c.Cases {
		if k.NeedsReal() {
			real = append(real, k)
		} else {
			stub = append(stub, k)
		}
	}
	return stub, real
}

// Run runs cases, each as a subtest named for where it came from, and returns
// how many ran. real may be nil when no case needs it.
func Run(t *testing.T, c Corpus, cases []Case, real *Real) int {
	t.Helper()
	ran := 0
	for _, k := range cases {
		t.Run(strings.ReplaceAll(k.Origins[0], ".", "/"), func(t *testing.T) {
			runner{t: t, corpus: c, real: real}.run(k)
			ran++
		})
	}
	return ran
}

type runner struct {
	t      *testing.T
	corpus Corpus
	real   *Real
}

func (r runner) set(name *string) *guard.WriteSet {
	if name == nil {
		return nil
	}
	if *name == "real" {
		return r.real.WriteSet
	}
	doc, ok := r.corpus.Documents[*name]
	if !ok {
		r.t.Fatalf("the corpus names a document it does not hold: %s", *name)
	}
	ws := guard.FromDocument(doc)
	if ws == nil {
		r.t.Fatalf("document %s is not a write set", *name)
	}
	return ws
}

func str(s string) *string { return &s }

// classify is the corpus's named classifies: the Python suite's stubs, ported.
func (r runner) classify(name *string) guard.Classify {
	if name == nil {
		return nil
	}
	switch *name {
	case "real":
		return r.real.Classify
	case "fake":
		return fakeClassify
	case "returns-none":
		return func([]string) *guard.Classification { return nil }
	case "parse-error":
		return func([]string) *guard.Classification {
			return &guard.Classification{EffectiveScope: str(""), ParseError: str("boom")}
		}
	case "parse-error-with-path":
		return func([]string) *guard.Classification {
			return &guard.Classification{EffectiveScope: str(""), ParseError: str("x"), Path: []string{"issue"}}
		}
	case "raises":
		return func([]string) *guard.Classification { panic(errors.New("x")) }
	case "never":
		t := r.t
		return func([]string) *guard.Classification {
			t.Errorf("classify was asked about a line that names no program")
			return nil
		}
	}
	r.t.Fatalf("the corpus names a classify this runner does not know: %s", *name)
	return nil
}

// fakeClassify answers as `antler __classify` would for the few commands the
// list-writes tests use.
func fakeClassify(args []string) *guard.Classification {
	var words []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			words = append(words, a)
		}
	}
	path := words[:min(2, len(words))]
	two := strings.Join(path, " ")
	seen := false
	for _, a := range args {
		seen = seen || a == "--seen"
	}
	scope := ""
	switch {
	case two == "pr comment" || two == "pr merge":
		scope = guard.ScopeShared
	case two == "log watch":
		scope = guard.ScopeLocal
	case two == "auth remove":
		scope = guard.ScopeConfig
	case len(words) > 0 && words[0] == "log" && seen:
		scope, path = guard.ScopeLocal, []string{"log"}
	}
	return &guard.Classification{Path: append([]string{}, path...), EffectiveScope: str(scope), ParseError: str("")}
}

var errored = regexp.MustCompile(`antler write-guard errored \((.*)\); asking to be safe\.`)

func (r runner) run(k Case) {
	t := r.t
	switch k.Fn {
	case "inspect":
		got := guard.Inspect(*k.Command, r.set(k.WriteSet), k.Terminal, r.classify(k.Classify))
		if want := optional(t, k.Want); got != want {
			t.Errorf("Inspect(%q, terminal %v) = %q; the Python guard said %q", *k.Command, k.Terminal, got, want)
		}
	case "approve":
		got := guard.Approve(*k.Command, r.set(k.WriteSet), guard.IsCurrentProgram, r.classify(k.Classify))
		if want := optional(t, k.Want); got != want {
			t.Errorf("Approve(%q) = %q; the Python guard said %q", *k.Command, got, want)
		}
	case "mentions":
		var want bool
		mustDecode(t, k.Want, &want)
		if got := guard.MentionsAProgram(*k.Command); got != want {
			t.Errorf("MentionsAProgram(%q) = %v; the Python guard said %v", *k.Command, got, want)
		}
	case "list_writes":
		r.listWrites(k)
	case "from_document":
		r.fromDocument(k)
	case "queue_tool_names":
		var want []string
		mustDecode(t, k.Want, &want)
		var got []string
		for n := range guard.QueueToolNames(r.set(k.WriteSet)) {
			got = append(got, n)
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("QueueToolNames = %q; the Python guard said %q", got, want)
		}
	case "main", "main_list_writes":
		r.entry(k)
	default:
		t.Fatalf("the corpus holds a call this runner does not know: %s", k.Fn)
	}
}

func optional(t *testing.T, raw json.RawMessage) string {
	var s *string
	mustDecode(t, raw, &s)
	if s == nil {
		return ""
	}
	return *s
}

func mustDecode(t *testing.T, raw json.RawMessage, v any) {
	t.Helper()
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("a corpus answer: %v", err)
	}
}

func (r runner) listWrites(k Case) {
	t := r.t
	if k.Command == nil {
		// A command that is not a string comes in through the payload: the
		// core takes only text.
		h := guard.Hook{WriteSet: func() *guard.WriteSet { return r.set(k.WriteSet) }, Classify: r.classify(k.Classify)}
		var out strings.Builder
		h.MainListWrites(strings.NewReader(`{"tool_input": {"command": null}}`), &out)
		if got, want := out.String(), `{"version": 1, "unreadable": true, "writes": []}`+"\n"; got != want {
			t.Errorf("--list-writes of a null command = %q; want %q", got, want)
		}
		return
	}
	got := guard.ListWrites(*k.Command, r.classify(k.Classify), r.set(k.WriteSet))
	var want struct {
		Version    int  `json:"version"`
		Unreadable bool `json:"unreadable"`
		Writes     []struct {
			Argv  []string `json:"argv"`
			Path  []string `json:"path"`
			Scope string   `json:"scope"`
		} `json:"writes"`
	}
	mustDecode(t, k.Want, &want)
	gotWrites := make([][3]any, len(got.Writes))
	for i, w := range got.Writes {
		gotWrites[i] = [3]any{w.Argv, w.Path, w.Scope}
	}
	wantWrites := make([][3]any, len(want.Writes))
	for i, w := range want.Writes {
		wantWrites[i] = [3]any{w.Argv, w.Path, w.Scope}
	}
	if got.Unreadable != want.Unreadable || !reflect.DeepEqual(gotWrites, wantWrites) {
		t.Errorf("ListWrites(%q) = unreadable %v %q; the Python guard said unreadable %v %q",
			*k.Command, got.Unreadable, gotWrites, want.Unreadable, wantWrites)
	}
}

func (r runner) fromDocument(k Case) {
	t := r.t
	var ws *guard.WriteSet
	if *k.Doc == "real" {
		// The binary's own write set, which the Python guard read from
		// `antler __write-commands`.
		ws = r.real.WriteSet
	} else {
		ws = guard.FromDocument(r.corpus.Documents[*k.Doc])
	}
	var want *struct {
		AliasPathsKnown bool      `json:"aliasPathsKnown"`
		MutatingFlags   *[]string `json:"mutatingFlags"`
	}
	mustDecode(t, k.Want, &want)
	if want == nil {
		if ws != nil {
			t.Errorf("FromDocument(%s) is a write set; the Python guard read none", *k.Doc)
		}
		return
	}
	if ws == nil {
		t.Fatalf("FromDocument(%s) is nil; the Python guard read a write set", *k.Doc)
	}
	if ws.AliasPathsKnown() != want.AliasPathsKnown {
		t.Errorf("FromDocument(%s).AliasPathsKnown() = %v; want %v", *k.Doc, ws.AliasPathsKnown(), want.AliasPathsKnown)
	}
	flags, known := ws.MutatingFlags()
	if known != (want.MutatingFlags != nil) || (known && !reflect.DeepEqual(append([]string{}, flags...), sorted(*want.MutatingFlags))) {
		t.Errorf("FromDocument(%s).MutatingFlags() = %q, %v; want %v", *k.Doc, flags, known, want.MutatingFlags)
	}
}

func sorted(s []string) []string {
	out := append([]string{}, s...)
	sort.Strings(out)
	return out
}

// entry runs a hook call: the payload through Main or MainListWrites, with the
// loader the Python suite gave it, and compares stdout and the exit status.
func (r runner) entry(k Case) {
	t := r.t
	loaded := false
	var answer struct {
		Set   *string `json:"set"`
		Error *string `json:"error"`
	}
	notCalled := string(k.Load) == `"not-called"`
	if !notCalled {
		mustDecode(t, k.Load, &answer)
	}
	load := func() *guard.WriteSet {
		loaded = true
		if answer.Error != nil {
			panic(errors.New(*answer.Error))
		}
		return r.set(answer.Set)
	}
	h := guard.Hook{
		WriteSet:  load,
		IsProgram: func(any) func(string) bool { return guard.IsCurrentProgram },
	}
	var want struct {
		Code   int    `json:"code"`
		Stdout string `json:"stdout"`
	}
	mustDecode(t, k.Want, &want)
	var out strings.Builder
	var code int
	if k.Fn == "main" {
		h.Classify = r.classify(str("real"))
		code = h.Main(strings.NewReader(k.Payload), &out)
	} else {
		h.Classify = r.classify(k.Classify)
		code = h.MainListWrites(strings.NewReader(k.Payload), &out)
	}
	got := out.String()
	wanted := want.Stdout
	if notCalled && errored.MatchString(wanted) {
		// The payload could not be read: the parenthetical is the decoder's
		// own message, Python's json or Go's encoding/json, never a decision.
		got = errored.ReplaceAllString(got, "antler write-guard errored (...); asking to be safe.")
		wanted = errored.ReplaceAllString(wanted, "antler write-guard errored (...); asking to be safe.")
	}
	if code != want.Code || got != wanted {
		t.Errorf("%s(%q) = %d %q; the Python guard said %d %q", k.Fn, k.Payload, code, got, want.Code, wanted)
	}
	if loaded == notCalled {
		t.Errorf("%s(%q) loaded the write set: %v; the Python guard: %v", k.Fn, k.Payload, loaded, !notCalled)
	}
}

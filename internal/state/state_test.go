package state

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func load(t *testing.T) struct {
	Epoch []struct {
		In  any   `json:"in"`
		Out int64 `json:"out"`
	} `json:"epoch"`
	Normalise []struct {
		In  json.RawMessage `json:"in"`
		Out json.RawMessage `json:"out"`
	} `json:"normalise"`
} {
	t.Helper()
	raw, err := os.ReadFile("../../tests/fixtures/state/state-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var tb struct {
		Epoch []struct {
			In  any   `json:"in"`
			Out int64 `json:"out"`
		} `json:"epoch"`
		Normalise []struct {
			In  json.RawMessage `json:"in"`
			Out json.RawMessage `json:"out"`
		} `json:"normalise"`
	}
	if err := json.Unmarshal(raw, &tb); err != nil {
		t.Fatal(err)
	}
	return tb
}

// Rail 16: one funnel converts both timestamp formats, so everything comparing
// times shares a scale. A disagreement here flips a badge.
func TestEpochMatchesPython(t *testing.T) {
	utc, err := time.LoadLocation("UTC")
	if err != nil {
		t.Fatal(err)
	}
	tb := load(t)
	if len(tb.Epoch) < 10 {
		t.Fatalf("only %d epoch cases", len(tb.Epoch))
	}
	for _, c := range tb.Epoch {
		in := c.In
		if f, ok := in.(float64); ok && f == float64(int64(f)) {
			in = int64(f)
		}
		if got := epochIn(in, utc); got != c.Out {
			t.Errorf("Epoch(%#v) = %d, want %d", c.In, got, c.Out)
		}
	}
}

func writeState(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "seen.json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// Rail 27: a write preserves keys this code does not understand. Both binaries
// are installed at once, and the Python side persists the whole dict it loaded.
func TestSaveKeepsKeysItDoesNotUnderstand(t *testing.T) {
	p := writeState(t, `{
  "version": 1,
  "seen": {"jira:X-1": 100},
  "watch": ["jira:X-2"],
  "ping": {"pr:p/r/1": 200},
  "futureThing": {"nested": [1, 2, 3]}
}
`)
	st := Load(p, nil)
	st.SetSeen("jira:X-1", 300)
	st.Save(p, nil)

	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var back map[string]any
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatalf("saved file is not JSON: %v\n%s", err, raw)
	}
	if _, ok := back["futureThing"]; !ok {
		t.Fatalf("futureThing was dropped -- Phase 2's data, deleted by Phase 1:\n%s", raw)
	}
	if w, _ := back["watch"].([]any); len(w) != 1 {
		t.Fatalf("watch list lost: %s", raw)
	}
	if pg, _ := back["ping"].(map[string]any); len(pg) != 1 {
		t.Fatalf("ping ledger lost: %s", raw)
	}
}

// The file must not churn when the user switches binaries, so the key order the
// document arrived in is the order it is written back in.
func TestSaveKeepsTheOriginalKeyOrder(t *testing.T) {
	p := writeState(t, `{"futureThing": 1, "watch": [], "seen": {}, "ping": {}, "version": 1}`)
	Load(p, nil).Save(p, nil)
	raw, _ := os.ReadFile(p)
	order, _, err := decodeOrdered(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"futureThing", "watch", "seen", "ping", "version"}
	for i := range want {
		if i >= len(order) || order[i] != want[i] {
			t.Fatalf("key order = %v, want %v", order, want)
		}
	}
}

// Rail 13: every state failure degrades to "treat it as empty" rather than
// dying. A read command must not fail because bookkeeping is unwritable.
func TestUnreadableStateDegradesToEmpty(t *testing.T) {
	var warn bytes.Buffer
	st := Load(writeState(t, `{not json`), &warn)
	if len(st.Seen()) != 0 {
		t.Fatal("a malformed state file must read as empty")
	}
	if warn.Len() == 0 {
		t.Fatal("it must say so once, rather than silently")
	}
	// A missing file is the normal first run, and says nothing at all.
	warn.Reset()
	st = Load(filepath.Join(t.TempDir(), "absent.json"), &warn)
	if warn.Len() != 0 {
		t.Fatalf("a missing state file must be silent, got %q", warn.String())
	}
	if len(st.Seen()) != 0 {
		t.Fatal("a missing state file must read as empty")
	}
}

// A hand-edited non-numeric mark -- or a bool, which is an int in Python but
// never a timestamp -- must not reach the comparison and kill a read.
func TestNonNumericMarksAreDropped(t *testing.T) {
	st := Load(writeState(t, `{"seen": {"a": 1, "b": "nope", "c": true, "d": 2.5}}`), nil)
	seen := st.Seen()
	if len(seen) != 2 || seen["a"] != 1 || seen["d"] != 2 {
		t.Fatalf("seen = %v, want only the numeric entries", seen)
	}
}

// The file's SHAPE: which sections a fresh file carries, and in what order.
//
// It was TestNormaliseMatchesPython, and graded against a table dumped from the
// implementation that shared this file. Python is gone, so the name was a claim
// about something that no longer exists -- but the shape it pinned is still the
// contract, which is why this is renamed rather than deleted.
func TestNormaliseKeepsTheFileShape(t *testing.T) {
	for _, c := range load(t).Normalise {
		p := writeState(t, string(c.In))
		st := Load(p, nil)
		st.Save(p, nil)
		raw, _ := os.ReadFile(p)
		var got, want any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%s: %v", c.In, err)
		}
		if err := json.Unmarshal(c.Out, &want); err != nil {
			t.Fatal(err)
		}
		gj, _ := json.Marshal(got)
		wj, _ := json.Marshal(want)
		if string(gj) != string(wj) {
			t.Errorf("normalise(%s)\n got  %s\n want %s", c.In, gj, wj)
		}
		// Content is not enough: json.Marshal sorts, so this comparison alone
		// passed while a fresh file was being written with watch and ping the
		// wrong way round. Switching binaries would have rewritten the file
		// every time for no reason.
		gotOrder, _, err := decodeOrdered(raw)
		if err != nil {
			t.Fatal(err)
		}
		wantOrder, _, err := decodeOrdered(c.Out)
		if err != nil {
			t.Fatal(err)
		}
		if len(gotOrder) != len(wantOrder) {
			t.Errorf("normalise(%s) key count: got %v want %v", c.In, gotOrder, wantOrder)
			continue
		}
		for i := range wantOrder {
			if gotOrder[i] != wantOrder[i] {
				t.Errorf("normalise(%s) key order:\n got  %v\n want %v", c.In, gotOrder, wantOrder)
				break
			}
		}
	}
}

// The order inside a section matters as much as the order of the sections.
// Marks came out alphabetised while Python kept the order they were first
// recorded in, so the file churned every time the two binaries took turns --
// and the top-level order test could not see it.
func TestMarksKeepTheOrderTheyWereRecordedIn(t *testing.T) {
	p := writeState(t, `{
  "version": 1,
  "seen": {"zebra": 1, "apple": 2, "middle": 3},
  "watch": [],
  "ping": {}
}
`)
	st := Load(p, nil)
	st.SetSeen("apple", 20)  // an existing key keeps its place
	st.SetSeen("banana", 40) // a new one goes on the end
	st.Save(p, nil)

	raw, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	_, sections, err := decodeOrdered(raw)
	if err != nil {
		t.Fatal(err)
	}
	order, _, err := decodeOrdered(sections["seen"])
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"zebra", "apple", "middle", "banana"}
	if len(order) != len(want) {
		t.Fatalf("marks = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("mark order = %v, want %v", order, want)
		}
	}
}

// Clearing one chase mark leaves the others where they were.
func TestDeletePingKeepsTheRestInOrder(t *testing.T) {
	p := writeState(t, `{"ping": {"a": 1, "b": 2, "c": 3}}`)
	st := Load(p, nil)
	st.DeletePing("b")
	st.Save(p, nil)
	raw, _ := os.ReadFile(p)
	_, sections, _ := decodeOrdered(raw)
	order, _, err := decodeOrdered(sections["ping"])
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 2 || order[0] != "a" || order[1] != "c" {
		t.Fatalf("ping order = %v, want [a c]", order)
	}
}

// D4: the first save that turns a v1 file into v2 leaves the v1 bytes beside
// it, once. The Python build on PATH cannot read v2, so this is the one copy
// a person can point it back at.
func TestTheFirstV2SaveBacksUpTheV1File(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "seen.json")
	v1 := []byte(`{"version":1,"seen":{"pr:P/r/1":1},"watch":[],"ping":{}}`)
	os.WriteFile(path, v1, 0o600)
	st := Load(path, nil)
	Migrate(st, "src-issues", "src-code", "bitbucket")
	st.Save(path, nil)
	bak, err := os.ReadFile(path + ".v1.bak")
	if err != nil || string(bak) != string(v1) {
		t.Fatalf("no faithful backup: %v %s", err, bak)
	}
	// A second save must not clobber the backup with v2 bytes.
	st.SetSeen("src-code:P/r#2", 2)
	st.Save(path, nil)
	bak2, _ := os.ReadFile(path + ".v1.bak")
	if string(bak2) != string(v1) {
		t.Fatal("the backup was overwritten on a later save")
	}
}

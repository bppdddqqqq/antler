package render

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

type tables struct {
	Trunc []struct {
		In  string `json:"in"`
		N   int    `json:"n"`
		Out string `json:"out"`
	} `json:"trunc"`
	HumanSize []struct {
		In  *int64 `json:"in"`
		Out string `json:"out"`
	} `json:"human_size"`
	TS []struct {
		In  int64  `json:"in"`
		Out string `json:"out"`
	} `json:"ts"`
	Tilde []struct {
		In   string `json:"in"`
		Home string `json:"home"`
		Out  string `json:"out"`
	} `json:"tilde"`
}

func load(t *testing.T) tables {
	t.Helper()
	raw, err := os.ReadFile("../../tests/fixtures/render/render-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var tb tables
	if err := json.Unmarshal(raw, &tb); err != nil {
		t.Fatal(err)
	}
	return tb
}

func TestTruncMatchesPython(t *testing.T) {
	for _, c := range load(t).Trunc {
		if got := Trunc(c.In, c.N); got != c.Out {
			t.Errorf("Trunc(%q, %d) = %q, want %q", c.In, c.N, got, c.Out)
		}
	}
}

// Fit has no Python table: it exists only for a Go terminal column, so there is
// nothing on the other side to match. Count runes throughout -- "…" is three
// bytes and one rune, and a byte-counted cap would clip mid-character.
func TestFit(t *testing.T) {
	if got := Fit("short", 10); got != "short" {
		t.Fatalf("a string shorter than n must come back unchanged, got %q", got)
	}
	long := "0123456789012345"
	got := Fit(long, 10)
	if n := len([]rune(got)); n != 10 {
		t.Fatalf("Fit(%q, 10) = %q, want exactly 10 runes, got %d", long, got, n)
	}
	if !strings.HasSuffix(got, "…") {
		t.Fatalf("Fit(%q, 10) = %q, want it to end in the ellipsis", long, got)
	}
	if got := Fit(long, 0); got != "" {
		t.Fatalf("Fit(_, 0) = %q, want empty", got)
	}
	if got := Fit(long, -1); got != "" {
		t.Fatalf("Fit(_, -1) = %q, want empty", got)
	}
	if got := Fit(long, 1); got != "…" {
		t.Fatalf("Fit(_, 1) = %q, want just the ellipsis", got)
	}
}

func TestHumanSizeMatchesPython(t *testing.T) {
	for _, c := range load(t).HumanSize {
		if got := HumanSize(c.In); got != c.Out {
			t.Errorf("HumanSize(%v) = %q, want %q", c.In, got, c.Out)
		}
	}
}

func TestTSMatchesPython(t *testing.T) {
	utc, err := time.LoadLocation("UTC")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range load(t).TS {
		if got := tsIn(c.In, utc); got != c.Out {
			t.Errorf("TS(%d) = %q, want %q", c.In, got, c.Out)
		}
	}
}

func TestTildeMatchesPython(t *testing.T) {
	for _, c := range load(t).Tilde {
		if got := tildeWithHome(c.In, c.Home); got != c.Out {
			t.Errorf("Tilde(%q) = %q, want %q", c.In, got, c.Out)
		}
	}
}

// A table that failed to unmarshal would leave every loop above iterating zero
// times and every test passing vacuously.
func TestTablesAreActuallyPopulated(t *testing.T) {
	tb := load(t)
	for name, n := range map[string]int{
		"trunc": len(tb.Trunc), "human_size": len(tb.HumanSize),
		"ts": len(tb.TS), "tilde": len(tb.Tilde),
	} {
		if n < 5 {
			t.Errorf("%s table has only %d cases", name, n)
		}
	}
}

// --json output is the server's document re-rendered, and Python preserves the
// order the server sent. Decoding into a Go map would sort every object.
func TestOrderedJSONMatchesPythonDumps(t *testing.T) {
	raw, err := os.ReadFile("../../tests/fixtures/render/ordered-json-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		In   string `json:"in"`
		Want string `json:"want"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 5 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		got, err := OrderedJSON([]byte(c.In))
		if err != nil {
			t.Fatalf("OrderedJSON(%s): %v", c.In, err)
		}
		if string(got) != c.Want {
			t.Errorf("OrderedJSON(%s)\n got  %s\n want %s", c.In, got, c.Want)
		}
	}
}

func TestOrderedJSONKeepsKeyOrder(t *testing.T) {
	got, err := OrderedJSON([]byte(`{"zebra":1,"apple":2,"middle":3}`))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"zebra\": 1,\n  \"apple\": 2,\n  \"middle\": 3\n}"
	if string(got) != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// json.dumps keeps the ".0" on an integral float and Go's encoder drops it,
// which shows up in antler log's stale_hours.
func TestPyFloatMatchesJSONDumps(t *testing.T) {
	for _, c := range []struct {
		in   float64
		want string
	}{
		{48, "48.0"}, {24, "24.0"}, {4.5, "4.5"}, {0.5, "0.5"}, {0, "0.0"}, {1e20, "1e+20"},
	} {
		if got := PyFloat(c.in); got != c.want {
			t.Errorf("PyFloat(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestDurAndAgoAreCoarse(t *testing.T) {
	for _, c := range []struct {
		ms   int64
		want string
	}{
		{0, "just now"}, {59_000, "just now"}, {60_000, "1m"},
		{3_600_000, "1h"}, {86_400_000, "1d"}, {4 * 86_400_000, "4d"},
	} {
		if got := Dur(c.ms); got != c.want {
			t.Errorf("Dur(%d) = %q, want %q", c.ms, got, c.want)
		}
	}
	if got := Ago(0); got != "unknown" {
		t.Fatalf("Ago(0) = %q, want unknown -- no stamp is not the epoch", got)
	}
	now := time.Now()
	if got := agoAt(now.Add(-3*time.Hour).UnixMilli(), now); got != "3h ago" {
		t.Fatalf("got %q", got)
	}
	// A clock skew must not produce a negative duration.
	if got := agoAt(now.Add(time.Hour).UnixMilli(), now); got != "just now" {
		t.Fatalf("a future stamp gave %q", got)
	}
}

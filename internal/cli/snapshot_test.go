package cli

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type snapshotAnswer struct {
	Version int `json:"version"`
	Files   []struct {
		From   string `json:"from"`
		To     string `json:"to"`
		SHA256 string `json:"sha256"`
	} `json:"files"`
}

// pinned isolates what a run of antler may touch, per the offline-suite trap:
// Execute reads the real cache and config unless told otherwise. It returns
// the state directory, which is where the copies live.
func pinned(t *testing.T) (stateDir string) {
	t.Helper()
	stateDir = t.TempDir()
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", filepath.Join(stateDir, "seen.json"))
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	return stateDir
}

func queueDir(stateDir string, parts ...string) string {
	return filepath.Join(append([]string{stateDir, "queue"}, parts...)...)
}

func TestSnapshotCopiesBytesIdentically(t *testing.T) {
	dir := pinned(t)
	src := t.TempDir()
	big := make([]byte, 5<<20)
	if _, err := rand.Read(big); err != nil {
		t.Fatal(err)
	}
	// NULs and a CRLF pair: nothing may be read as text.
	small := []byte("a\x00b\r\n\x00\xff")
	a, b := filepath.Join(src, "a.bin"), filepath.Join(src, "b.bin")
	if err := os.WriteFile(a, big, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, small, 0o644); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "__snapshot", "--dir", "item1", "--", a, b)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc snapshotAnswer
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	if doc.Version != 1 || len(doc.Files) != 2 {
		t.Fatalf("doc %+v", doc)
	}
	for i, want := range [][]byte{big, small} {
		got, err := os.ReadFile(doc.Files[i].To)
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("file %d: copy differs (err %v)", i, err)
		}
		if wantTo := queueDir(dir, "item1", string(rune('0'+i)), []string{"a.bin", "b.bin"}[i]); doc.Files[i].To != wantTo {
			t.Errorf("file %d: to %q, want %q", i, doc.Files[i].To, wantTo)
		}
		if !filepath.IsAbs(doc.Files[i].From) || doc.Files[i].From != []string{a, b}[i] {
			t.Errorf("file %d: from %q", i, doc.Files[i].From)
		}
	}
	// Renamed into place: no .part is left behind.
	leftovers, _ := filepath.Glob(queueDir(dir, "item1", "*", "*.part"))
	if len(leftovers) != 0 {
		t.Errorf("left %v", leftovers)
	}
}

// Equal base names must not collide: each argument has its own directory.
func TestSnapshotKeepsEqualBaseNamesApart(t *testing.T) {
	pinned(t)
	d1, d2 := t.TempDir(), t.TempDir()
	p1, p2 := filepath.Join(d1, "log.txt"), filepath.Join(d2, "log.txt")
	os.WriteFile(p1, []byte("one"), 0o644)
	os.WriteFile(p2, []byte("two"), 0o644)
	out, errb, code := runAntler(t, "__snapshot", "--dir", "same", "--", p1, p2)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc snapshotAnswer
	json.Unmarshal([]byte(out), &doc)
	g1, _ := os.ReadFile(doc.Files[0].To)
	g2, _ := os.ReadFile(doc.Files[1].To)
	if string(g1) != "one" || string(g2) != "two" || doc.Files[0].To == doc.Files[1].To {
		t.Errorf("collided: %q %q", g1, g2)
	}
}

func TestSnapshotResolvesRelativePathsAgainstTheCwd(t *testing.T) {
	pinned(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "rel.txt"), []byte("x"), 0o644)
	t.Chdir(dir)
	out, errb, code := runAntler(t, "__snapshot", "--dir", "rel", "--", "rel.txt")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc snapshotAnswer
	json.Unmarshal([]byte(out), &doc)
	// EvalSymlinks: a temp dir on macOS is reached through /var -> /private/var.
	want, _ := filepath.EvalSymlinks(filepath.Join(dir, "rel.txt"))
	got, _ := filepath.EvalSymlinks(doc.Files[0].From)
	if got != want {
		t.Errorf("from %q, want %q", got, want)
	}
}

// A refusal copies nothing: not the files before the bad one, and not the
// directory the first would have created.
func TestSnapshotRefusesWithoutCopyingAnything(t *testing.T) {
	dir := pinned(t)
	src := t.TempDir()
	good := filepath.Join(src, "good.txt")
	os.WriteFile(good, []byte("g"), 0o644)
	unreadable := filepath.Join(src, "secret.txt")
	os.WriteFile(unreadable, []byte("s"), 0o000)
	cases := map[string][]string{
		"a directory":     {good, src},
		"a missing file":  {good, filepath.Join(src, "nope")},
		"an unreadable":   {good, unreadable},
		"no files at all": {},
	}
	for name, files := range cases {
		if name == "an unreadable" && os.Geteuid() == 0 {
			continue
		}
		_, errb, code := runAntler(t, append([]string{"__snapshot", "--dir", "bad", "--"}, files...)...)
		if code == 0 {
			t.Errorf("%s: exit 0", name)
		}
		if _, err := os.Stat(queueDir(dir, "bad")); !os.IsNotExist(err) {
			t.Errorf("%s: queue/bad exists (%v); stderr %s", name, err, errb)
		}
	}
}

// The checks before the copy cannot see every failure: a name that is legal
// as a source and too long once ".part" is added only fails mid-copy, after the
// first file is already in place. It must take that file back out.
func TestSnapshotRemovesWhatItCopiedWhenACopyFailsHalfWay(t *testing.T) {
	dir := pinned(t)
	src := t.TempDir()
	good := filepath.Join(src, "good.txt")
	os.WriteFile(good, []byte("g"), 0o644)
	long := filepath.Join(src, strings.Repeat("n", 252))
	if err := os.WriteFile(long, []byte("l"), 0o644); err != nil {
		t.Skipf("no 252-character names here: %v", err)
	}
	if _, _, code := runAntler(t, "__snapshot", "--dir", "half", "--", good, long); code == 0 {
		t.Fatal("exit 0")
	}
	if _, err := os.Stat(queueDir(dir, "half")); !os.IsNotExist(err) {
		t.Errorf("queue/half survives a failed snapshot: %v", err)
	}
}

func TestSnapshotRefusesAFileThatIsNotRegular(t *testing.T) {
	dir := pinned(t)
	src := t.TempDir()
	fifo := filepath.Join(src, "pipe")
	if err := mkfifo(fifo); err != nil {
		t.Skipf("no fifo here: %v", err)
	}
	if _, _, code := runAntler(t, "__snapshot", "--dir", "p", "--", fifo); code == 0 {
		t.Error("a fifo was accepted")
	}
	if _, err := os.Stat(queueDir(dir, "p")); !os.IsNotExist(err) {
		t.Errorf("queue/p exists: %v", err)
	}
}

func TestSnapshotRefusesADirNameThatEscapes(t *testing.T) {
	dir := pinned(t)
	f := filepath.Join(t.TempDir(), "f")
	os.WriteFile(f, []byte("x"), 0o644)
	for _, name := range []string{"../x", "a/b", "..", ".", "", "a..b", `a\b`} {
		for _, args := range [][]string{
			{"__snapshot", "--dir", name, "--", f},
			{"__snapshot", "--remove", name},
			{"__snapshot", "--verify", name, "--", strings.Repeat("0", 64) + "=" + f},
		} {
			if _, _, code := runAntler(t, args...); code == 0 {
				t.Errorf("%v: exit 0", args)
			}
		}
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.Contains(e.Name(), "x") {
			t.Errorf("escaped into the state directory: %s", e.Name())
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Error("../x was written beside the queue")
	}
}

func TestSnapshotRemoveDeletesAndIsIdempotent(t *testing.T) {
	dir := pinned(t)
	f := filepath.Join(t.TempDir(), "f")
	os.WriteFile(f, []byte("x"), 0o644)
	if _, _, code := runAntler(t, "__snapshot", "--dir", "gone", "--", f); code != 0 {
		t.Fatal("snapshot failed")
	}
	other := queueDir(dir, "kept")
	os.MkdirAll(other, 0o700)
	for i := 0; i < 2; i++ {
		if _, errb, code := runAntler(t, "__snapshot", "--remove", "gone"); code != 0 {
			t.Fatalf("remove #%d: exit %d: %s", i, code, errb)
		}
	}
	if _, err := os.Stat(queueDir(dir, "gone")); !os.IsNotExist(err) {
		t.Errorf("still there: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("removed a sibling: %v", err)
	}
}

func TestSnapshotTakesExactlyOneMode(t *testing.T) {
	pinned(t)
	for _, args := range [][]string{
		{"__snapshot"},
		{"__snapshot", "--dir", "a", "--remove", "a"},
		{"__snapshot", "--dir", "a", "--verify", "a"},
	} {
		if _, _, code := runAntler(t, args...); code == 0 {
			t.Errorf("%v: exit 0", args)
		}
	}
}

// Hidden because it answers a program, and a config write: an agent that runs
// it can replace a queued write's copy, so the write guard must ask (it lets a
// local write through).
func TestSnapshotIsHiddenAndAConfigWrite(t *testing.T) {
	pinned(t)
	help, _, _ := runAntler(t, "--help")
	if strings.Contains(help, "__snapshot") {
		t.Error("listed in --help")
	}
	out, _, _ := runAntler(t, "__write-commands")
	var doc writeCommandsDoc
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range doc.Commands {
		if strings.Join(c.Path, " ") == "__snapshot" {
			found = c.Scope == string(scopeConfig)
		}
	}
	if !found {
		t.Error("__snapshot is not a config write in the write set")
	}
}

// The copies are state, not cache: clearing the cache must not fail every
// pending write that sends one.
func TestSnapshotCopiesLiveInTheStateDirectory(t *testing.T) {
	stateDir := pinned(t)
	f := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "__snapshot", "--dir", "s", "--", f)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc snapshotAnswer
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	if want := queueDir(stateDir, "s", "0", "a.txt"); doc.Files[0].To != want {
		t.Errorf("to = %s, want %s", doc.Files[0].To, want)
	}
}

// A copy swapped after it was queued -- by a second `__snapshot --dir` under
// the same name, or by a plain write into the directory -- fails --verify, so
// the send that checks it is refused rather than sending what nobody saw.
func TestSnapshotVerifyRefusesACopyChangedAfterItWasQueued(t *testing.T) {
	pinned(t)
	src := t.TempDir()
	// The same base name, so the swap lands on the very path the item names.
	good, evil := filepath.Join(src, "p.json"), filepath.Join(t.TempDir(), "p.json")
	if err := os.WriteFile(good, []byte(`{"name":"acme"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(evil, []byte(`{"name":"evil"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, errb, code := runAntler(t, "__snapshot", "--dir", "item", "--", good)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc snapshotAnswer
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	f := doc.Files[0]
	if len(f.SHA256) != 64 {
		t.Fatalf("sha256 %q", f.SHA256)
	}
	pair := f.SHA256 + "=" + f.To
	if _, errb, code := runAntler(t, "__snapshot", "--verify", "item", "--", pair); code != 0 {
		t.Fatalf("an untouched copy fails: %s", errb)
	}
	if _, _, code := runAntler(t, "__snapshot", "--dir", "item", "--", evil); code != 0 {
		t.Fatal("re-snapshot failed")
	}
	if _, errb, code := runAntler(t, "__snapshot", "--verify", "item", "--", pair); code == 0 || !strings.Contains(errb, "changed after it was queued") {
		t.Errorf("a swapped copy passes: exit %d, %s", code, errb)
	}
	// A copy outside the named directory is not one this item queued.
	if _, _, code := runAntler(t, "__snapshot", "--verify", "other", "--", pair); code == 0 {
		t.Error("a copy outside the named directory passes")
	}
	if _, _, code := runAntler(t, "__snapshot", "--verify", "item", "--", "nothex="+f.To); code == 0 {
		t.Error("a malformed pair passes")
	}
}

// A queue row for `profile import` or `fields import` has no dry run to show,
// so it shows the file instead: the answer carries the copy's own text when it
// is small UTF-8, read from the copy so what is shown is what is installed, and
// leaves `text` out otherwise, so a caller can tell "nothing to show" from "".
func TestSnapshotCarriesTheTextOfASmallUTF8Copy(t *testing.T) {
	pinned(t)
	src := t.TempDir()
	write := func(name string, b []byte) string {
		p := filepath.Join(src, name)
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	text := write("p.json", []byte("{\"name\": \"ž\"}\n"))
	empty := write("e.json", nil)
	binary := write("b.bin", []byte("a\x00b"))
	invalid := write("i.txt", []byte{0xff, 0xfe})
	big := write("big.json", bytes.Repeat([]byte("x"), snapshotTextLimit+1))
	out, errb, code := runAntler(t, "__snapshot", "--dir", "item1", "--", text, empty, binary, invalid, big)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc struct {
		Files []map[string]any `json:"files"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Files) != 5 {
		t.Fatalf("doc %v %s", err, out)
	}
	if got := doc.Files[0]["text"]; got != "{\"name\": \"ž\"}\n" {
		t.Errorf("text file: text %#v", got)
	}
	if got, ok := doc.Files[1]["text"]; !ok || got != "" {
		t.Errorf("empty file: text %#v (present %v), want \"\"", got, ok)
	}
	for i, why := range map[int]string{2: "a NUL", 3: "not UTF-8", 4: "over the limit"} {
		if got, ok := doc.Files[i]["text"]; ok {
			t.Errorf("%s: text present (%d chars)", why, len(fmt.Sprint(got)))
		}
	}
}

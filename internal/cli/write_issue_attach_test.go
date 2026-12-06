package cli

import (
	"bytes"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFiles puts each name=content pair in one temporary directory and
// returns their paths in order.
func writeFiles(t *testing.T, pairs ...string) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for i := 0; i+1 < len(pairs); i += 2 {
		p := filepath.Join(dir, pairs[i])
		if err := os.WriteFile(p, []byte(pairs[i+1]), 0o600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, p)
	}
	return paths
}

func (h *issueWriteHarness) mutations() int {
	n := 0
	for _, r := range h.requests {
		if r.Method != "GET" {
			n++
		}
	}
	return n
}

// The request IS the write's correctness here, so it is asserted off the
// wire: --dry-run grades the body a command built and not what arrived.
// One POST carrying every file as a "file" part, and the XSRF opt-out Jira
// answers 403 without.
func TestIssueAttachPostsEveryFileAsOneFormWithTheXSRFHeader(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	paths := writeFiles(t, "tm.log", "line one\nline two\n", "b.zip", "\x00\x01\x02")
	if err := h.run(t, issueAttachRegistration(), append([]string{"PROJ-100"}, paths...)...); err != nil {
		t.Fatalf("%v\nstdout:\n%s\nstderr:\n%s", err, h.stdout, h.stderr)
	}
	m := h.mutation(t)
	if m.Method != "POST" || m.Path != "/rest/api/2/issue/PROJ-100/attachments" {
		t.Fatalf("sent %s %s", m.Method, m.Path)
	}
	var hdr http.Header
	for i, r := range h.requests {
		if r.Method == "POST" {
			hdr = h.headers[i]
		}
	}
	if got := hdr.Get("X-Atlassian-Token"); got != "no-check" {
		t.Fatalf("X-Atlassian-Token = %q", got)
	}
	mt, params, err := mime.ParseMediaType(hdr.Get("Content-Type"))
	if err != nil || mt != "multipart/form-data" {
		t.Fatalf("Content-Type %q", hdr.Get("Content-Type"))
	}
	mr := multipart.NewReader(bytes.NewReader(m.Body), params["boundary"])
	var got []string
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		got = append(got, p.FormName()+"|"+p.FileName()+"|"+string(b))
	}
	want := []string{"file|tm.log|line one\nline two\n", "file|b.zip|\x00\x01\x02"}
	if strings.Join(got, "\n--\n") != strings.Join(want, "\n--\n") {
		t.Fatalf("parts %q, want %q", got, want)
	}
	out := h.stdout.String()
	for _, w := range []string{
		"ATTACH 2 files to PROJ-100 (A summary)?",
		"tm.log (18 B)",
		"attached tm.log (id 10001, 18 B) to PROJ-100",
		"attached b.zip (id 10002, 3 B) to PROJ-100",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
}

// --dry-run names the files and sends nothing; the bytes never reach the
// terminal.
func TestIssueAttachDryRunSendsNothingAndPrintsNoBytes(t *testing.T) {
	h := newIssueWriteHarness(t, false, false)
	paths := writeFiles(t, "tm.log", "SECRET-LOOKING-BYTES")
	if err := h.run(t, issueAttachRegistration(), "PROJ-100", paths[0], "--dry-run"); err != nil {
		t.Fatal(err)
	}
	if n := h.mutations(); n != 0 {
		t.Fatalf("%d mutations under --dry-run", n)
	}
	out := h.stdout.String()
	if !strings.Contains(out, "[dry-run] POST https://") ||
		!strings.Contains(out, "/rest/api/2/issue/PROJ-100/attachments") ||
		!strings.Contains(out, "[dry-run] body: multipart/form-data: file=tm.log (20 bytes)") {
		t.Fatalf("dry run:\n%s", out)
	}
	if strings.Contains(out, "SECRET-LOOKING-BYTES") {
		t.Fatalf("the dry run printed the file:\n%s", out)
	}
}

// Every refusal about the files is local, so it comes before the issue is
// read and long before anything is sent -- a typo in a path must not be
// discovered after the other files were uploaded.
func TestIssueAttachRefusesABadFileBeforeAnythingIsSent(t *testing.T) {
	old := maxUploadBytes
	maxUploadBytes = 8
	t.Cleanup(func() { maxUploadBytes = old })

	dir := t.TempDir()
	good := writeFiles(t, "ok.txt", "fine")[0]
	empty := writeFiles(t, "empty.txt", "")[0]
	big := writeFiles(t, "big.txt", "123456789")[0]
	twin := writeFiles(t, "ok.txt", "other")[0] // same base name, different dir
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"missing", []string{good, filepath.Join(dir, "nope.txt")}, "nope.txt"},
		{"directory", []string{dir}, "not a regular file"},
		{"empty", []string{empty}, "is empty"},
		{"too big", []string{good, big}, "larger than"},
		{"two with one name", []string{good, twin}, "both named ok.txt"},
		{"too big together", []string{good, writeFiles(t, "more.txt", "fine")[0], writeFiles(t, "last.txt", "x")[0]}, "together"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newIssueWriteHarness(t, false, false)
			err := h.run(t, issueAttachRegistration(), append([]string{"PROJ-100"}, c.args...)...)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err %v, want it to mention %q", err, c.want)
			}
			if len(h.requests) != 0 {
				t.Fatalf("%d requests before the refusal: %+v", len(h.requests), h.requests)
			}
		})
	}
}

// gitlabAttachReply answers an attach against GitLab: the issue read for the
// confirmation, one upload reply per file, and the note.
func gitlabAttachReply(path string) string {
	switch {
	case strings.HasSuffix(path, "/uploads"):
		return `{"id":5,"alt":"tm.log","url":"/uploads/aaa/tm.log",` +
			`"full_path":"/-/project/77/uploads/aaa/tm.log","markdown":"[tm.log](/uploads/aaa/tm.log)"}`
	case strings.HasSuffix(path, "/notes"):
		return `{"id":9001,"body":"[tm.log](/uploads/aaa/tm.log)"}`
	case strings.HasSuffix(path, "/issues/42"):
		return `{"iid":42,"title":"A summary","state":"opened","web_url":"https://gitlab.example/acme/widgets/-/issues/42"}`
	}
	return `{}`
}

// On GitLab the command is an upload and then a note, the prompt says so,
// and the closing lines give the project file's own link -- the issue's link
// shows it only through the note.
func TestIssueAttachOnGitLabUploadsThenNotesAndSaysSo(t *testing.T) {
	h := newListHarness(t, "gitlab", []string{"acme/widgets"}, gitlabAttachReply)
	paths := writeFiles(t, "tm.log", "line one\n")
	if err := h.run(t, issueAttachRegistration(), "attach", "acme/widgets#42", paths[0], "--yes"); err != nil {
		t.Fatalf("%v\n%s%s", err, h.stdout, h.stderr)
	}
	var writes []string
	for _, u := range h.asked {
		if strings.Contains(u, "/uploads") || strings.Contains(u, "/notes") {
			writes = append(writes, u)
		}
	}
	want := []string{
		"/api/v4/projects/acme%2Fwidgets/uploads",
		"/api/v4/projects/acme%2Fwidgets/issues/42/notes",
	}
	if strings.Join(writes, " ") != strings.Join(want, " ") {
		t.Fatalf("writes %v, want %v", writes, want)
	}
	out := h.stdout.String()
	for _, w := range []string{
		"ATTACH 1 file to acme/widgets#42 (A summary)?",
		"Each file becomes a project file, linked from one new note on the issue.",
		"uploaded tm.log (9 B) for acme/widgets#42",
		"/-/project/77/uploads/aaa/tm.log",
		"linked from note 9001 on acme/widgets#42",
	} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
}

// GitHub is the one tracker left without an upload, and it refuses by name
// before anything is read -- files included.
func TestIssueAttachOnGitHubIsRefusedByName(t *testing.T) {
	h := newListHarness(t, "github", []string{"acme/widgets"}, func(string) string { return `{}` })
	err := h.run(t, issueAttachRegistration(), "attach", "acme/widgets#42", "no-such-file", "--yes")
	if err == nil || !strings.Contains(err.Error(), "no issue upload in its API") {
		t.Fatalf("err %v", err)
	}
	if len(h.asked) != 0 {
		t.Fatalf("asked %v before refusing", h.asked)
	}
}

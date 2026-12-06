package jenkinsv2

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// logServer serves one build's log the way Jenkins' progressiveText does --
// from the byte offset `start`, CRLF-ended (LineEndNormalizingWriter, the
// measured shape of the node log's), with X-Text-Size the log's whole length,
// and back from 0 when start is past the end ("text rolled over") -- and its
// consoleText whole, LF-ended. sized false leaves X-Text-Size off, as a proxy
// that strips it would. Every request is recorded, with how many bytes of its
// body the client actually read.
type logServer struct {
	log    string
	sized  bool
	asked  []string
	served []int
}

func (s *logServer) adapter(t *testing.T) *Adapter {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.asked = append(s.asked, r.URL.RequestURI())
		w.Header().Set("Content-Type", "text/plain;charset=UTF-8")
		body := s.log
		if strings.HasSuffix(r.URL.Path, "/wfapi/log") {
			// A step whose short log is capped, so StepLog reads the node's.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"hasMore":true,"text":"cut"}`))
			return
		}
		if strings.HasSuffix(r.URL.Path, "/logText/progressiveText") {
			start, _ := strconv.Atoi(r.URL.Query().Get("start"))
			if start > len(s.log) {
				start = 0
			}
			if s.sized {
				w.Header().Set("X-Text-Size", strconv.Itoa(len(s.log)))
			}
			body = strings.ReplaceAll(s.log[start:], "\n", "\r\n")
		}
		n, _ := w.Write([]byte(body))
		s.served = append(s.served, n)
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "t", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k", Kind: "jenkins"},
		secret.Credentials(secret.Fake{"k": "token"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	return New(c)
}

// numbered is n lines, "line 1" to "line n", each padded to width bytes.
func numbered(n, width int) string {
	var sb strings.Builder
	for i := 1; i <= n; i++ {
		l := fmt.Sprintf("line %d ", i)
		sb.WriteString(l + strings.Repeat("x", max(0, width-len(l)-1)) + "\n")
	}
	return sb.String()
}

func lastLines(t *testing.T, text string) []string {
	t.Helper()
	if strings.Contains(text, "\r") {
		t.Errorf("the tail carries a CR: %q", text[:min(len(text), 80)])
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// D7: Console read consoleText from the start, capped at 64 MiB, and took the
// last lines of what it had -- so a log past the cap had its "tail" from the
// middle. The tail is consoleText read to its end now, with only a window of
// its last bytes kept.
//
// It is not progressiveText from an offset: Stapler's LargeText answers that
// by spooling the text from start into memory before it sends a header, so
// asking it from 0 for the size made the shared Jenkins hold the whole log,
// where consoleText is streamed (M1, phase 1-2 review).
func TestAConsoleTailIsReadFromTheEnd(t *testing.T) {
	s := &logServer{log: numbered(20000, 100), sized: true} // 2 MB
	a := s.adapter(t)
	text, truncated, err := a.Console(context.Background(), ci.JobPath{"team-folder", "deploy-one"}, 12, 200)
	if err != nil {
		t.Fatal(err)
	}
	lines := lastLines(t, text)
	if len(lines) != 200 || !strings.HasPrefix(lines[0], "line 19801 ") || !strings.HasPrefix(lines[199], "line 20000 ") || !truncated {
		t.Fatalf("got %d lines, %q to %q, truncated %v", len(lines), lines[0][:12], lines[len(lines)-1][:12], truncated)
	}
	if len(s.asked) != 1 || !strings.HasSuffix(s.asked[0], "/job/team-folder/job/deploy-one/12/consoleText") {
		t.Fatalf("asked %v, want consoleText once", s.asked)
	}
}

// A log shorter than the tail is the whole log, not truncated.
func TestASmallConsoleIsOneRead(t *testing.T) {
	s := &logServer{log: numbered(500, 20), sized: true}
	a := s.adapter(t)
	text, truncated, err := a.Console(context.Background(), ci.JobPath{"j"}, 3, 200)
	if err != nil {
		t.Fatal(err)
	}
	lines := lastLines(t, text)
	if len(lines) != 200 || !strings.HasPrefix(lines[0], "line 301 ") || !truncated || len(s.asked) != 1 {
		t.Fatalf("got %d lines from %q, truncated %v, asked %v", len(lines), lines[0], truncated, s.asked)
	}
	all, truncated, err := a.Console(context.Background(), ci.JobPath{"j"}, 3, 600)
	if err != nil || truncated || len(lastLines(t, all)) != 500 {
		t.Fatalf("a tail longer than the log: truncated %v, %v", truncated, err)
	}
}

// Lines longer than the window allows for are still n lines: the window
// widens while it holds fewer than n of them.
func TestATailOfLongLinesWidensItsWindow(t *testing.T) {
	s := &logServer{log: numbered(40, 20<<10), sized: true} // 800 KiB, 20 KiB a line
	a := s.adapter(t)
	text, truncated, err := a.Console(context.Background(), ci.JobPath{"j"}, 3, 10)
	if err != nil {
		t.Fatal(err)
	}
	lines := lastLines(t, text)
	if len(lines) != 10 || !strings.HasPrefix(lines[0], "line 31 ") || !truncated {
		t.Fatalf("got %d lines from %q, truncated %v (asked %v)", len(lines), lines[0][:10], truncated, s.asked)
	}
}

// A step's log has no streamed endpoint -- <node>/log answers Jenkins' HTML
// page for the step -- so its tail is the one progressiveText read from 0
// that the whole step's log always was, kept to a window as it arrives. It is
// not a read from 0 for the size followed by a second for the window: the
// first one alone made the server spool the whole log.
func TestAStepLogTailIsOneReadKeptToAWindow(t *testing.T) {
	s := &logServer{log: numbered(20000, 100), sized: true}
	a := s.adapter(t)
	text, truncated, err := a.StepLog(context.Background(), ci.JobPath{"j"}, 7, "105", 200)
	if err != nil {
		t.Fatal(err)
	}
	lines := lastLines(t, text)
	if len(lines) != 200 || !strings.HasPrefix(lines[0], "line 19801 ") || !strings.HasPrefix(lines[199], "line 20000 ") || !truncated {
		t.Fatalf("got %d lines, %q to %q, truncated %v", len(lines), lines[0][:12], lines[len(lines)-1][:12], truncated)
	}
	if len(s.asked) != 2 || !strings.HasSuffix(s.asked[1], "/7/execution/node/105/log/logText/progressiveText?start=0") {
		t.Fatalf("asked %v, want the short log, then the node's log once from 0", s.asked)
	}
}

// lineStream is an endless-looking log generated as it is read: n lines of
// "line <i> " padded to width, so a test can stream more than any cap
// without holding it.
type lineStream struct {
	n, width, next int
	pending        []byte
}

func (l *lineStream) Read(p []byte) (int, error) {
	for len(l.pending) < len(p) && l.next < l.n {
		l.next++
		s := fmt.Sprintf("line %d ", l.next)
		l.pending = append(l.pending, s+strings.Repeat("x", max(0, l.width-len(s)-1))+"\n"...)
	}
	if len(l.pending) == 0 {
		return 0, io.EOF
	}
	n := copy(p, l.pending)
	l.pending = l.pending[n:]
	return n, nil
}

// A log past 64 MiB still has its real end as its tail -- nothing caps the
// read, only what is kept -- and what is kept stays a window, not the log.
func TestATailPastSixtyFourMiBIsTheEnd(t *testing.T) {
	const n = 700000 // 100 bytes a line: about 67 MiB
	text, truncated, kept, err := tailOf(&lineStream{n: n, width: 100}, 50)
	if err != nil {
		t.Fatal(err)
	}
	lines := lastLines(t, text)
	if len(lines) != 50 || !strings.HasPrefix(lines[49], fmt.Sprintf("line %d ", n)) || !truncated {
		t.Fatalf("got %d lines ending %q, truncated %v", len(lines), lines[len(lines)-1][:14], truncated)
	}
	if kept > 4*int(tailWindow(50)) {
		t.Errorf("held %d bytes at most for a tail of 50 lines, want a window of about %d", kept, tailWindow(50))
	}
}

// The plain-text path dies on HTML as the JSON path does: a portal's login
// page is not the log.
func TestAnHTMLAnswerToTheConsoleIsRefused(t *testing.T) {
	a, _ := serve(t, func(string) (int, string) { return 200, "<!DOCTYPE html><html>Sign in</html>" })
	for _, tail := range []int{200, 0} {
		_, _, err := a.Console(context.Background(), ci.JobPath{"j"}, 3, tail)
		if !errors.Is(err, transport.ErrNotText) {
			t.Errorf("tail %d: err = %v, want ErrNotText", tail, err)
		}
	}
}

// A full read keeps at most ci.LogCap of a log, and says when that is where it
// stopped: it used to end there as if the log ended there (P2-A, parked).
func TestAFullReadPastTheCapSaysItWasCut(t *testing.T) {
	big := &http.Response{Body: io.NopCloser(&lineStream{n: ci.LogCap/100 + 10, width: 100})}
	body, cut, err := readText(big)
	if err != nil || !cut || len(body) != ci.LogCap {
		t.Fatalf("read %d bytes, cut %v, err %v; want %d, cut", len(body), cut, err, ci.LogCap)
	}
	small := &http.Response{Body: io.NopCloser(&lineStream{n: 10, width: 100})}
	if body, cut, err := readText(small); err != nil || cut || len(body) != 1000 {
		t.Fatalf("a short log: %d bytes, cut %v, err %v", len(body), cut, err)
	}
	exact := &http.Response{Body: io.NopCloser(io.LimitReader(&lineStream{n: ci.LogCap/100 + 10, width: 100}, ci.LogCap))}
	if body, cut, err := readText(exact); err != nil || cut || len(body) != ci.LogCap {
		t.Fatalf("a log of exactly the cap: %d bytes, cut %v, err %v", len(body), cut, err)
	}
}

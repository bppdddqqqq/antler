package transport

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func streamClient(t *testing.T, h http.HandlerFunc) (*Client, func()) {
	t.Helper()
	srv := httptest.NewServer(h)
	c := newTestClient(t, srv)
	return c, srv.Close
}

func TestStreamWritesTheBody(t *testing.T) {
	c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Accept"); got != "*/*" {
			t.Errorf("Accept = %q, want */* -- a binary body is not JSON", got)
		}
		w.Write([]byte("payload"))
	})
	defer done()
	dest := filepath.Join(t.TempDir(), "file.bin")
	n, err := c.Stream(context.Background(), "/x", nil, dest, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n != 7 {
		t.Fatalf("wrote %d bytes", n)
	}
	body, _ := os.ReadFile(dest)
	if string(body) != "payload" {
		t.Fatalf("file holds %q", body)
	}
}

// Rail 4: an interrupted download leaves nothing that looks complete. The
// temporary sibling is removed, and the destination is never created.
func TestAnInterruptedDownloadLeavesNothing(t *testing.T) {
	c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("x", 4096)))
	})
	defer done()
	dir := t.TempDir()
	dest := filepath.Join(dir, "file.bin")
	_, err := c.Stream(context.Background(), "/x", nil, dest, 10)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v, want ErrTooLarge", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("the destination must not exist after a failed download")
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatal("the .part sibling must be removed")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("left %d file(s) behind", len(entries))
	}
}

// B2: a .part another account planted as a link -- to ~/.bashrc, say -- was
// opened with os.Create, which follows it and writes the download through it.
// It is neither written through nor removed, the download is refused naming
// it, and the file it points at is untouched.
func TestPartFileDoesNotFollowASymlink(t *testing.T) {
	c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("attacker's bytes"))
	})
	defer done()
	victim := filepath.Join(t.TempDir(), "bashrc")
	if err := os.WriteFile(victim, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "file.bin")
	if err := os.Symlink(victim, dest+".part"); err != nil {
		t.Skipf("cannot make a symbolic link here: %v", err)
	}
	_, err := c.Stream(context.Background(), "/x", nil, dest, 0)
	if err == nil || !strings.Contains(err.Error(), dest+".part") {
		t.Fatalf("err = %v, want a refusal naming %s.part", err, dest)
	}
	if got, _ := os.ReadFile(victim); string(got) != "original" {
		t.Fatalf("the link's target now holds %q", got)
	}
	if fi, err := os.Lstat(dest + ".part"); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the planted link was removed or replaced: %v, %v", fi, err)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("the destination was written: %v", err)
	}
}

// The .part is now opened exclusively, so one left by a run that was killed
// mid-download would refuse every later one for the same file. A regular file
// there is that leftover, and goes first.
func TestAStalePartFromACrashedRunIsRemovedFirst(t *testing.T) {
	c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("payload"))
	})
	defer done()
	dest := filepath.Join(t.TempDir(), "file.bin")
	if err := os.WriteFile(dest+".part", []byte("half a download from a run that was killed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stream(context.Background(), "/x", nil, dest, 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "payload" {
		t.Fatalf("file holds %q", got)
	}
	if _, err := os.Lstat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatalf("the .part is still there: %v", err)
	}
}

// A download over a file already at dest replaces it: the caller owns the
// folder, and the earlier copy is the same attachment fetched before.
func TestStreamReplacesAnEarlierCopy(t *testing.T) {
	c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("new"))
	})
	defer done()
	dest := filepath.Join(t.TempDir(), "file.bin")
	if err := os.WriteFile(dest, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Stream(context.Background(), "/x", nil, dest, 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); string(got) != "new" {
		t.Fatalf("file holds %q", got)
	}
}

// shortWindows shrinks the JSON deadline and the streaming idle window for one
// test, so a limit is graded in milliseconds rather than spent in seconds.
func shortWindows(t *testing.T, request, idle time.Duration) {
	t.Helper()
	pr, pi := requestTimeout, idleTimeout
	requestTimeout, idleTimeout = request, idle
	t.Cleanup(func() { requestTimeout, idleTimeout = pr, pi })
}

// trickle answers n bytes, one every gap, each flushed: a slow link that
// never stops.
func trickle(n int, gap time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		for i := 0; i < n; i++ {
			w.Write([]byte("x"))
			w.(http.Flusher).Flush()
			time.Sleep(gap)
		}
	}
}

// D2: every download and every CI log was cut at 30 seconds however steadily
// it arrived, because http.Client.Timeout covers the body read. A body that
// keeps arriving outlives both windows -- read by Stream, as an attachment
// is, and through Do, as a Jenkins console or a GitHub job log is.
func TestATransferThatKeepsArrivingIsNotCutOff(t *testing.T) {
	const n, gap, window = 25, 20 * time.Millisecond, 200 * time.Millisecond
	t.Run("Stream", func(t *testing.T) {
		shortWindows(t, window, window)
		c, done := streamClient(t, trickle(n, gap))
		defer done()
		got, err := c.Stream(context.Background(), "/x", nil, filepath.Join(t.TempDir(), "f.bin"), 0)
		if err != nil || got != n {
			t.Fatalf("wrote %d of %d bytes: %v", got, n, err)
		}
	})
	t.Run("Do", func(t *testing.T) {
		shortWindows(t, window, window)
		c, done := streamClient(t, trickle(n, gap))
		defer done()
		resp, err := c.Do(context.Background(), "GET", "/consoleText", nil, nil, "text/plain")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || len(body) != n {
			t.Fatalf("read %d of %d bytes: %v", len(body), n, err)
		}
	})
}

// The other half of the idle window: a body that stops arriving fails, and
// says so -- not "Is the VPN up?", and not a bare context error -- and the
// half-written file goes, as any interrupted download's does.
func TestATransferThatStallsFailsSayingItStalled(t *testing.T) {
	shortWindows(t, 300*time.Millisecond, 100*time.Millisecond)
	release := make(chan struct{})
	c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("abc"))
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer done()
	defer close(release)
	dir := t.TempDir()
	dest := filepath.Join(dir, "f.bin")
	_, err := c.Stream(context.Background(), "/x", nil, dest, 0)
	if !errors.Is(err, ErrStalled) || !strings.Contains(err.Error(), "stalled") {
		t.Fatalf("got %v, want ErrStalled saying it stalled", err)
	}
	if errors.Is(err, ErrUnreachable) {
		t.Fatalf("a stalled body reads as an unreachable host: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a stalled download left %d file(s) behind", len(entries))
	}
}

// A JSON call keeps its whole-request deadline: one that has not answered,
// or has not FINISHED answering, when it runs out fails as it always did. A
// trickling body must not keep it alive -- that is the stream's rule, not
// the JSON path's.
func TestAJSONCallPastItsDeadlineStillFails(t *testing.T) {
	shortWindows(t, 100*time.Millisecond, 10*time.Second)
	t.Run("no answer", func(t *testing.T) {
		release := make(chan struct{})
		c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-release:
			case <-r.Context().Done():
			}
		})
		defer done()
		defer close(release)
		// A watchdog, so a call with no deadline fails here by name rather
		// than hanging the suite until go test's own timeout.
		got := make(chan error, 1)
		go func() {
			var out map[string]any
			got <- c.JSON(context.Background(), "/x", nil, &out)
		}()
		select {
		case err := <-got:
			if !errors.Is(err, ErrUnreachable) {
				t.Fatalf("got %v, want ErrUnreachable, as a timed-out read has always been", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("a JSON call with no answer outlived its deadline")
		}
	})
	t.Run("a body still arriving", func(t *testing.T) {
		c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
			w.Write([]byte(`{"a":"`))
			trickle(25, 20*time.Millisecond)(w, r)
			w.Write([]byte(`"}`))
		})
		defer done()
		var out map[string]any
		if err := c.JSON(context.Background(), "/x", nil, &out); err == nil {
			t.Fatalf("a JSON body trickled past its deadline was accepted: %v", out)
		}
	})
}

// A cap of zero means no cap, which is what --max-bytes 0 asks for.
func TestZeroMeansNoCap(t *testing.T) {
	c, done := streamClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(strings.Repeat("x", 200000)))
	})
	defer done()
	dest := filepath.Join(t.TempDir(), "big.bin")
	n, err := c.Stream(context.Background(), "/x", nil, dest, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n != 200000 {
		t.Fatalf("wrote %d", n)
	}
}

// M2: a write the server accepted -- its status line said 2xx -- whose body
// then stalled past the deadline, or was cut off, landed. It used to fail as
// the bare "did not finish answering", which reads like a write that failed
// and invites the second copy C4 is about; it is ErrMayHaveLanded, saying not
// to send it again. Send and SendReply both.
func TestAWriteWhoseAcceptedAnswerDoesNotFinishMayHaveLanded(t *testing.T) {
	shortWindows(t, 150*time.Millisecond, 10*time.Second)
	stall := func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
		w.Write([]byte(`{"id":`))
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}
	for name, send := range map[string]func(c *Client) error{
		"Send": func(c *Client) error {
			_, err := c.Send(context.Background(), "POST", "/x", nil, map[string]any{"a": 1})
			return err
		},
		"SendReply": func(c *Client) error {
			_, err := c.SendReply(context.Background(), "POST", "/x", nil, map[string]any{"a": 1})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, done := streamClient(t, stall)
			defer done()
			err := send(c)
			if !errors.Is(err, ErrMayHaveLanded) {
				t.Fatalf("got %v, want ErrMayHaveLanded", err)
			}
			for _, want := range []string{"HTTP 201", "did not finish arriving", "not send it again"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q does not say %q", err, want)
				}
			}
		})
	}
	// A read cut off the same way is not a write and says nothing of landing.
	c, done := streamClient(t, stall)
	defer done()
	var out map[string]any
	if err := c.JSON(context.Background(), "/x", nil, &out); err == nil || errors.Is(err, ErrMayHaveLanded) {
		t.Fatalf("a read's cut-off answer: %v", err)
	}
}

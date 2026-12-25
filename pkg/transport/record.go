//go:build !antler_carried

package transport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/transport/web"
)

// The other half of the replay seam. Options.Record (in the CLI,
// $ANTLER_HTTP_RECORD) names a directory, and while it is set every
// successful READ is written there under the key replay looks it up by, in the shape replayResponse serves -- so a directory recorded
// here is one ANTLER_HTTP_REPLAY can answer from, byte for byte.
//
// It was the Python implementation's, and CLAUDE.md and the port handover both said it
// survived the port. It had not: the Go binary only read the variable to
// refuse writes under it, so setting it recorded nothing and said nothing
// (found 2026-09-25, when a GitLab measurement needed the raw payload that
// `pr list --json-raw` refuses for GitLab). This is the port.
//
// What it will not do, each for a reason:
//   - Record a write. write.Call already refuses every mutation while this is
//     set, and `do` records only on the retrying path, which is every read.
//   - Record a body that is not JSON. The replay format stores a body as a
//     JSON value; an attachment's bytes are not one, and Stream's callers
//     read them straight to disk.
//   - Record every header. Replay needs a few -- X-AUSERNAME is how Bitbucket
//     says who a credential is, X-Total and the paging headers are counts --
//     and a Set-Cookie written to disk is a session anybody reading the
//     directory could use. So headers come from an allowlist.
//   - Fail quietly. A recording nobody can write is an error, because the
//     person who set the variable asked for the file.
//
// A recording holds real server content, which is why the files are 0600 and
// why tests/fixtures/recordings/ is gitignored.

// recordedHeaders is every response header a recording keeps.
var recordedHeaders = []string{
	"Content-Type", "X-AUSERNAME",
	"X-Total", "X-Total-Pages", "X-Next-Page", "X-Page", "X-Per-Page", "X-Prev-Page",
	"Link",
}

// record writes resp to dir under the request's replay key and hands back a
// response whose body is the bytes it read, closing the original on Close so
// the host's slot is released exactly when the caller is done with it.
func record(dir, method, path string, q url.Values, canonical []byte, resp *web.Response) (*web.Response, error) {
	// Decided from the header BEFORE reading, so an attachment is never
	// pulled into memory just to learn it is not JSON: for Stream the body
	// read is the download, and it goes to disk as it arrives.
	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.Contains(ct, "json") {
		return resp, nil
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		resp.Body.Close()
		return nil, err
	}
	resp.Body = replayedBody{Reader: bytes.NewReader(raw), close: resp.Body.Close}
	if !json.Valid(raw) && len(bytes.TrimSpace(raw)) > 0 {
		return resp, nil
	}
	body := json.RawMessage("null")
	if len(bytes.TrimSpace(raw)) > 0 {
		body = raw
	}
	hdr := map[string]string{}
	for _, h := range recordedHeaders {
		if v := resp.Header.Get(h); v != "" {
			hdr[h] = v
		}
	}
	params := map[string]string{}
	for k, v := range q {
		params[k] = strings.Join(v, ",")
	}
	reqBody := json.RawMessage("null")
	if canonical != nil {
		reqBody = canonical
	}
	doc := struct {
		Request struct {
			Method string            `json:"method"`
			Path   string            `json:"path"`
			Params map[string]string `json:"params"`
			Body   json.RawMessage   `json:"body"`
		} `json:"request"`
		Status  int               `json:"status"`
		Headers map[string]string `json:"headers"`
		Body    json.RawMessage   `json:"body"`
	}{Status: resp.StatusCode, Headers: hdr, Body: body}
	doc.Request.Method, doc.Request.Path, doc.Request.Params, doc.Request.Body = method, path, params, reqBody
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("ANTLER_HTTP_RECORD: %v", err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("ANTLER_HTTP_RECORD=%s cannot be created: %v", dir, err)
	}
	// A .part renamed into place, as Stream does, so an interrupted run never
	// leaves a truncated file that replay would read as a recording.
	name := filepath.Join(dir, replayKey(method, path, q, canonical))
	part := name + ".part"
	if err := os.WriteFile(part, append(out, '\n'), 0o600); err != nil {
		return nil, fmt.Errorf("ANTLER_HTTP_RECORD=%s: %v", dir, err)
	}
	if err := os.Rename(part, name); err != nil {
		os.Remove(part)
		return nil, fmt.Errorf("ANTLER_HTTP_RECORD=%s: %v", dir, err)
	}
	return resp, nil
}

// replayedBody is bytes already read, closing the original body on Close.
type replayedBody struct {
	*bytes.Reader
	close func() error
}

func (b replayedBody) Close() error { return b.close() }

//go:build !antler_carried

package transport

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/transport/web"
)

// The porting-parity seam. Options.Replay (in the CLI, $ANTLER_HTTP_REPLAY)
// names a directory of recorded responses; while it is set, Do serves from
// that directory and makes no network call and reads no credential -- the
// same contract the Python implementation's _response() has, so both binaries
// can be fed the exact same bytes.
//
// It is not a mock of the Atlassian API and does not try to be one. There is
// deliberately no fallback and no fuzzy match: a missing recording fails
// loudly naming the key it wanted, rather than quietly answering with a
// different one.

// replayKeyMax is the point past which a key is hashed. A filename no
// filesystem will take is worse than an ugly one: macOS and Linux both stop at
// 255 bytes, and `antler issue` asks for eighteen fields in one query string.
const replayKeyMax = 200

// replayKey is a port of the Python _replay_key(). Both implementations read
// the same fixture directory, so the two must agree exactly -- including the
// digest, which replaces a long query rather than truncating it so two requests
// differing only past the cut cannot share one recording.
// A body is folded in for the same reason a long query is hashed: antler jql, antler
// issues and antler mine all POST to /rest/api/2/search with different queries in
// the body and nothing at all in the path, so without this they key identically
// and a recording of one answers for another.
func replayKey(method, path string, q url.Values, body []byte) string {
	route := strings.ReplaceAll(strings.Trim(path, "/"), "/", "_")
	query := ""
	if len(q) > 0 {
		query = q.Encode() // sorted by key, like Python's sorted(params.items())
	}
	if body != nil {
		sum := sha256.Sum256(body)
		if query != "" {
			query += "_"
		}
		query += "b" + hex.EncodeToString(sum[:])[:16]
	}
	name := fmt.Sprintf("%s_%s_%s.json", method, route, query)
	if len(name) <= replayKeyMax {
		return name
	}
	sum := sha256.Sum256([]byte(method + "|" + route + "|" + query))
	short := route
	if r := []rune(route); len(r) > 100 {
		short = string(r[:100])
	}
	return fmt.Sprintf("%s_%s_%s.json", method, short, hex.EncodeToString(sum[:])[:16])
}

type recorded struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

func replayResponse(dir, method, path string, q url.Values, body []byte) (*web.Response, error) {
	key := replayKey(method, path, q, body)
	fixture := filepath.Join(dir, key)
	raw, err := os.ReadFile(fixture)
	if err != nil {
		// Named as the CLI's variable, which is how its users set this
		// value and what the words have always said; a library caller only
		// sees it when it asked for replay itself.
		return nil, fmt.Errorf("ANTLER_HTTP_REPLAY=%s has no recording for %s %s -- looked for %s",
			dir, method, path, key)
	}
	var rec recorded
	if err := json.Unmarshal(raw, &rec); err != nil {
		return nil, fmt.Errorf("recorded response %s is not valid JSON: %v", key, err)
	}

	// A recorded body is normally an object, but a string body is stored as a
	// JSON string and must be served as its *contents*, not as a quoted
	// literal -- that is what the Python implementation does with isinstance(body, str).
	respBody := []byte(rec.Body)
	if len(respBody) > 0 && respBody[0] == '"' {
		var s string
		if err := json.Unmarshal(rec.Body, &s); err == nil {
			respBody = []byte(s)
		}
	}
	if string(bytes.TrimSpace(respBody)) == "null" {
		respBody = nil
	}

	status := rec.Status
	if status == 0 {
		status = 200
	}
	hdr := web.Header{}
	for k, v := range rec.Headers {
		hdr.Set(k, v)
	}
	return &web.Response{
		StatusCode: status,
		Header:     hdr,
		Body:       io.NopCloser(bytes.NewReader(respBody)),
	}, nil
}

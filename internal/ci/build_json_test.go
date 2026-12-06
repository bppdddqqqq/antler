package ci

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// A build with no timestamp must not print the zero time, which reads as a
// real date in 1 AD.
func TestABuildWithoutATimestampOmitsStarted(t *testing.T) {
	out, err := json.Marshal(Build{Number: 1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "started") || strings.Contains(string(out), "0001-01-01") {
		t.Errorf("zero time written: %s", out)
	}
	out, _ = json.Marshal(Build{Number: 1, Started: time.UnixMilli(1760000000000).UTC()})
	if !strings.Contains(string(out), `"started":"2025-10-09T08:53:20Z"`) {
		t.Errorf("started missing: %s", out)
	}
}

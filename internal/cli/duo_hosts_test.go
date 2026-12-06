package cli

import (
	"encoding/json"
	"net"
	"testing"
)

// Follow-up 8: the duo harness's hosts are loopback authorities, which
// pkg/transport never paces. Its tests were spending seconds waiting out a
// three-a-second budget meant for a server other people share.
func TestTheDuoHarnessHostsAreNeverPaced(t *testing.T) {
	for _, doc := range []string{alphaProfile, betaProfile} {
		var p struct {
			Sources map[string]struct{ Host string } `json:"sources"`
		}
		if err := json.Unmarshal([]byte(doc), &p); err != nil {
			t.Fatal(err)
		}
		for name, s := range p.Sources {
			h, _, err := net.SplitHostPort(s.Host)
			if err != nil {
				h = s.Host
			}
			if ip := net.ParseIP(h); h != "localhost" && (ip == nil || !ip.IsLoopback()) {
				t.Errorf("source %s is at %s, which is paced; use a loopback authority", name, s.Host)
			}
		}
	}
}

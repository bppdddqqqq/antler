package cli

import (
	"path/filepath"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/transport"
)

// The transport reads no environment, so this is the one place the CLI's
// replay and record seams and its machine-wide rate files reach a client.
// Dropping RateDir here would quietly make every command pace per process.
func TestCLIOptionsCarryTheEnvironment(t *testing.T) {
	root := t.TempDir()
	replay, record := t.TempDir(), t.TempDir()
	t.Setenv("ANTLER_CACHE", root)
	t.Setenv("ANTLER_HTTP_REPLAY", replay)
	t.Setenv("ANTLER_HTTP_RECORD", record)
	want := transport.Options{
		Replay:  replay,
		Record:  record,
		RateDir: filepath.Join(root, "antler", "rate"),
	}
	if got := cliOptions(); got != want {
		t.Fatalf("cliOptions() = %+v, want %+v", got, want)
	}
}

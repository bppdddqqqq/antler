package tui

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/tracker/jirav2"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// TestFixturesAreServedByTheReplaySeam pins amendment A2: the TUI does not
// derive a fixture name of its own. It asks through the same client antler itself
// replays through, so one recorded directory answers both -- which is what lets
// the TUI be exercised against tests/fixtures/replay, the corpus the design
// names as its defence against behaviour drift.
//
// It goes through the tracker adapter now rather than through a Source, since
// that is what `antler tui --fixtures` actually drives after phase 1. The property
// under test is unchanged and so is the reason it matters.
//
// The filename is written out rather than computed from transport.replayKey. If it
// were computed, a change to the scheme would move both sides together and this
// test would keep passing while the recorded corpus stopped being readable.
func TestFixturesAreServedByTheReplaySeam(t *testing.T) {
	dir := t.TempDir()
	rec := `{"status":200,"headers":{"Content-Type":"application/json"},` +
		`"body":{"key":"ABC-1","fields":{"summary":"a summary"}}}`
	name := "GET_rest_api_2_issue_ABC-1_4c9a083bbba908f7.json"
	if err := os.WriteFile(filepath.Join(dir, name), []byte(rec), 0o600); err != nil {
		t.Fatal(err)
	}

	// No httptest server: under Options.Replay (which the CLI fills from
	// ANTLER_HTTP_REPLAY) transport.Do makes no network call and reads no
	// credential, which is the property that makes this the right seam for
	// --fixtures.
	c, err := transport.New(
		config.Target{Name: "jira", Host: "example.invalid", CredentialKey: "svc", Kind: "jira"},
		secret.Credentials(secret.Fake{"svc": "tok"}), transport.Options{Replay: dir},
	)
	if err != nil {
		t.Fatal(err)
	}
	iss, err := jirav2.New(c, "").Issue(context.Background(), "ABC-1", nil)
	if err != nil {
		t.Fatalf("Issue through the replay seam: %v", err)
	}
	if iss.Key != "ABC-1" {
		t.Fatalf("key = %q, want the recorded issue", iss.Key)
	}
}

// replayClient is a client replaying the recordings in dir. It needs
// no server and reads no credential, because transport.Do answers from the recorded
// directory before it reaches either.
//
// It lives here rather than beside its caller because this is the file about
// the replay seam, and it was already here before phase 1 removed the Source
// interface around it.
func replayClient(t *testing.T, dir string) *transport.Client {
	t.Helper()
	c, err := transport.New(
		config.Target{Name: "bitbucket", Host: "example.invalid", CredentialKey: "svc", Kind: "bitbucket"},
		secret.Credentials(secret.Fake{"svc": "tok"}), transport.Options{Replay: dir},
	)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

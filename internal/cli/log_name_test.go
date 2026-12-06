package cli

import (
	"bytes"
	"strings"
	"testing"
)

// `log` was called `notif` before the first release, and the old name was kept
// as a cobra alias. It is not a name any more: `antler notif` is an unknown
// command, and the root help lists `log` alone. The retired flat names
// (`notif-watch` and the rest) are a different mechanism -- hidden twins that
// print the grouped form -- and keep working.
func TestNotifIsNotAName(t *testing.T) {
	for _, argv := range [][]string{
		{"notif", "--help"},
		{"notif", "watch", "--help"},
	} {
		var out, errOut bytes.Buffer
		if code := Execute(argv, &out, &errOut); code == 0 {
			t.Errorf("%v exited 0:\n%s", argv, out.String())
		}
	}
	for _, argv := range [][]string{
		{"log", "--help"},
		{"log", "watch", "--help"},
		{"log", "unwatch", "--help"},
		{"log", "ping", "--help"},
		{"log", "unping", "--help"},
		{"notif-watch", "--help"},
		{"notif-ping", "--help"},
	} {
		var out, errOut bytes.Buffer
		if code := Execute(argv, &out, &errOut); code != 0 {
			t.Errorf("%v exited %d: %s", argv, code, errOut.String())
		}
	}
	var out, errOut bytes.Buffer
	Execute([]string{"--help"}, &out, &errOut)
	if got := out.String() + errOut.String(); strings.Contains(got, "(notif)") {
		t.Errorf("the root help still advertises notif:\n%s", got)
	}
}

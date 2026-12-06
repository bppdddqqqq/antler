package cli

import (
	"os"
	"regexp"
	"testing"
)

// go get rewrites the `go` directive to whatever toolchain ran it, which
// quietly raises the floor for everyone else -- verified while planning, when
// a probe module came back as go 1.27.1 unasked. The floor is a decision, so
// it is pinned here rather than left to whoever last ran go get.
//
// 1.27.0 was chosen on 2026-09-24, up from bubbletea's own declared minimum
// of 1.24.0. CI installs the toolchain this directive names, and at 1.24 its
// gofmt aligned map literals differently from the 1.27 the tree is developed
// on, so a file clean locally failed CI's gofmt step. One toolchain for both
// is what the raise buys. Raising this constant is a deliberate act: it drops
// support for every toolchain below it.
func TestGoDirectiveIsPinnedToTheDecidedFloor(t *testing.T) {
	const want = "1.27.0"
	body, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^go (\S+)$`).FindSubmatch(body)
	if m == nil {
		t.Fatal("no go directive in go.mod")
	}
	if got := string(m[1]); got != want {
		t.Fatalf("go.mod says go %s, want go %s -- a go get probably rewrote it; set it back", got, want)
	}
}

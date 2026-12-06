package ci

import (
	"fmt"
	"testing"
)

func TestParseRefSplitsTheBuildNumber(t *testing.T) {
	p, n, err := ParseRef("a/b#7")
	if err != nil || fmt.Sprint(p) != "[a b]" || n != 7 {
		t.Errorf("got %v %d %v", p, n, err)
	}
	if _, n, err := ParseRef("a/b"); err != nil || n != 0 {
		t.Errorf("no number: %d %v", n, err)
	}
	if _, _, err := ParseRef("a/b#x"); err == nil {
		t.Error("a/b#x must be an error")
	}
	p, _, _ = ParseRef("team-folder/repo-one/feature/KEY-123-x#7")
	if len(p) != 4 {
		t.Errorf("segments stay raw: %v", p)
	}
}

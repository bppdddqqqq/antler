package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readRepoFile(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Four sites spelled the state key with fmt.Sprintf, which is four spellings of
// one fact and is how one of them gets missed. They go through internal/ref
// now, so a key minted by a list and a key minted by a read are the same key by
// construction rather than by review.
//
// The files are named here rather than grepped for, so deleting one fails this
// test instead of silently shrinking the check.
func TestEveryStateKeyIsMintedThroughTheGrammar(t *testing.T) {
	for _, site := range []string{
		"internal/cli/notif.go",
		"internal/cli/notif_state.go",
		"internal/cli/bitbucket.go",
		"internal/cli/bitbucket_pr.go",
		// jira_lists.go and issue.go joined the list once task B1 routed
		// their marks through issueRefKey too -- both used to spell a state
		// key "jira:"+KEY by hand, which is the same defect this test
		// already caught in the other four files.
		"internal/cli/jira_lists.go",
		"internal/cli/issue.go",
	} {
		body := readRepoFile(t, site)
		for _, spelled := range []string{`"pr:%s`, `"jira:`, `"pr:"`} {
			if strings.Contains(body, spelled) {
				t.Errorf("%s still spells a state key as %s", site, spelled)
			}
		}
	}
}

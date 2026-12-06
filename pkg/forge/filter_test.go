package forge

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// PRFilter carries no author LOGIN, only AuthorMine.
//
// Author was a login a caller had to resolve first, and its only two callers --
// `pr list --mine` and the tui's prFilter -- both set it to "me". With them on
// AuthorMine, nothing set it, and a field nothing sets is a mapping every
// adapter carries and no command reaches: GitLab's author_username was never
// sent by anything, and GitHub's was a client-side filter over a bounded fetch.
// Re-adding a login field means measuring what each adapter sends for it, which
// is the work this test makes somebody notice they are taking on.
func TestPRFilterNamesNoAuthorLogin(t *testing.T) {
	if f, ok := reflect.TypeOf(PRFilter{}).FieldByName("Author"); ok {
		t.Fatalf("forge.PRFilter has a field %s %s; an author login needs each adapter's parameter measured "+
			"before it is trusted -- see the pr-author-mine design, D6", f.Name, f.Type)
	}
}

// The author refusal names the host, the question it cannot answer and why --
// three things, because a listing spans several repositories and can span
// sources, and a refusal missing any one of them is not actionable.
//
// It must also stay a DIFFERENT type from the reviewer refusal. A caller that
// asks errors.As for one must not be handed the other: "who wrote it" and "who
// is reviewing it" are separate questions a host can answer separately.
func TestAnAuthorRefusalNamesTheHostTheQuestionAndTheReason(t *testing.T) {
	var err error = fmt.Errorf("wrapped: %w",
		&AuthorFilterUnsupportedError{Host: "SomeHost", Why: "it has no such parameter"})

	var refusal *AuthorFilterUnsupportedError
	if !errors.As(err, &refusal) {
		t.Fatalf("errors.As did not find an *AuthorFilterUnsupportedError in %v", err)
	}
	for _, want := range []string{"SomeHost", "by author", "it has no such parameter"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("message %q does not say %q", err.Error(), want)
		}
	}
	var reviewer *ReviewerFilterUnsupportedError
	if errors.As(err, &reviewer) {
		t.Error("an author refusal was found as a reviewer refusal; the two questions must stay distinguishable")
	}
}

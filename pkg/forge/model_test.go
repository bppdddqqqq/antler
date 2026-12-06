package forge

import (
	"encoding/json"
	"strings"
	"testing"
)

// Ref gained a Commit string, and Branch embeds Ref while declaring a Commit
// of its own -- so the outer field shadows the promoted one in the selector
// AND in the JSON. That is the reading wanted: a branch listing's `commit` is
// the object carrying the author and the date, not a bare sha. It is pinned
// here because nothing else would notice it changing: renaming Branch.Commit
// would silently demote every branch listing's `commit` key to a string, with
// no compile error and no other test reading the key by name.
func TestABranchsCommitKeyIsStillTheObject(t *testing.T) {
	raw, err := json.Marshal(Branch{
		Ref:    Ref{Display: "master", Commit: "the promoted string"},
		Commit: &Commit{ID: "abc123"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "the promoted string") {
		t.Fatalf("Ref.Commit reached a branch listing: %s", raw)
	}
	var got struct {
		Commit *Commit `json:"commit"`
	}
	if err := json.Unmarshal(raw, &got); err != nil || got.Commit == nil || got.Commit.ID != "abc123" {
		t.Fatalf("commit is no longer the object: %s (%v)", raw, err)
	}
}

// The three absences this model spells as nil, checked at the JSON boundary
// rather than at the struct: `omitempty` is what turns a nil into a missing
// key, and a tag typo would leave the field reading as null -- which is a
// value, and a consumer testing `"line" in anchor` would be told there is one.
func TestAnAbsenceIsAMissingKeyAndNeverNull(t *testing.T) {
	for _, tc := range []struct {
		name string
		v    any
		gone []string
	}{
		{"an anchor with no line", Anchor{File: "a.go"}, []string{"line", "lineTo", "lineType"}},
		{"an open comment", Comment{ID: 1}, []string{"resolver", "resolvedAt"}},
		{"a pull request the server counted nothing for", PullRequest{ID: 1}, []string{"openTasks", "mergeOutcome"}},
		{"a ref with no head sha", Ref{Display: "master"}, []string{"commit"}},
		{"a reviewer who has not looked", Reviewer{}, []string{"lastReviewedCommit"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(tc.v)
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			for _, k := range tc.gone {
				if _, present := got[k]; present {
					t.Errorf("%q is present (%v) where the server said nothing: %s", k, got[k], raw)
				}
			}
		})
	}
}

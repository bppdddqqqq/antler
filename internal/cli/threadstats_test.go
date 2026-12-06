package cli

import (
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// threadStats' rules, pinned as a table before its decoding moves behind the
// code adapter.
//
// A golden cannot do this job. The recorded corpus holds 91 activities and
// exactly ONE with action == "COMMENTED" -- the synthesiser that scrubbed those
// recordings replaced the discriminator with random words, so the chase-note
// path has never been reachable through replay. That corpus is frozen and its
// generator is deleted, so the gap is permanent and this table is what closes
// it.
//
// Every case is one of the judgements the function makes, and each survives the
// port to []forge.Comment unchanged -- the rules are the valuable part; reading
// a server's own shape is not.
func thread(author string, resolved bool, severity string, replyAuthors ...string) forge.Comment {
	replies := make([]forge.Comment, 0, len(replyAuthors))
	for _, r := range replyAuthors {
		replies = append(replies, forge.Comment{Author: forge.User{Name: r}})
	}
	return forge.Comment{
		Author:   forge.User{Name: author},
		Resolved: resolved,
		Severity: severity,
		Replies:  replies,
	}
}

func TestThreadStatsCountsWhoIsOnTheHook(t *testing.T) {
	const me = "me.login"
	for _, tc := range []struct {
		name                   string
		acts                   []forge.Comment
		mine, blockers, theirs int
	}{
		{"a thread of theirs is theirs",
			[]forge.Comment{thread("them", false, "NORMAL")}, 0, 0, 1},

		{"an unanswered thread of mine is mine",
			[]forge.Comment{thread(me, false, "NORMAL")}, 1, 0, 0},

		// Answered is not the same as correct, but a report cannot judge that
		// -- and a chase line must not claim a silence that is not there.
		{"anybody else speaking answers my thread",
			[]forge.Comment{thread(me, false, "NORMAL", "them")}, 0, 0, 0},

		{"my own reply does not answer my own thread",
			[]forge.Comment{thread(me, false, "NORMAL", me)}, 1, 0, 0},

		// Resolution is a disjunction: Bitbucket splits it across two fields
		// and they disagree in the wild, so both are read.
		{"the adapter having resolved it ends it",
			[]forge.Comment{thread(me, true, "NORMAL")}, 0, 0, 0},
		{"an unresolved thread of mine still counts",
			[]forge.Comment{thread(me, false, "NORMAL")}, 1, 0, 0},

		{"a blocker of mine counts twice over",
			[]forge.Comment{thread(me, false, "BLOCKER")}, 1, 1, 0},

		{"a blocker that was answered counts for nothing",
			[]forge.Comment{thread(me, false, "BLOCKER", "them")}, 0, 0, 0},

		{"a nested reply by somebody else answers it too",
			[]forge.Comment{func() forge.Comment {
				c := thread(me, false, "NORMAL", me)
				c.Replies[0].Replies = []forge.Comment{{Author: forge.User{Name: "them"}}}
				return c
			}()}, 0, 0, 0},

		{"several threads add up",
			[]forge.Comment{
				thread(me, false, "BLOCKER"),
				thread(me, false, "NORMAL"),
				thread("them", false, "NORMAL"),
				thread("them", false, "NORMAL"),
			}, 2, 1, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mine, blockers, theirs := threadStats(tc.acts, me)
			if mine != tc.mine || blockers != tc.blockers || theirs != tc.theirs {
				t.Errorf("got mine=%d blockers=%d theirs=%d, want %d/%d/%d",
					mine, blockers, theirs, tc.mine, tc.blockers, tc.theirs)
			}
		})
	}
}

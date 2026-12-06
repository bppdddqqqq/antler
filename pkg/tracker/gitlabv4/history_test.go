package gitlabv4

import (
	"context"
	"strings"
	"testing"
)

// The notes endpoint is the activity stream: the conversation and the
// bookkeeping together. History is the bookkeeping half, carried as the
// sentence GitLab wrote, which is exactly the half Comments drops.
const mixedNotes = `[
 {"id":1,"body":"assigned to @b","system":true,"author":{"username":"a","name":"A"},"created_at":"2026-10-01T10:00:00.000Z"},
 {"id":2,"body":"a human reply","system":false,"author":{"username":"b","name":"B"},"created_at":"2026-10-01T10:01:00.000Z"},
 {"id":3,"body":"changed title from **x** to **y**","system":true,"author":{"username":"b","name":"B"},"created_at":"2026-10-01T10:02:00.000Z"}
]`

func TestHistoryIsTheSystemNotesAsGitLabWroteThem(t *testing.T) {
	a, asked := body(t, []string{otherProject}, mixedNotes)
	changes, total, err := a.History(context.Background(), "#42")
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "/issues/42/notes?") || !strings.Contains((*asked)[0], "sort=asc") {
		t.Fatalf("asked %v; want the notes, oldest first", *asked)
	}
	if len(changes) != 2 || total != 2 {
		t.Fatalf("got %d (total %d); want the two system notes and not the reply", len(changes), total)
	}
	if changes[0].Text != "assigned to @b" || changes[1].Text != "changed title from **x** to **y**" {
		t.Fatalf("texts = %q, %q", changes[0].Text, changes[1].Text)
	}
	if len(changes[0].Items) != 0 {
		t.Fatalf("items = %+v; GitLab's prose is not parsed into fields", changes[0].Items)
	}
}

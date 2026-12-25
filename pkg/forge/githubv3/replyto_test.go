package githubv3

import "testing"

func TestAReplySaysWhatItAnswers(t *testing.T) {
	a := &Adapter{}
	if c := a.toComment(wireComment{ID: 2, InReplyTo: 1}); c.ReplyTo != 1 {
		t.Errorf("%+v", c)
	}
}

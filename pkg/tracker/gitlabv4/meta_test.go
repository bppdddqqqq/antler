package gitlabv4

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestMeNamesTheAccountOrFails(t *testing.T) {
	a, asked := body(t, nil, `{"id":7,"username":"a.user","name":"A User","public_email":"a@example.invalid"}`)
	u, err := a.Me(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if (*asked)[0] != "/api/v4/user" {
		t.Errorf("asked %q", (*asked)[0])
	}
	if u.ID != "a.user" || u.DisplayName != "A User" {
		t.Errorf("got %+v", u)
	}

	// whoami treats a response that identifies nobody as a failure: printing
	// OK beside a blank is how a dead VPN once read as a working setup.
	b, _ := body(t, nil, `{"id":7}`)
	if _, err := b.Me(context.Background()); err == nil {
		t.Error("an account with neither a name nor a username must fail, not return blank")
	}
}

// Me is memoised: one process is one run, and asking twice is a request
// bought for an answer already held.
func TestMeIsAskedOnce(t *testing.T) {
	a, asked := body(t, nil, `{"username":"a.user","name":"A User"}`)
	for i := 0; i < 3; i++ {
		if _, err := a.Me(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if len(*asked) != 1 {
		t.Errorf("asked %d times, want 1", len(*asked))
	}
}

// Spec D6. Empty is the answer, not an error: absent has to stay
// distinguishable from empty, and "no field resolves" is already what absent
// means on a tracker that does have custom fields.
func TestFieldMapIsEmptyWithoutAskingAndWithoutFailing(t *testing.T) {
	a, asked := body(t, nil, `{}`)
	m, err := a.FieldMap(context.Background())
	if err != nil {
		t.Fatalf("an empty field map is not an error: %v", err)
	}
	if len(m) != 0 {
		t.Errorf("got %v, want empty", m)
	}
	if len(*asked) != 0 {
		t.Errorf("made %d request(s) for an answer that needs none", len(*asked))
	}
}

// Spec D3. GitLab has no workflow, so the only move is the opposite of the
// current state -- modelled here rather than discovered as a 400 about
// state_event.
func TestTransitionsAreCloseAndReopenAndNothingElse(t *testing.T) {
	for _, c := range []struct{ state, want, to string }{
		{"opened", "Close", "closed"},
		{"closed", "Reopen", "opened"},
	} {
		t.Run(c.state, func(t *testing.T) {
			a, _ := body(t, []string{oneProject},
				strings.Replace(oneIssue, `"state": "opened"`, `"state": "`+c.state+`"`, 1))
			ts, err := a.Transitions(context.Background(), "acme/widgets#42")
			if err != nil {
				t.Fatal(err)
			}
			if len(ts) != 1 {
				t.Fatalf("got %d transitions, want exactly the one move that exists: %+v", len(ts), ts)
			}
			if ts[0].Name != c.want || ts[0].ToName != c.to {
				t.Errorf("got %+v, want %s -> %s", ts[0], c.want, c.to)
			}
			if len(ts[0].Requires()) != 0 {
				t.Errorf("a close has no screen, so it requires nothing: %v", ts[0].Requires())
			}
		})
	}
}

// LinkTypes is empty for a different reason than FieldMap's, and the
// difference is the point: a link exists on GitLab, a link TYPE does not.
func TestLinkTypesIsEmptyAndTheCapabilityIsAbsent(t *testing.T) {
	a, _ := body(t, nil, `{}`)
	ts, err := a.LinkTypes(context.Background())
	if err != nil {
		t.Fatalf("not an error, just empty: %v", err)
	}
	if len(ts) != 0 {
		t.Errorf("got %+v, want none", ts)
	}
}

// Spec D6. The create screen is what GitLab actually requires, and it does
// not invent an issue-type taxonomy: issue_type is a fixed enum.
func TestCreateMetaIsWhatGitLabRequiresAndNoTaxonomy(t *testing.T) {
	a, asked := body(t, nil, `{}`)
	fields, err := a.CreateMeta(context.Background(), oneProject, "issue")
	if err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 0 {
		t.Errorf("made %d request(s); GitLab has no create-screen endpoint", len(*asked))
	}
	required := map[string]bool{}
	var issueType []string
	for _, f := range fields {
		if f.Required {
			required[f.ID] = true
		}
		if f.ID == "issue_type" {
			for _, v := range f.AllowedValues {
				issueType = append(issueType, v.Label)
			}
		}
	}
	if len(required) != 1 || !required["title"] {
		t.Errorf("required fields are %v, want title alone", required)
	}
	if got := strings.Join(issueType, ","); got != "issue,incident,test_case,task" {
		t.Errorf("issue_type allows %q, want GitLab's own four", got)
	}
}

func TestTransitionsTranslateA403TheSameWay(t *testing.T) {
	a, _ := serve(t, []string{oneProject}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	_, err := a.Transitions(context.Background(), "acme/widgets#42")
	if err == nil || !strings.Contains(err.Error(), "disabled") {
		t.Errorf("got %v, want the disabled-feature refusal", err)
	}
}

package githubv3

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/forge"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// mergeHarness answers the repository read with repo and records the writes.
func mergeHarness(t *testing.T, repo string) (*Adapter, *recorder) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/repos/o/r" {
			t.Errorf("unexpected read of %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(repo))
	}))
	t.Cleanup(srv.Close)
	c, err := transport.New(config.Target{Name: "gh", Kind: "github", Host: strings.TrimPrefix(srv.URL, "http://"), CredentialKey: "k"},
		secret.Credentials(secret.Fake{"k": "tok"}), transport.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c.SetSchemeForTest("http", srv.Client())
	r := &recorder{}
	return NewWriter(c, "github.com", "gh", r), r
}

var oR = forge.ParseRepoRef("o/r")

// A squash-only repository answers 405 to a merge that names no method, so the
// default is the first method the repository's own settings allow, in the
// order merge, squash, rebase.
func TestTheDefaultMergeMethodIsTheFirstTheRepositoryAllows(t *testing.T) {
	for _, c := range []struct{ repo, want string }{
		{`{"allow_merge_commit":true,"allow_squash_merge":true,"allow_rebase_merge":true}`, "merge"},
		{`{"allow_merge_commit":false,"allow_squash_merge":true,"allow_rebase_merge":true}`, "squash"},
		{`{"allow_merge_commit":false,"allow_squash_merge":false,"allow_rebase_merge":true}`, "rebase"},
	} {
		a, r := mergeHarness(t, c.repo)
		if err := a.Merge(context.Background(), oR, "7", ""); err != nil {
			t.Fatal(err)
		}
		if len(r.calls) != 1 || r.calls[0].Method != "PUT" || r.calls[0].Path != "/repos/o/r/pulls/7/merge" ||
			r.calls[0].Body["merge_method"] != c.want {
			t.Errorf("%s: sent %+v, want merge_method %s", c.repo, r.calls, c.want)
		}
	}
}

func TestAChosenMergeMethodIsReportedAsDefaultedOrNot(t *testing.T) {
	a, _ := mergeHarness(t, `{"allow_merge_commit":false,"allow_squash_merge":true,"allow_rebase_merge":true}`)
	m, defaulted, err := a.ChooseMergeMethod(context.Background(), oR, "")
	if err != nil || m != "squash" || !defaulted {
		t.Fatalf("default = %q, %v, %v", m, defaulted, err)
	}
	m, defaulted, err = a.ChooseMergeMethod(context.Background(), oR, "rebase")
	if err != nil || m != "rebase" || defaulted {
		t.Fatalf("explicit = %q, %v, %v", m, defaulted, err)
	}
}

// A method the repository switched off is refused by name before anything is
// sent, with the ones it does allow, rather than becoming GitHub's bare 405.
func TestAMethodTheRepositoryForbidsIsRefusedByName(t *testing.T) {
	a, r := mergeHarness(t, `{"allow_merge_commit":false,"allow_squash_merge":true,"allow_rebase_merge":false}`)
	_, _, err := a.ChooseMergeMethod(context.Background(), oR, "rebase")
	if err == nil || !strings.Contains(err.Error(), "rebase") || !strings.Contains(err.Error(), "squash") {
		t.Fatalf("err = %v, want one naming rebase and the allowed squash", err)
	}
	if len(r.calls) != 0 {
		t.Fatalf("sent %+v", r.calls)
	}
}

func TestAnExplicitMethodIsSentAsMergeMethod(t *testing.T) {
	a, r := mergeHarness(t, `{"allow_merge_commit":true,"allow_squash_merge":true,"allow_rebase_merge":true}`)
	if err := a.MergeWith(context.Background(), oR, "7", "title", "squash"); err != nil {
		t.Fatal(err)
	}
	b := r.calls[0].Body
	if b["merge_method"] != "squash" || b["commit_title"] != "title" {
		t.Fatalf("body = %v", b)
	}
}

func TestAnUnknownMethodNamesItselfAndTheThreeThereAre(t *testing.T) {
	a, _ := mergeHarness(t, `{}`)
	_, _, err := a.ChooseMergeMethod(context.Background(), oR, "fast-forward")
	if err == nil || !strings.Contains(err.Error(), "fast-forward") || !strings.Contains(err.Error(), "merge, squash or rebase") {
		t.Fatalf("err = %v", err)
	}
}

// The settings are absent from a response to a token without push access.
// Absent is not false: nothing is ruled out and nothing is invented, so the
// merge goes the way it did before the flag existed.
func TestSettingsTheServerOmittedLeaveTheMethodToTheServer(t *testing.T) {
	a, r := mergeHarness(t, `{"name":"r"}`)
	m, defaulted, err := a.ChooseMergeMethod(context.Background(), oR, "")
	if err != nil || m != "" || !defaulted {
		t.Fatalf("chose %q, %v, %v", m, defaulted, err)
	}
	if err := a.Merge(context.Background(), oR, "7", ""); err != nil {
		t.Fatal(err)
	}
	if _, has := r.calls[0].Body["merge_method"]; has {
		t.Fatalf("merge_method sent without a setting to base it on: %v", r.calls[0].Body)
	}
	// An explicit choice is still sent: the server is the judge of it.
	if err := a.MergeWith(context.Background(), oR, "7", "", "squash"); err != nil {
		t.Fatal(err)
	}
	if r.calls[1].Body["merge_method"] != "squash" {
		t.Fatalf("body = %v", r.calls[1].Body)
	}
}

func TestARepositoryThatAllowsNoMethodSaysSo(t *testing.T) {
	a, _ := mergeHarness(t, `{"allow_merge_commit":false,"allow_squash_merge":false,"allow_rebase_merge":false}`)
	_, _, err := a.ChooseMergeMethod(context.Background(), oR, "")
	if err == nil || !strings.Contains(err.Error(), "allows no merge method") {
		t.Fatalf("err = %v", err)
	}
}

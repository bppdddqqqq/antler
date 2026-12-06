package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/forge"
)

// ---------- the three-way contract for `branches` ----------

// oneBranchServerPayload is Bitbucket's own ?details=true shape for one
// branch -- the metadata blob keyed by fully-qualified plugin name is what
// the text view's "ahead N, behind M" and "PR #.. state" marks and its commit
// line come from, and now also what the adapter's Branches decodes into
// forge.Branch's Commit/AheadBehind/OutgoingPR fields for the SAME fetch that
// backs --json. branchesServer answers this for every request regardless of
// query, since text/--json (through the adapter) and --json-raw (around it)
// land on the same URL path with different query strings, not different
// paths.
const oneBranchServerPayload = `{"values": [
  {
    "displayId": "master", "id": "refs/heads/master", "isDefault": true,
    "metadata": {
      "com.example.bitbucket.server.branch:latest-commit-metadata": {
        "id": "abc1234deffullsha", "displayId": "abc1234def", "authorTimestamp": 1757000000000,
        "author": {"displayName": "A Dev", "name": "a.dev"}
      },
      "com.example.bitbucket.server.branch:ahead-behind-metadata": {"ahead": 2, "behind": 1},
      "com.example.bitbucket.server.branch:outgoing-pull-request-metadata": {
        "pullRequest": {"id": 7, "state": "OPEN"}
      }
    }
  }
]}`

func branchesServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(oneBranchServerPayload))
}

func branchesHarness(t *testing.T, args ...string) string {
	t.Helper()
	h := newModelHarness(t, branchesServer)
	return h.run(t, branchesRegistration(), "branches", args...)
}

func TestBranchesJSONEmitsTheModelAndJSONRawEmitsTheServerPayload(t *testing.T) {
	t.Run("--json gives the full model, keyed per repo", func(t *testing.T) {
		out := branchesHarness(t, "--json")
		var d map[string][]map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		one, ok := d["repo-one"]
		if !ok {
			t.Fatalf("model JSON should keep the per-repo map shape; got keys %v", repoKeys(d))
		}
		if len(one) != 1 {
			t.Fatalf("repo-one = %d branches, want 1: %s", len(one), out)
		}
		b := one[0]
		for _, k := range []string{"display", "id", "default", "aheadBehind", "commit", "outgoingPR"} {
			if _, ok := b[k]; !ok {
				t.Errorf("model JSON is missing %q; got keys %v", k, keysOf(b))
			}
		}
		if b["display"] != "master" || b["default"] != true {
			t.Errorf("display/default = %v/%v, want master/true", b["display"], b["default"])
		}
		ab, _ := b["aheadBehind"].(map[string]any)
		if ab["ahead"] != float64(2) || ab["behind"] != float64(1) {
			t.Errorf("aheadBehind = %v, want {2 1}", ab)
		}
		commit, _ := b["commit"].(map[string]any)
		if commit["display"] != "abc1234def" {
			t.Errorf("commit.display = %v, want abc1234def", commit["display"])
		}
		author, _ := commit["author"].(map[string]any)
		if author["displayName"] != "A Dev" {
			t.Errorf("commit.author.displayName = %v, want A Dev", author["displayName"])
		}
		outgoing, _ := b["outgoingPR"].(map[string]any)
		if outgoing["id"] != float64(7) || outgoing["state"] != "open" {
			t.Errorf("outgoingPR = %v, want {7 open}", outgoing)
		}
		if _, ok := b["metadata"]; ok {
			t.Error("model JSON should not carry Bitbucket's raw metadata blob")
		}
	})

	t.Run("--json-raw gives the server's keys, grouped per repo", func(t *testing.T) {
		out := branchesHarness(t, "--json-raw")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		repo, ok := d["repo-one"].([]any)
		if !ok {
			t.Fatalf("raw JSON should still be the old per-repo map; got keys %v", keysOf(d))
		}
		first, _ := repo[0].(map[string]any)
		if _, ok := first["metadata"]; !ok {
			t.Error("raw JSON should carry Bitbucket's own metadata blob")
		}
	})

	t.Run("plain text still renders the marks and the commit line", func(t *testing.T) {
		out := branchesHarness(t)
		if !strings.Contains(out, "master") {
			t.Errorf("text output lost the branch name:\n%s", out)
		}
		if !strings.Contains(out, "default") {
			t.Errorf("text output lost the default mark:\n%s", out)
		}
		if !strings.Contains(out, "ahead 2, behind 1") {
			t.Errorf("text output lost the ahead/behind mark:\n%s", out)
		}
		if !strings.Contains(out, "PR #7 OPEN") {
			t.Errorf("text output lost the outgoing PR mark:\n%s", out)
		}
		if !strings.Contains(out, "abc1234de") {
			t.Errorf("text output lost the commit line:\n%s", out)
		}
	})
}

// A branch the server sends with none of the ?details=true metadata (no
// AheadBehind, no Commit, no OutgoingPR) must decode all three as omitted
// from --json (they carry omitempty) and print no tag and no commit line in
// text -- not a tag of empty marks, and not a blank commit line.
func branchesNoMetadataServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"values": [{"displayId": "feature/x", "id": "refs/heads/feature/x", "isDefault": false}]}`))
}

func TestBranchesWithNoDetailsOmitsTheOptionalFieldsAndPrintsNoTagOrCommitLine(t *testing.T) {
	h := newModelHarness(t, branchesNoMetadataServer)

	t.Run("--json omits aheadBehind, commit and outgoingPR", func(t *testing.T) {
		out := h.run(t, branchesRegistration(), "branches", "--json")
		var d map[string][]map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		b := d["repo-one"][0]
		for _, k := range []string{"aheadBehind", "commit", "outgoingPR"} {
			if _, ok := b[k]; ok {
				t.Errorf("model JSON carries %q despite no details from the server; got %v", k, b[k])
			}
		}
	})

	t.Run("text prints the branch with no tag and no commit line", func(t *testing.T) {
		out := h.run(t, branchesRegistration(), "branches")
		if !strings.Contains(out, "feature/x\n") {
			t.Errorf("expected a bare branch line with no tag:\n%s", out)
		}
		if strings.Contains(out, "·") {
			t.Errorf("text output should have no commit line when the server sent no commit:\n%s", out)
		}
	})
}

// TestBranchesByRepoNeverMarshalsANilSliceAsNull pins branchesByRepo's own
// nil-guard directly, independent of whether the adapter happens to always
// return a non-nil (if empty) slice today -- the same property
// TestPRsByRepoNeverMarshalsANilSliceAsNull pins for prsByRepo.
func TestBranchesByRepoNeverMarshalsANilSliceAsNull(t *testing.T) {
	m := branchesByRepo{
		repos:     []string{"has-branches", "nil-slice"},
		collected: map[string][]forge.Branch{"has-branches": {{Ref: forge.Ref{Display: "master"}}}, "nil-slice": nil},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var d map[string]json.RawMessage
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	got, ok := d["nil-slice"]
	if !ok {
		t.Fatalf("\"nil-slice\" should still be a key; got %s", raw)
	}
	if string(got) != "[]" {
		t.Errorf("\"nil-slice\" marshaled as %s, want the literal []", got)
	}
}

// ---------- the three-way contract for `repos` ----------

const twoReposServerPayload = `{"values": [
  {"slug": "repo-one", "id": 1, "name": "Repo One"},
  {"slug": "repo-two", "id": 2, "name": "Repo Two"}
]}`

func reposServer(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(twoReposServerPayload))
}

func reposHarness(t *testing.T, args ...string) string {
	t.Helper()
	h := newModelHarness(t, reposServer)
	return h.run(t, reposRegistration(), "repos", args...)
}

func TestReposJSONEmitsTheModelAndJSONRawEmitsTheServerPayload(t *testing.T) {
	t.Run("--json gives the repo, its name and its slug", func(t *testing.T) {
		out := reposHarness(t, "--json")
		var got []map[string]any
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("model JSON should be a plain array of objects, got %s: %v", out, err)
		}
		if len(got) != 2 {
			t.Fatalf("got %v, want 2 entries", got)
		}
		if got[0]["repo"] != "OTHER/repo-one" || got[0]["name"] != "Repo One" || got[0]["slug"] != "repo-one" {
			t.Errorf("got[0] = %v", got[0])
		}
		if got[1]["repo"] != "OTHER/repo-two" || got[1]["name"] != "Repo Two" || got[1]["slug"] != "repo-two" {
			t.Errorf("got[1] = %v", got[1])
		}
	})

	t.Run("--json-raw gives the server's own dict", func(t *testing.T) {
		out := reposHarness(t, "--json-raw")
		var d map[string]any
		if err := json.Unmarshal([]byte(out), &d); err != nil {
			t.Fatal(err)
		}
		if _, ok := d["values"]; !ok {
			t.Errorf("raw JSON should carry Bitbucket's own \"values\" key; got keys %v", keysOf(d))
		}
	})

	t.Run("plain text still renders the remembered mark", func(t *testing.T) {
		out := reposHarness(t)
		if !strings.Contains(out, "repo-one") || !strings.Contains(out, "repo-two") {
			t.Errorf("text output lost a slug:\n%s", out)
		}
		if !strings.Contains(out, "Repo One") || !strings.Contains(out, "Repo Two") {
			t.Errorf("text output lost a name:\n%s", out)
		}
		if !strings.Contains(out, "* = remembered") {
			t.Errorf("text output lost the remembered legend:\n%s", out)
		}
	})
}

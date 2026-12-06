package cli

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/write"
)

// The rig, ghWriteRig, is in ci_github_rig_test.go, shared with the reads.

func TestCIRebuildOfAGitHubRunDryRunPrintsThePostAndTheNote(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := r.run(ciRebuildRegistration(), "rebuild", "octo-org/repo-one/ci.yml#30433650", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"REBUILD octo-org/repo-one/ci.yml #30433650",
		"re-runs every job of run #30433650 as its next attempt, on the same commit, ref and event payload; " +
			"secrets and variables are read again, and antler sends no parameters",
		"[dry-run] POST https://" + r.host + ghDoneRun + "/rerun\n",
		"[dry-run] body: (none)",
		"[dry-run] nothing was sent.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "with no parameters") {
		t.Errorf("the note replaces the parameter sentence:\n%s", out)
	}
	if w := r.writes(); len(w) != 0 {
		t.Errorf("a dry run sent %+v", w)
	}
}

func TestCIRebuildOfAGitHubRunWithYesPostsOnceAndPrintsTheRunPage(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := r.run(ciRebuildRegistration(), "rebuild", "octo-org/repo-one/ci.yml#30433650", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	w := r.writes()
	if len(w) != 1 || w[0].method != "POST" || w[0].path != ghDoneRun+"/rerun" || w[0].body != "" {
		t.Fatalf("sent %+v", w)
	}
	if !strings.Contains(out, "queue item: https://github.invalid/octo-org/repo-one/actions/runs/30433650") {
		t.Errorf("no run page in:\n%s", out)
	}
}

func TestCIAbortOfARunningGitHubRunPostsTheCancel(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := r.run(ciAbortRegistration(), "abort", "octo-org/repo-one/ci.yml#30433651", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	w := r.writes()
	if len(w) != 1 || w[0].path != ghRunningRun+"/cancel" || w[0].body != "" {
		t.Fatalf("sent %+v", w)
	}
	if !strings.Contains(out, "asked the CI server to stop octo-org/repo-one/ci.yml #30433651") {
		t.Errorf("out:\n%s", out)
	}
}

func TestCIRunOfAGitHubWorkflowListsEveryInputAndPrintsTheDispatch(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	out, err := r.run(ciRunRegistration(), "run", "octo-org/repo-one/ci.yml/main", "--param", "target=dev", "--dry-run")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"RUN octo-org/repo-one/ci.yml/main?",
		"with all 3 parameters the job defines:",
		"      target=dev  (set)\n",
		"      dry_run=true  (default)\n",
		"      level=debug  (default)\n",
		"[dry-run] POST https://" + r.host + ghRepo + "/actions/workflows/ci.yml/dispatches\n",
		`[dry-run] body: {"ref": "refs/heads/main", "inputs": {"dry_run": "true", "level": "debug", "target": "dev"}}`,
		"[dry-run] nothing was sent.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if w := r.writes(); len(w) != 0 {
		t.Errorf("a dry run sent %+v", w)
	}

	out, err = r.run(ciRunRegistration(), "run", "octo-org/repo-one/ci.yml/main", "--param", "target=dev", "--yes")
	if err != nil {
		t.Fatal(err)
	}
	w := r.writes()
	if len(w) != 1 || w[0].path != ghRepo+"/actions/workflows/ci.yml/dispatches" {
		t.Fatalf("sent %+v", w)
	}
	var body struct {
		Ref    string            `json:"ref"`
		Inputs map[string]string `json:"inputs"`
	}
	if err := json.Unmarshal([]byte(w[0].body), &body); err != nil || body.Ref != "refs/heads/main" || len(body.Inputs) != 3 {
		t.Errorf("body %s: %v", w[0].body, err)
	}
	if !strings.Contains(out, "the server named no queue item; antler ci builds octo-org/repo-one/ci.yml/main lists the build once it starts") {
		t.Errorf("out:\n%s", out)
	}
}

func TestCIRunOfAGitHubWorkflowWithoutABranchRefusesBeforeAnyWrite(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	_, err := r.run(ciRunRegistration(), "run", "octo-org/repo-one/ci.yml", "--yes")
	if err == nil || !strings.Contains(err.Error(), "name the branch to run on: octo-org/repo-one/ci.yml/<branch>") {
		t.Errorf("err = %v", err)
	}
	if w := r.writes(); len(w) != 0 {
		t.Errorf("sent %+v", w)
	}
}

// Rail 9: without a terminal and without --yes, no GitHub write is sent.
func TestEveryGitHubCIWriteRefusesWithoutATerminal(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, false)
	for _, c := range []struct {
		reg  registration
		args []string
	}{
		{ciRebuildRegistration(), []string{"rebuild", "octo-org/repo-one/ci.yml#30433650"}},
		{ciAbortRegistration(), []string{"abort", "octo-org/repo-one/ci.yml#30433651"}},
		{ciRunRegistration(), []string{"run", "octo-org/repo-one/ci.yml/main"}},
	} {
		if _, err := r.run(c.reg, c.args...); !errors.Is(err, write.ErrNoConfirmation) {
			t.Errorf("%s: err = %v", c.args[0], err)
		}
	}
	if w := r.writes(); len(w) != 0 {
		t.Errorf("sent %+v", w)
	}
}

// Spec D1, end to end: github.repos from the clone's own project file never
// expands a write's short path, and nothing is asked; the full path works.
func TestARepositoryChosenGitHubRepoNeverSteersAWrite(t *testing.T) {
	r := newGHWriteRig(t, ghCentral, true)
	_, err := r.run(ciRebuildRegistration(), "rebuild", "ci.yml#30433650", "--dry-run")
	want := "a write takes the full path owner/repo/workflow[/branch] here: github.repos comes from this repository's own configuration, which may not choose where a write goes"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant %s", err, want)
	}
	r.mu.Lock()
	asked := len(r.reqs)
	r.mu.Unlock()
	if asked != 0 {
		t.Errorf("a refused short path asked %+v", r.reqs)
	}
	out, err := r.run(ciRebuildRegistration(), "rebuild", "octo-org/repo-one/ci.yml#30433650", "--dry-run")
	if err != nil || !strings.Contains(out, "[dry-run] POST https://"+r.host+ghDoneRun+"/rerun\n") {
		t.Errorf("full path: %v\n%s", err, out)
	}
	if w := r.writes(); len(w) != 0 {
		t.Errorf("sent %+v", w)
	}
}

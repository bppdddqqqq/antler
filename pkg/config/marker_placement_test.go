package config

import (
	"path/filepath"
	"strings"
	"testing"
)

// Final review, finding 1: a marker git tracks came with the clone, so it is
// judged like .antler/project.json -- it may not move a directory the person
// placed (by roots, or by their own untracked pin) to another project or
// organisation. The same selection made by .antler/project.json was already
// refused; a committed .antler.json was the way round it.
func TestACommittedMarkerMayNotMoveADirectoryThePersonPlaced(t *testing.T) {
	needGit(t)
	for _, tc := range []struct{ sel, to string }{
		{"org:client", "organisation client"},
		{"c", `project "c" (organisation client)`},
		{"y", `project "y" (organisation house)`},
	} {
		t.Run(tc.sel, func(t *testing.T) {
			clone := t.TempDir()
			gitInit(t, clone)
			commitMarker(t, clone, clone, `{"for": "`+tc.sel+`"}`)
			marker := filepath.Join(clone, MarkerName)
			cat := repoCatalog(t, rootedBody("x", "house", clone), repoProjectBody("c", "client", ""), repoProjectBody("y", "house", ""))
			want := marker + ` is refused: this directory is under project "x" (organisation house) by ` + centralOrigin("x") +
				`; a repository file may not move it to ` + tc.to
			if r, err := cat.Resolve(repoIn(mkdir(t, clone, "src"))); err == nil || err.Error() != want {
				t.Fatalf("got %+v, %v\nwant %s", r, err, want)
			}
		})
	}
}

// The person's own pin above the clone places it just as roots do.
func TestACommittedMarkerMayNotMoveADirectoryThePersonPinned(t *testing.T) {
	needGit(t)
	base := t.TempDir()
	pin := filepath.Join(base, MarkerName)
	writeFile(t, pin, `{"for": "org:house"}`)
	clone := mkdir(t, base, "clone")
	gitInit(t, clone)
	commitMarker(t, clone, clone, `{"for": "org:client"}`)
	_, err := repoCatalog(t).Resolve(repoIn(clone))
	if err == nil || !strings.Contains(err.Error(), "is refused: this directory is under organisation house by "+pin) {
		t.Fatalf("err = %v", err)
	}
}

// What is not a move still resolves: a committed marker agreeing with the
// placement, a committed marker in a clone nobody placed, and the person's
// own untracked pin, which is how a placement is overridden on purpose.
func TestAMarkerThatMovesNothingStillResolves(t *testing.T) {
	needGit(t)
	for _, tc := range []struct {
		name, sel, wantOrg string
		commit, place      bool
	}{
		{"committed, agreeing project", "x", "house", true, true},
		{"committed, agreeing organisation", "org:house", "house", true, true},
		{"committed, unplaced", "org:client", "client", true, false},
		{"the person's own, disagreeing", "org:client", "client", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clone := t.TempDir()
			gitInit(t, clone)
			if tc.commit {
				commitMarker(t, clone, clone, `{"for": "`+tc.sel+`"}`)
			} else {
				writeFile(t, filepath.Join(clone, MarkerName), `{"for": "`+tc.sel+`"}`)
			}
			var central []string
			if tc.place {
				central = append(central, rootedBody("x", "house", clone))
			}
			r, err := repoCatalog(t, central...).Resolve(repoIn(clone))
			if err != nil || r.Org != tc.wantOrg {
				t.Fatalf("got %+v, %v", r, err)
			}
		})
	}
}

// A marker git cannot judge may not vouch for a move either: refused, saying
// why, rather than taken as the person's own.
func TestAMarkerGitCannotJudgeMayNotMoveAPlacedDirectory(t *testing.T) {
	needGit(t)
	clone := t.TempDir()
	mkdir(t, clone, ".git") // not a repository git will open
	writeFile(t, filepath.Join(clone, MarkerName), `{"for": "org:client"}`)
	_, err := repoCatalog(t, rootedBody("x", "house", clone)).Resolve(repoIn(clone))
	if err == nil || !strings.Contains(err.Error(), "a repository file may not move it to organisation client (git cannot say whether") {
		t.Fatalf("err = %v", err)
	}
}

// Final review, finding 6: a cloned file whose name is also an installed
// organisation's makes a bare --for <org> name the file's project there. The
// refusal or the ambiguity it causes says how to reach the organisation.
func TestAClonedFileNamedLikeAnOrganisationPointsAtOrgColon(t *testing.T) {
	packEnv(t)
	// Usable (house is tracked): both readings exist, and the error says so.
	clone := t.TempDir()
	putRepoProject(t, clone, repoProjectBody("house", "house", ""))
	in := repoIn(clone)
	in.For = "house"
	if _, err := repoCatalog(t).Resolve(in); err == nil || !strings.Contains(err.Error(), "org:house") {
		t.Fatalf("usable: err = %v", err)
	}
	// Refused (client is none): the refusal names the way to the organisation.
	clone = t.TempDir()
	path := putRepoProject(t, clone, repoProjectBody("client", "client", ""))
	for _, sel := range []string{"client", "marker"} {
		in := repoIn(clone)
		if sel == "marker" {
			writeFile(t, filepath.Join(clone, MarkerName), `{"for": "client"}`)
		} else {
			in.For = "client"
		}
		_, err := repoCatalog(t).Resolve(in)
		if err == nil || !strings.HasPrefix(err.Error(), path+" is refused") ||
			!strings.Contains(err.Error(), `"client" is also an organisation; say org:client to select it`) {
			t.Fatalf("%s: err = %v", sel, err)
		}
	}
	// Qualified, the organisation is reached and the file only warned about.
	in = repoIn(clone)
	in.For = "org:client"
	if r, err := repoCatalog(t).Resolve(in); err != nil || r.Org != "client" {
		t.Fatalf("org:client: %+v, %v", r, err)
	}
}

// The person's own marker is never judged, so a broken marker above it --
// which the walk never reached before -- does not stop the clone resolving.
func TestThePersonsMarkerIsNotRefusedForABrokenPinAbove(t *testing.T) {
	needGit(t)
	base := t.TempDir()
	writeFile(t, filepath.Join(base, MarkerName), `{not json`)
	clone := mkdir(t, base, "clone")
	gitInit(t, clone)
	writeFile(t, filepath.Join(clone, MarkerName), `{"for": "org:client"}`)
	r, err := repoCatalog(t, rootedBody("x", "house", clone)).Resolve(repoIn(clone))
	if err != nil || r.Org != "client" {
		t.Fatalf("got %+v, %v", r, err)
	}
}

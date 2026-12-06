package cli

import (
	"io"
	"maps"
	"slices"
	"testing"

	"github.com/bppdddqqqq/antler/internal/state"
)

// On GitLab with NESTED groups the old spelling of a typed path can be a
// current, readable key naming a different merge request. With a configured
// project of "inhouse", the old algorithm read inhouse/sub/app/7 as the
// project plus the path's LAST segment -- inhouse-gitlab:inhouse/app!7 -- which
// is also exactly how MR 7 on the top-level project inhouse/app is stored
// today. Retyping the nested path must never take that live watch or ping with
// it: the old key is only an old key when no current input could have minted it.
func TestRetypingANestedGitLabPathLeavesAnotherProjectsLiveKeyAlone(t *testing.T) {
	const (
		nested  = "inhouse-gitlab:inhouse/sub/app!7"
		topLive = "inhouse-gitlab:inhouse/app!7"
	)
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"solo","organisations":{"primary":"inhouse"},`+
		`"settings":{"gitlab":{"project":"inhouse","repos":["inhouse/app"]}}}`))
	seed := func() {
		t.Helper()
		st := state.Load(state.Path(), io.Discard)
		st.SetWatch([]string{nested, topLive})
		st.SetPing(nested, 1)
		st.SetPing(topLive, 1)
		st.Save(state.Path(), io.Discard)
	}
	run := func(argv ...string) {
		t.Helper()
		if _, stderr, code := runAntler(t, argv...); code != 0 {
			t.Fatalf("%v: exit %d: %s", argv, code, stderr)
		}
	}
	seed()
	run("log", "unwatch", "inhouse/sub/app/7")
	run("log", "unping", "inhouse/sub/app/7")
	st := state.Load(state.Path(), io.Discard)
	if w := st.Watch(); !slices.Equal(w, []string{topLive}) {
		t.Errorf("watching %q, want only the other project's %q", w, topLive)
	}
	if p := slices.Sorted(maps.Keys(st.Ping())); !slices.Equal(p, []string{topLive}) {
		t.Errorf("pinged %q, want only the other project's %q", p, topLive)
	}

	// Watching and pinging the nested path likewise stores its own key beside
	// the other one rather than replacing it.
	seed()
	run("log", "unwatch", "inhouse/sub/app/7")
	run("log", "watch", "inhouse/sub/app/7")
	run("log", "ping", "inhouse/sub/app/7")
	st = state.Load(state.Path(), io.Discard)
	if w := st.Watch(); !slices.Equal(w, []string{topLive, nested}) {
		t.Errorf("after watch: watching %q, want both %q", w, []string{topLive, nested})
	}
	if _, ok := st.Ping()[topLive]; !ok {
		t.Errorf("after ping: the other project's ping %q was dropped", topLive)
	}
}

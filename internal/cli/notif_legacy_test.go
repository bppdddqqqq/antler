package cli

import (
	"io"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bppdddqqqq/antler/internal/state"
)

// A watch or a ping stored before 10e60bd kept only the last path segment
// behind the project (inhouse-gitlab:/app!7 for inhouse/app/7, and
// inhouse-gitlab:/inhouse/app!7 for a bare 7). Retyping what was watched has
// to remove the old key, and watching it again has to replace the old key
// rather than store a second one beside it.
func TestRetypingAWatchRemovesTheKeyItWasStoredUnderBefore(t *testing.T) {
	const (
		oldPath = "inhouse-gitlab:/app!7"
		oldBare = "inhouse-gitlab:/inhouse/app!7"
		keep    = "inhouse-gitlab:inhouse/other!3"
		current = "inhouse-gitlab:inhouse/app!7"
	)
	t.Chdir(cliProjectClone(t, `{"schema":"3.3","name":"solo","organisations":{"primary":"inhouse"},`+
		`"settings":{"gitlab":{"repos":["inhouse/app"]}}}`))
	seed := func() {
		t.Helper()
		st := state.Load(state.Path(), io.Discard)
		st.SetWatch([]string{oldPath, keep, oldBare})
		for _, k := range []string{oldPath, keep, oldBare} {
			st.SetPing(k, 1)
		}
		st.Save(state.Path(), io.Discard)
	}
	run := func(argv ...string) {
		t.Helper()
		if _, stderr, code := runAntler(t, argv...); code != 0 {
			t.Fatalf("%v: exit %d: %s", argv, code, stderr)
		}
	}
	check := func(what string, watch, ping []string) {
		t.Helper()
		st := state.Load(state.Path(), io.Discard)
		if w := st.Watch(); !slices.Equal(w, watch) {
			t.Errorf("%s: watching %q, want %q", what, w, watch)
		}
		if p := slices.Sorted(maps.Keys(st.Ping())); !slices.Equal(p, ping) {
			t.Errorf("%s: pinged %q, want %q", what, p, ping)
		}
	}

	seed()
	run("log", "unwatch", "inhouse/app/7")
	run("log", "unwatch", "7")
	run("log", "unping", "inhouse/app/7")
	run("log", "unping", "7")
	check("after unwatch and unping", []string{keep}, []string{keep})

	seed()
	// Each typed form replaces the old key it was stored under, and the two
	// meet at one current key.
	run("log", "watch", "inhouse/app/7")
	run("log", "watch", "7")
	run("log", "ping", "inhouse/app/7")
	run("log", "ping", "7")
	check("after watch and ping", []string{keep, current}, []string{current, keep})
}

// On Bitbucket the old spelling of OTHER/house-app/9 -- the configured
// project's HSE/house-app#9 -- is a current, readable key naming a real pull
// request, so unwatching or unpinging the one the person typed must leave it.
func TestRetypingABitbucketPathLeavesTheConfiguredProjectsKeyAlone(t *testing.T) {
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	const (
		configured = "house-bitbucket:HSE/house-app#9"
		other      = "house-bitbucket:HSE/house-api#1"
	)
	st := state.Load(state.Path(), io.Discard)
	st.SetWatch([]string{configured, other})
	st.SetPing(configured, 1)
	st.SetPing(other, 1)
	st.Save(state.Path(), io.Discard)
	for _, argv := range [][]string{{"log", "unwatch", "OTHER/house-app/9"}, {"log", "unping", "OTHER/house-app/9"}} {
		if _, stderr, code := runAntler(t, argv...); code != 0 {
			t.Fatalf("%v: exit %d: %s", argv, code, stderr)
		}
	}
	st = state.Load(state.Path(), io.Discard)
	if w := st.Watch(); !slices.Equal(w, []string{configured, other}) {
		t.Errorf("watching %q, want %q untouched", w, []string{configured, other})
	}
	if p := slices.Sorted(maps.Keys(st.Ping())); !slices.Equal(p, []string{other, configured}) {
		t.Errorf("pinged %q, want both untouched", p)
	}
}

package cli

import (
	"sort"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
)

func regPath(r registration) string {
	if r.group != "" {
		return r.group + " " + r.spec.Name
	}
	return r.spec.Name
}

// A queue cannot rank a flag-made write (`context --init` is config, `log
// --seen` is local) unless every mutating flag says how far it reaches.
func TestEveryMutatingFlagDeclaresItsScope(t *testing.T) {
	want := map[string]writeScope{
		"log --seen":        scopeLocal,
		"config --init":     scopeConfig,
		"config --force":    scopeConfig,
		"context --init":    scopeConfig,
		"context --clear":   scopeConfig,
		"context --force":   scopeConfig,
		"context --tracked": scopeConfig,
	}
	seen := map[string]bool{}
	for _, r := range registry(config.Builtin()) {
		for _, f := range r.spec.Flags {
			if !f.Mutates {
				if f.MutatesScope != scopeRead {
					t.Errorf("%s %s: MutatesScope set without Mutates", regPath(r), f.Long)
				}
				continue
			}
			if f.MutatesScope != scopeLocal && f.MutatesScope != scopeConfig {
				t.Errorf("%s %s: MutatesScope %q, want local or config", regPath(r), f.Long, f.MutatesScope)
			}
			key := regPath(r) + " " + f.Long
			seen[key] = true
			if w, ok := want[key]; ok && f.MutatesScope != w {
				t.Errorf("%s: MutatesScope %q, want %q", key, f.MutatesScope, w)
			}
		}
	}
	for k := range want {
		if !seen[k] {
			t.Errorf("%s: no such mutating flag", k)
		}
	}
}

func TestWritesOnlyWithNamesADeclaredFlag(t *testing.T) {
	var got []string
	for _, r := range registry(config.Builtin()) {
		if r.writesOnlyWith == "" {
			continue
		}
		got = append(got, regPath(r))
		found := false
		for _, f := range r.spec.Flags {
			found = found || f.Long == r.writesOnlyWith
		}
		if !found {
			t.Errorf("%s: writesOnlyWith %q is not one of its flags", regPath(r), r.writesOnlyWith)
		}
		if r.writes == scopeRead {
			t.Errorf("%s: writesOnlyWith on a command that does not write", regPath(r))
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "fields export,skill emit" {
		t.Errorf("writesOnlyWith set on %v, want fields export and skill emit", got)
	}
}

// readsWith must name a Bool flag of the command's own (a misspelt one would
// never be in effect, and the listing would be queued again), and
// writesFromArgs must fit the positionals it declares. Both only make sense on
// a write. The set is pinned so a new read form is added on purpose.
func TestReadFormsNameTheCommandsOwnFlagsAndArgs(t *testing.T) {
	var got []string
	for _, r := range registry(config.Builtin()) {
		if r.readsWith == "" && r.writesFromArgs == 0 {
			continue
		}
		got = append(got, regPath(r))
		if r.writes == scopeRead {
			t.Errorf("%s: a read form on a command that does not write", regPath(r))
		}
		if r.readsWith != "" {
			found := false
			for _, f := range r.spec.allFlags() {
				found = found || (f.Long == r.readsWith && f.Kind == Bool)
			}
			if !found {
				t.Errorf("%s: readsWith %q is not one of its Bool flags", regPath(r), r.readsWith)
			}
		}
		if r.writesFromArgs > len(r.spec.Args) {
			t.Errorf("%s: writesFromArgs %d, but it declares %d positionals", regPath(r), r.writesFromArgs, len(r.spec.Args))
		}
	}
	sort.Strings(got)
	if strings.Join(got, ",") != "issue link,issue transition" {
		t.Errorf("read forms set on %v, want issue link and issue transition", got)
	}
}

func TestInputFileArgs(t *testing.T) {
	var got []string
	for _, r := range registry(config.Builtin()) {
		for _, a := range r.spec.Args {
			if a.InputFile {
				got = append(got, regPath(r)+" "+a.Name)
			}
		}
	}
	sort.Strings(got)
	want := "fields import path,issue attach file,pack add source,profile import file"
	if strings.Join(got, ",") != want {
		t.Errorf("InputFile args %v, want %s", got, want)
	}
}

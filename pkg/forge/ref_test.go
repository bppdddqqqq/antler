package forge

import "testing"

func TestARepoRefKeepsWhatTheUserWroteAndSurvivesARoundTrip(t *testing.T) {
	for _, s := range []string{
		"repo-one",
		"group/project",
		"group/subgroup/deeper/project",
	} {
		if got := ParseRepoRef(s).String(); got != s {
			t.Fatalf("ParseRepoRef(%q).String() = %q, want %q", s, got, s)
		}
	}
}

func TestARepoRefExposesItsSegments(t *testing.T) {
	r := ParseRepoRef("group/subgroup/project")
	want := []string{"group", "subgroup", "project"}
	got := r.Segments()
	if len(got) != len(want) {
		t.Fatalf("Segments() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Segments() = %v, want %v", got, want)
		}
	}
}

func TestAnEmptyRepoRefIsDistinguishableFromAnEmptyName(t *testing.T) {
	if !ParseRepoRef("").IsZero() {
		t.Fatal(`ParseRepoRef("") should be zero`)
	}
	if ParseRepoRef("x").IsZero() {
		t.Fatal(`ParseRepoRef("x") should not be zero`)
	}
}

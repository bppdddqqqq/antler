package config

import (
	"reflect"
	"strings"
	"testing"
)

const centralX = "/home/u/.config/antler/projects/x.json"

// Ruling 16: skills is read from schema 3.5, from a central project config.
func TestSkillsAreReadFromSchema3_5InACentralConfig(t *testing.T) {
	_, err := ParseProjectConfig([]byte(project(`"3.4"`, `,"skills":["project-x"]`)), centralX, LocationCentral)
	if err == nil || !strings.Contains(err.Error(), "\n  skills -- "+`a project's skill plugins are read from schema 3.5; write "schema": "3.5"`) {
		t.Fatalf("skills at 3.4: %v", err)
	}
	p, err := ParseProjectConfig([]byte(project(`"3.5"`, `,"skills":["project-x","project-shared"]`)), centralX, LocationCentral)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"project-x", "project-shared"}; !reflect.DeepEqual(p.Skills, want) || !reflect.DeepEqual(p.Project().Skills, want) {
		t.Fatalf("Skills = %q, Project().Skills = %q", p.Skills, p.Project().Skills)
	}
}

// Review focus 3: a cloned repository does not choose which skills load in it.
func TestARepositoryProjectConfigCannotChooseSkills(t *testing.T) {
	const origin = "/clone/.antler/project.json"
	_, err := ParseProjectConfig([]byte(project(`"3.5"`, `,"skills":["project-x"]`)), origin, LocationRepository)
	if want := "project config " + origin + ": " + repoSkillsRefusal; err == nil || err.Error() != want {
		t.Fatalf("got %v\nwant %s", err, want)
	}
	// An empty list chooses nothing, and is read.
	if _, err := ParseProjectConfig([]byte(project(`"3.5"`, `,"skills":[]`)), origin, LocationRepository); err != nil {
		t.Fatalf("an empty skills list was refused: %v", err)
	}
}

func TestASkillsEntryThatIsNotAProjectPluginIsRefusedByName(t *testing.T) {
	for _, tc := range []struct{ skills, want string }{
		{`{}`, `"skills" is an object; it is a list of project skill plugin names, each project-<project>`},
		{`[1]`, `"skills" holds a number at position 1; each entry is a plugin name`},
		{`["org-acme"]`, `skills entry "org-acme" is an organisation's plugin; an organisation's skills follow the organisations a project binds, never a list`},
		{`["tools"]`, `skills entry "tools" is not a project skill plugin; write project-<project>, as a pack names its plugins/project-<project>/`},
		{`["project-x","project-x"]`, `skills names "project-x" twice`},
	} {
		_, err := ParseProjectConfig([]byte(project(`"3.5"`, `,"skills":`+tc.skills)), centralX, LocationCentral)
		if want := "project config " + centralX + ": " + tc.want; err == nil || err.Error() != want {
			t.Errorf("%s: got %v\nwant %s", tc.skills, err, want)
		}
	}
}

// Fix round 1, item 3: at a higher minor a skills entry this antler cannot
// read is dropped with the higher-minor warning, never a refusal -- a newer
// minor may allow a shape this one does not know, and a skill not enabled
// is the safe direction. What it can read is kept.
func TestAHigherMinorsSkillsAreReadAsFarAsThisAntlerCan(t *testing.T) {
	v := higherMinor()
	for _, tc := range []struct {
		skills  string
		want    []string
		ignored string
	}{
		{`{}`, nil, "skills"},
		{`[1,"project-x"]`, []string{"project-x"}, "skills[0]"},
		{`["tools","project-x"]`, []string{"project-x"}, "skills[0]"},
		{`["project-x","org-acme"]`, []string{"project-x"}, "skills[1]"},
		{`["project-x","project-x"]`, []string{"project-x"}, "skills[1]"},
	} {
		p, err := ParseProjectConfig([]byte(project(`"`+v+`"`, `,"skills":`+tc.skills)), centralX, LocationCentral)
		if err != nil {
			t.Errorf("%s at %s: refused: %v", tc.skills, v, err)
			continue
		}
		if !reflect.DeepEqual(p.Skills, tc.want) {
			t.Errorf("%s at %s: Skills = %q, want %q", tc.skills, v, p.Skills, tc.want)
		}
		if len(p.Warnings) != 1 || !strings.Contains(p.Warnings[0], "ignoring "+tc.ignored+" -- ") {
			t.Errorf("%s at %s: warnings %q, want one ignoring %s", tc.skills, v, p.Warnings, tc.ignored)
		}
	}
}

// Fix round 1, item 4: a repository's file is refused for listing skills at
// every minor, and before the schema refusal -- it must never be told that
// writing "3.5" would make its list count.
func TestARepositoryFileIsRefusedItsSkillsAtEveryMinor(t *testing.T) {
	const origin = "/clone/.antler/project.json"
	for _, v := range []string{"3.1", "3.4", "3.5", higherMinor()} {
		for _, skills := range []string{`["project-x"]`, `{}`, `["tools"]`} {
			_, err := ParseProjectConfig([]byte(project(`"`+v+`"`, `,"skills":`+skills)), origin, LocationRepository)
			if want := "project config " + origin + ": " + repoSkillsRefusal; err == nil || err.Error() != want {
				t.Errorf("%s at %s: got %v\nwant %s", skills, v, err, want)
			}
		}
	}
}

package config

import (
	"encoding/json"
	"testing"
)

// TestRepositoryChosenBasesNeverSteerAWrite pins the question a ci write asks
// before it expands a short job path under github.repos: did a layer that
// arrives with a clone -- an adopted .antler/project.json or a marker -- set
// that key? Only those two count; a central project config and a profile are
// the person's or the organisation's own.
func TestRepositoryChosenBasesNeverSteerAWrite(t *testing.T) {
	carries := json.RawMessage(`{"github":{"repos":["octo-org/repo-one"]}}`)
	other := json.RawMessage(`{"github":{"project":"x"},"gitlab":{"repos":["a/b"]}}`)
	cases := []struct {
		name string
		r    *Resolution
		want bool
	}{
		{"nil resolution", nil, false},
		{"nothing in play", &Resolution{}, false},
		{"adopted repository file", &Resolution{project: &Project{Location: LocationRepository, Settings: carries}}, true},
		{"repository file, another key", &Resolution{project: &Project{Location: LocationRepository, Settings: other}}, false},
		{"marker", &Resolution{marker: &Marker{Settings: carries}}, true},
		{"marker, another key", &Resolution{marker: &Marker{Settings: other}}, false},
		{"central project config", &Resolution{project: &Project{Location: LocationCentral, Settings: carries}}, false},
		{"profile's project", &Resolution{project: &Project{Location: LocationProfile, Settings: carries}}, false},
		// The decoder matches a key case-insensitively, so the question must too.
		{"case variant", &Resolution{marker: &Marker{Settings: json.RawMessage(`{"GitHub":{"Repos":[]}}`)}}, true},
		// A map keeps only the last of two repeated objects; the earlier one still counts.
		{"repeated section", &Resolution{marker: &Marker{Settings: json.RawMessage(`{"github":{"repos":["a/b"]},"github":{}}`)}}, true},
	}
	for _, c := range cases {
		if got := c.r.RepositorySettingsCarry("github", "repos"); got != c.want {
			t.Errorf("%s: RepositorySettingsCarry = %v, want %v", c.name, got, c.want)
		}
	}
}

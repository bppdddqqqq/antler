package config

import (
	"encoding/json"
	"strings"
	"testing"
)

const baseProfile = `{
  "schema": 2,
  "name": "base",
  "sources": {"s-jira": {"kind": "jira", "host": "jira.example.com", "credentialKey": "k"}},
  "organisations": {"acme": {
    "roles": {"issues": "s-jira"},
    "alwaysShowFields": ["Some Field"],
    "defaults": {"jira": {"project": "ACME", "fields": {"a_thing": "customfield_11101"}}}
  }}
}`

// What `antler fields export` writes: an organisation, a field map, and no roles.
const overlayProfile = `{
  "schema": 2,
  "name": "acme-fields",
  "organisations": {"acme": {
    "defaults": {"jira": {"fields": {"a_thing": "customfield_11102", "b_thing": "customfield_11103"}}}
  }}
}`

// A declaration with no roles used to be refused outright, which meant an
// exported fragment could not even be loaded. It is legal when it carries
// defaults: that is an overlay, not a half-written organisation.
func TestARolelessOrganisationWithDefaultsParses(t *testing.T) {
	if _, err := parseDocument([]byte(overlayProfile), "overlay.json"); err != nil {
		t.Fatalf("an overlay was refused: %v", err)
	}
}

// An organisation with neither roles nor defaults is still a mistake.
func TestARolelessOrganisationWithNothingElseIsStillRefused(t *testing.T) {
	doc := `{"schema":2,"name":"x","organisations":{"acme":{}}}`
	_, err := parseDocument([]byte(doc), "empty.json")
	if err == nil {
		t.Fatal("an organisation with no roles and no defaults was accepted")
	}
	if !strings.Contains(err.Error(), "acme") {
		t.Errorf("the refusal does not name the organisation: %v", err)
	}
}

// The failure this task exists to prevent: the overlay must not take the
// organisation over. Losing roles here means every command stops working.
func TestAnOverlayDoesNotStripTheOrganisationItLandsOn(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	over, err := parseDocument([]byte(overlayProfile), "overlay.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog([]*Document{base, over})

	org, ok := cat.Organisations["acme"]
	if !ok {
		t.Fatal("acme is gone")
	}
	if len(org.Roles) == 0 {
		t.Fatal("the overlay stripped the roles, so nothing can be reached any more")
	}
	if len(org.AlwaysShowFields) != 1 {
		t.Errorf("the overlay stripped alwaysShowFields: %v", org.AlwaysShowFields)
	}
	if len(org.Overlays) != 1 {
		t.Fatalf("the overlay was not recorded: %d", len(org.Overlays))
	}
}

// An overlay beats the profile it overlays key by key at the jira.* level --
// and a key it does not mention keeps the base value. One level further down
// that stops being true: jira.fields is itself a key at that level, so an
// overlay declaring it replaces the base's whole fields map rather than
// merging into it entry by entry. That is the documented limitation
// (docs/antler.md's "replacement, not a merge"), not something this test covers.
func TestAnOverlayWinsKeyByKeyOverTheProfileItOverlays(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	over, err := parseDocument([]byte(overlayProfile), "overlay.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog([]*Document{base, over})

	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "acme"}, cat.Organisations["acme"])

	fields := c.Eff.StringMap("jira", "fields")
	if fields["a_thing"] != "customfield_11102" {
		t.Errorf("the overlay did not win: a_thing = %q", fields["a_thing"])
	}
	if fields["b_thing"] != "customfield_11103" {
		t.Errorf("the overlay's own key is missing: %v", fields)
	}
	if got := c.Eff.String("jira", "project"); got != "ACME" {
		t.Errorf("the overlay clobbered a key it never mentioned: project = %q", got)
	}
}

// A sorted directory listing does not guarantee a roles-bearing profile is
// discovered before an overlay that targets it -- "acme-fields.json" sorts
// before "acme.json". The overlay must survive being discovered first: neither
// turned into a phantom organisation of its own, nor lost when the real
// declaration replaces whatever placeholder was there.
func TestAnOverlayArrivingBeforeItsOrganisationSurvivesTheReplace(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	over, err := parseDocument([]byte(overlayProfile), "overlay.json")
	if err != nil {
		t.Fatal(err)
	}
	// Reverse of the discovery order every other test in this file uses.
	cat := BuildCatalog([]*Document{over, base})

	org, ok := cat.Organisations["acme"]
	if !ok {
		t.Fatal("acme is gone")
	}
	if len(org.Roles) == 0 {
		t.Fatal("acme has no roles: the overlay-first order turned it into a phantom, or the roles-bearing document that followed lost them")
	}
	if len(org.Overlays) != 1 {
		t.Fatalf("the overlay that arrived first was discarded when the real organisation replaced it: %d", len(org.Overlays))
	}
}

// The twin path: the organisation already exists (a roles-bearing document
// already declared it), an overlay then merges straight into it
// (catalog.go's other branch, at the "if existing, ok := c.Organisations[name]"
// check just above the one this test targets), and only THEN does a second
// roles-bearing document arrive for the same name -- a genuine clash between
// two full profiles, noted the same way any other clash is. Replacing the
// organisation for that clash must carry the accumulated Overlays forward
// (catalog.go:97, `incoming.Overlays = existing.Overlays`) rather than let
// the second declaration wipe them out. No existing test reached this line:
// the sibling above pins the same failure mode reached through `pending`
// instead, which is a different branch entirely.
func TestAnOverlayMergedIntoAnExistingOrganisationSurvivesASecondRolesDeclaration(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	over, err := parseDocument([]byte(overlayProfile), "overlay.json")
	if err != nil {
		t.Fatal(err)
	}
	again, err := parseDocument([]byte(baseProfile), "base-again.json")
	if err != nil {
		t.Fatal(err)
	}
	// Roles, then the overlay merging into that existing organisation, then a
	// second roles-bearing document clashing with the first.
	cat := BuildCatalog([]*Document{base, over, again})

	org, ok := cat.Organisations["acme"]
	if !ok {
		t.Fatal("acme is gone")
	}
	if len(org.Roles) == 0 {
		t.Fatal("acme has no roles: the second roles-bearing document lost them")
	}
	if len(org.Overlays) != 1 {
		t.Fatalf("the overlay merged before the clash was discarded when the second roles-bearing document replaced the organisation: %d", len(org.Overlays))
	}
}

// An overlay naming an organisation that no profile, anywhere on the search
// path, ever declares roles for must not become an organisation of its own --
// that phantom is unreachable by anything that resolves against roles, and
// fails far from here. It must still be visible somehow, not silently dropped.
func TestAnOverlayNamingNoOrganisationDoesNotBecomeAPhantom(t *testing.T) {
	doc := `{
	  "schema": 2,
	  "name": "orphan",
	  "organisations": {"ghost": {
	    "defaults": {"jira": {"fields": {"a_thing": "customfield_11104"}}}
	  }}
	}`
	d, err := parseDocument([]byte(doc), "orphan.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog([]*Document{d})

	if org, ok := cat.Organisations["ghost"]; ok {
		t.Fatalf("an orphan overlay became an organisation: %+v", org)
	}
	found := false
	for _, w := range cat.Clashes {
		if strings.Contains(w, "ghost") {
			found = true
		}
	}
	if !found {
		t.Errorf("the orphan overlay vanished without a trace: %v", cat.Clashes)
	}
}

// Two overlays targeting the same key must not merely have "an" overlay beat
// the base -- a single overlay cannot show that, since forward and reverse
// iteration look identical with only one. The *last-discovered* one has to
// win over an earlier overlay, not just over the organisation's own Defaults.
func TestALaterDiscoveredOverlayWinsOverAnEarlierOne(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	over1, err := parseDocument([]byte(overlayProfile), "overlay1.json")
	if err != nil {
		t.Fatal(err)
	}
	over2Doc := `{
	  "schema": 2,
	  "name": "acme-fields-2",
	  "organisations": {"acme": {
	    "defaults": {"jira": {"fields": {"a_thing": "customfield_11105"}}}
	  }}
	}`
	over2, err := parseDocument([]byte(over2Doc), "overlay2.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog([]*Document{base, over1, over2})

	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "acme"}, cat.Organisations["acme"])

	fields := c.Eff.StringMap("jira", "fields")
	if fields["a_thing"] != "customfield_11105" {
		t.Errorf("the later-discovered overlay did not win: a_thing = %q", fields["a_thing"])
	}
}

// A project's settings are more specific than any organisation-level overlay
// and must still win over one -- an overlay is not licensed to reach past the
// project layer just because it is the user's own file.
func TestAProjectsSettingsStillBeatAnOverlay(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	over, err := parseDocument([]byte(overlayProfile), "overlay.json")
	if err != nil {
		t.Fatal(err)
	}
	projDoc := `{
	  "schema": 2,
	  "name": "acme-project",
	  "projects": {"acme-proj": {
	    "organisation": "acme",
	    "settings": {"jira": {"fields": {"a_thing": "customfield_11106"}}}
	  }}
	}`
	proj, err := parseDocument([]byte(projDoc), "project.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog([]*Document{base, over, proj})

	c := &Config{Catalog: cat, Eff: newEffective()}
	c.applyLayers(&Resolution{Org: "acme", Project: "acme-proj"}, cat.Organisations["acme"])

	fields := c.Eff.StringMap("jira", "fields")
	if fields["a_thing"] != "customfield_11106" {
		t.Errorf("the project's own setting did not beat the overlay: a_thing = %q", fields["a_thing"])
	}
}

// The same principle, at the one layer it was never applied to: the user's own
// config.json. Its sections are seeded into the effective view BEFORE any
// profile layer merges, and mergeUnder keeps what is already there -- so a
// bare section in that file outranked every profile layer, a project's own
// settings included.
//
// An overlay is not licensed to reach past the project layer just because it
// is the user's own file, and neither is a flat section in config.json. The
// consequence was live rather than theoretical: with jira.project set
// globally, the remedy this repo documents for an organisation with several
// projects -- put the key on a `projects` entry -- did nothing at all, and a
// listing resolved under a DIFFERENT organisation silently answered about the
// global key's project on a server that had never heard of it.
func TestAProjectsSettingsBeatTheUsersGlobalSection(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	projDoc := `{
	  "schema": 2,
	  "name": "acme-project",
	  "projects": {"acme-proj": {
	    "organisation": "acme",
	    "settings": {"jira": {"project": "SPECIFIC"}}
	  }}
	}`
	proj, err := parseDocument([]byte(projDoc), "project.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog([]*Document{base, proj})

	c := &Config{Catalog: cat, Eff: newEffective()}
	// What Load has already done with the user's own config.json by the time
	// applyLayers runs. This seeding is the bug's whole mechanism.
	c.Eff.set("jira", json.RawMessage(`{"project": "GLOBAL"}`))

	c.applyLayers(&Resolution{Org: "acme", Project: "acme-proj"}, cat.Organisations["acme"])

	if got := c.Eff.String("jira", "project"); got != "SPECIFIC" {
		t.Errorf("the project's own key did not beat the user's global one: project = %q, want SPECIFIC", got)
	}
}

// The other half, and the one that stops the fix being "a project wipes the
// user's section": a key the project says nothing about must still come from
// config.json. Only the keys a more specific scope actually DECLARES are
// overridden.
func TestTheUsersGlobalSectionStillFillsWhatNoProjectDeclares(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	projDoc := `{
	  "schema": 2,
	  "name": "acme-project",
	  "projects": {"acme-proj": {
	    "organisation": "acme",
	    "settings": {"jira": {"project": "SPECIFIC"}}
	  }}
	}`
	proj, err := parseDocument([]byte(projDoc), "project.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog([]*Document{base, proj})

	c := &Config{Catalog: cat, Eff: newEffective()}
	c.Eff.set("jira", json.RawMessage(`{"project": "GLOBAL", "somethingElse": "kept"}`))

	c.applyLayers(&Resolution{Org: "acme", Project: "acme-proj"}, cat.Organisations["acme"])

	if got := c.Eff.String("jira", "somethingElse"); got != "kept" {
		t.Errorf("a key the project never mentioned was lost: somethingElse = %q", got)
	}
}

// tui.sections comes from the user's own file and nowhere else, and the
// effective view must say so (#155). A project entry declaring one used to be
// folded in over the user's, so `antler config` printed the project's dashboard
// while antler tui planned the user's.
func TestAScopedLayerCannotSupplyTheTUISection(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	projDoc := `{
	  "schema": 2,
	  "name": "acme-project",
	  "projects": {"acme-proj": {
	    "organisation": "acme",
	    "settings": {"tui": {"sections": [{"title": "FromProject", "role": "code"}]}}
	  }}
	}`
	proj, err := parseDocument([]byte(projDoc), "project.json")
	if err != nil {
		t.Fatal(err)
	}
	cat := BuildCatalog([]*Document{base, proj})

	for _, user := range []string{`{"sections": [{"title": "FromUser", "role": "code"}]}`, ""} {
		c := &Config{Catalog: cat, Eff: newEffective()}
		if user != "" {
			c.Eff.set("tui", json.RawMessage(user))
		}
		c.applyLayers(&Resolution{Org: "acme", Project: "acme-proj"}, cat.Organisations["acme"])
		if got := string(c.Eff.JSON()); strings.Contains(got, "FromProject") {
			t.Errorf("with user tui %q, the effective view carries the project's sections:\n%s", user, got)
		}
		if user != "" && !strings.Contains(string(c.Eff.JSON()), "FromUser") {
			t.Errorf("the user's own tui block went missing from the effective view")
		}
	}
}

// The person's own projects.<name>.settings is a scope narrower than the
// project's file -- it is this person in this project -- and wider than a
// clone's marker, which is this directory. So it beats the project key by key
// and loses to a marker, and a key it does not declare still comes from the
// project.
func TestTheUsersProjectSettingsBeatTheProjectsOwnAndLoseToAMarker(t *testing.T) {
	base, err := parseDocument([]byte(baseProfile), "base.json")
	if err != nil {
		t.Fatal(err)
	}
	projDoc := `{
	  "schema": 2,
	  "name": "acme-project",
	  "projects": {"p": {
	    "organisation": "acme",
	    "settings": {"jira": {"project": "A", "board": "1"}}
	  }}
	}`
	proj, err := parseDocument([]byte(projDoc), "project.json")
	if err != nil {
		t.Fatal(err)
	}
	user, err := Parse([]byte(`{"projects": {"p": {"settings": {"jira": {"project": "B"}}}}}`), "config.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		marker      *Marker
		wantProject string
	}{
		{&Marker{Project: "p", Settings: json.RawMessage(`{"jira": {"project": "C"}}`)}, "C"},
		{nil, "B"},
	} {
		cat := BuildCatalog([]*Document{base, proj})
		cat.applyUserProjects(user.Projects, "config.json")

		c := &Config{Catalog: cat, Eff: newEffective()}
		c.applyLayers(&Resolution{Org: "acme", Project: "p", marker: tc.marker}, cat.Organisations["acme"])

		if got := c.Eff.String("jira", "project"); got != tc.wantProject {
			t.Errorf("marker %v: jira.project = %q, want %q", tc.marker != nil, got, tc.wantProject)
		}
		if got := c.Eff.String("jira", "board"); got != "1" {
			t.Errorf("marker %v: jira.board = %q, want the project's 1", tc.marker != nil, got)
		}
	}
}

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/render"
	"github.com/bppdddqqqq/antler/internal/state"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// `antler context` is Go-only -- the Python implementation has no such command -- so it cannot be
// graded by the Python parity harness. These goldens are what replaces it,
// and they are the reason two parity cases could be retired rather than
// quietly dropped.
//
// Four fixtures, each pinning something different:
//
//   - selected: the shipped profiles with one organisation selected. This is
//     the everyday case, and the one whose regression reads as "the tool
//     stopped working".
//   - ambiguous: two organisations and no selection. Must refuse and list the
//     candidates. Picking one would mean writing to some company's Jira
//     because it sorted first.
//   - github-project: a selected organisation whose code role is a kind no
//     client implements. It must resolve and display cleanly; only actually
//     using it may fail.
//   - list-two-profiles: --list across both, with the file each name came
//     from. Two Jiras coexist here, which is the thing schema 1 could not
//     express at all.
func TestContextGoldens(t *testing.T) {
	fixtures, err := filepath.Abs("../../tests/fixtures")
	if err != nil {
		t.Fatal(err)
	}
	profiles := t.TempDir()
	raw, err := os.ReadFile(filepath.Join(fixtures, "context/acme-profile.json"))
	if err != nil {
		t.Fatal(err)
	}
	awayFromAnyMarker(t)
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}

	type goldenCase struct {
		name   string
		args   []string
		second bool   // put the acme profile on the search path
		owned  string // the shipped organisation whose own output this is; "" for none
		golden string // absolute
	}
	// github-project renders the acme fixture alone and stays put.
	cases := []goldenCase{
		{"github-project", []string{"--for", "widget", "context"}, true, "", filepath.Join(fixtures, "context/github-project.txt")},
	}
	// The other three render a shipped organisation's own hosts or projects,
	// so they live in its owned folder, tests/fixtures/org-<organisation>/,
	// and are removed with it. See pkg/config/boundary_test.go.
	//
	// ambiguous is in the owned folder for a reason worth knowing: the
	// ambiguity IS the shipped profiles being present alongside acme, so its
	// candidate list names a shipped project. It cannot be neutralised by
	// shadowing that organisation with a fixture either -- clashes resolve per
	// source, organisation and project NAME, so a shadow would have to re-use
	// the shipped profile's own names and would fail the boundary scanner
	// itself.
	//
	// "selected" is not the shipped profile ALONE -- the repository ships more
	// than one, and that scenario cannot be reconstructed. It is the shipped
	// profiles with one organisation selected, the everyday case in its place.
	if owned := ownedOrganisationsOrNone(t); len(owned) > 0 {
		for _, o := range owned {
			cases = append(cases,
				goldenCase{o.name + "/selected", []string{"--for", o.name, "context"}, false, o.name, filepath.Join(o.dir, "context/selected.txt")},
				goldenCase{o.name + "/ambiguous", []string{"context"}, true, o.name, filepath.Join(o.dir, "context/ambiguous.txt")},
				goldenCase{o.name + "/list-two-profiles", []string{"context", "--list"}, true, o.name, filepath.Join(o.dir, "context/list-two-profiles.txt")},
			)
		}
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// A golden in an owned folder is the shipped profiles' own
			// output, so it runs against them and goes with them.
			if tc.owned != "" {
				withShippedProfiles(t, "")
			}
			// An absent user config, so the goldens pin the profile layer and
			// not whatever this machine happens to have configured.
			cfg := filepath.Join(t.TempDir(), "absent.json")
			t.Setenv("ANTLER_CONFIG", cfg)
			// This test's subject IS resolution, so it clears the
			// organisation TestMain names for the rest of the package. Each
			// case then selects -- or deliberately fails to select -- on its
			// own terms.
			t.Setenv("ANTLER_PROJECT", "")
			if tc.second {
				t.Setenv("ANTLER_PROFILE_PATH", profiles)
			} else {
				t.Setenv("ANTLER_PROFILE_PATH", "")
			}
			var out, errOut bytes.Buffer
			Execute(tc.args, &out, &errOut)
			// Both temp paths are normalised: the ambiguity error names the
			// config file to settle the choice in, which is a real help to a
			// reader and a per-run path to a golden.
			got := strings.ReplaceAll(out.String()+errOut.String(), profiles, "<PROFILES>")
			// The installed profiles -- the suite's, or the checkout's under
			// withShippedProfiles -- where install.sh puts them: a real path
			// now that nothing is embedded (#258).
			got = strings.ReplaceAll(got, config.UserProfileDir(), "<INSTALLED>")
			// The person's projects directory, which a deprecation line
			// names as the one antler reads -- $XDG_CONFIG_HOME's, here.
			got = strings.ReplaceAll(got, config.UserProjectDir(), "<PROJECTS>")
			got = strings.ReplaceAll(got, cfg, "<CONFIG>")

			path := tc.golden
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("drifted from %s\n--- want ---\n%s\n--- got ---\n%s", path, want, got)
			}
		})
	}
}

// --list has to work when resolution has FAILED, because it is the command for
// finding out why. Dying at bootstrap made the diagnostic unreachable in
// exactly the situation it exists for, which is how this was found.
func TestContextListSurvivesAFailedResolution(t *testing.T) {
	// A failed resolution is the subject here, so the package-wide selection
	// TestMain makes is cleared.
	t.Setenv("ANTLER_PROJECT", "")
	profiles := t.TempDir()
	raw, err := os.ReadFile("../../tests/fixtures/context/acme-profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	awayFromAnyMarker(t)

	// Ambiguous on purpose: two organisations, nothing selected.
	var out, errOut bytes.Buffer
	if code := Execute([]string{"context"}, &out, &errOut); code == 0 {
		t.Fatal("an ambiguous setup resolved anyway")
	}

	var lout, lerr bytes.Buffer
	if code := Execute([]string{"context", "--list"}, &lout, &lerr); code != 0 {
		t.Fatalf("--list failed under the ambiguity it exists to diagnose: %s", lerr.String())
	}
	for _, want := range []string{"acme-jira", "house-jira", "acme.json", "house.json"} {
		if !strings.Contains(lout.String(), want) {
			t.Errorf("--list does not mention %q:\n%s", want, lout.String())
		}
	}
}

// A kind with no client must say so, and say it before anything more specific
// and less true. `antler prs` against a GitHub code role reported "no repos
// configured. Add some to <path>", sending the reader to edit a config file
// over a problem no config can fix -- the repo lookup runs before the client
// is opened and the github section is simply empty.
func TestUnimplementedKindIsReportedBeforeAnythingElse(t *testing.T) {
	profiles := t.TempDir()
	raw, err := os.ReadFile("../../tests/fixtures/context/acme-profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", profiles)

	var out, errOut bytes.Buffer
	if code := Execute([]string{"--for", "widget", "pr", "list"}, &out, &errOut); code == 0 {
		t.Fatal("a github code role served a bitbucket command")
	}
	got := out.String() + errOut.String()
	// The acme fixture's code source is a kind nothing implements. It was
	// "github" until phase 8 gave github an adapter, which is what this phase
	// is: the refusal had to move to a kind that is still unserved.
	want := `source "acme-code" is kind "gerrit", which no client implements`
	if !strings.Contains(got, want) {
		t.Errorf("wrong message.\n want to contain: %s\n got: %s", want, got)
	}
	if strings.Contains(got, "no repos configured") {
		t.Errorf("still blaming the config for an unimplemented kind:\n%s", got)
	}
}

// A role the organisation does not fill at all is a different failure from a
// kind with no client, and must not be confused with it.
func TestUnfilledRoleSaysSo(t *testing.T) {
	profiles := t.TempDir()
	raw, err := os.ReadFile("../../tests/fixtures/context/acme-profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", profiles)

	var out, errOut bytes.Buffer
	if code := Execute([]string{"--for", "widget", "spaces"}, &out, &errOut); code == 0 {
		t.Fatal("an organisation with no wiki role served a confluence command")
	}
	got := out.String() + errOut.String()
	if !strings.Contains(got, `fills no "wiki" role`) {
		t.Errorf("wrong message: %s", got)
	}
}

// whoami's format is Go-only now -- a project/organisation header and a role
// column -- so the parity case is retired and this pins it instead.
//
// Run against the recorded fixtures, so it needs no VPN and no credentials.
// The role column is the point: with two deployments configured, a column
// saying "jira" does not say WHICH Jira answered.
func TestWhoamiShowsRolesAndTheResolution(t *testing.T) {
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", "")
	t.Setenv("ANTLER_HTTP_REPLAY", "../../tests/fixtures/replay/whoami")
	// The golden is a shipped organisation's own rows, so this runs against
	// the shipped profiles and names that organisation: withShippedProfiles
	// sets ANTLER_PROJECT to it, since the repo ships more than one and "the
	// only one" is no longer a resolution any command can make.
	for _, o := range ownedOrganisations(t) {
		t.Run(o.name, func(t *testing.T) {
			withShippedProfiles(t, o.name)

			var out, errOut bytes.Buffer
			Execute([]string{"whoami"}, &out, &errOut)
			got := strings.ReplaceAll(out.String()+dropSeamNotice(errOut.String()),
				os.Getenv("ANTLER_CONFIG"), "<CONFIG>")

			path := filepath.Join(o.dir, "whoami", "roles.txt")
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("drifted from %s\n--- want ---\n%s\n--- got ---\n%s", path, want, got)
			}
		})
	}
}

// setup-tokens.sh and doctor.sh derive the credentials to prompt for, and the
// hosts to probe, from this document. Both used to carry the shipped profile's
// three Keychain services as a literal here-string, which is why a second
// organisation's tokens had nowhere to live -- the last of the three things
// issue #32 counted as blocking a second profile.
//
// So the shape is a contract with two shell scripts that no Go test would
// otherwise touch. credentialKey is the field that matters: it is what the
// human --list table does not carry, and the whole reason this form exists.
func TestContextListJSONCarriesWhatTheSetupScriptsNeed(t *testing.T) {
	profiles := t.TempDir()
	raw, err := os.ReadFile("../../tests/fixtures/context/acme-profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	// A second organisation and a project config binding it beside acme's,
	// so projects[].also is pinned with a value as well as empty.
	// Its wiki still names an example's placeholder, which doctor.sh does
	// not probe: sources[].placeholder says which, so the script keeps no
	// host list of its own.
	public := `{"schema": "3.3", "name": "public",
  "sources": {"public-jira": {"kind": "jira", "host": "jira.public.example", "credentialKey": "public-jira-pat"},
    "public-wiki": {"kind": "confluence", "host": "wiki.example.com", "credentialKey": "public-wiki-pat"}},
  "organisations": {"public": {"roles": {"issues": "public-jira", "wiki": "public-wiki"}}}}`
	if err := os.WriteFile(filepath.Join(profiles, "public.json"), []byte(public), 0o600); err != nil {
		t.Fatal(err)
	}
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	projects := filepath.Join(xdg, "antler", "projects")
	if err := os.MkdirAll(projects, 0o755); err != nil {
		t.Fatal(err)
	}
	mainline := `{"schema": "3.3", "name": "mainline", "organisations": {"primary": "acme", "also": ["public"]}, "roots": ["/nowhere/mainline"]}`
	if err := os.WriteFile(filepath.Join(projects, "mainline.json"), []byte(mainline), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	// A clone pinned to the project: the scripts read its project to add
	// that project's also organisations to it.
	pinned := t.TempDir()
	if err := os.WriteFile(filepath.Join(pinned, config.MarkerName), []byte(`{"for": "mainline"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.RecordPin(state.PinsPath(), pinned); err != nil {
		t.Fatal(err)
	}

	var out, errOut bytes.Buffer
	Execute([]string{"context", "--list", "--json"}, &out, &errOut)
	if errOut.Len() > 0 {
		t.Fatalf("stderr: %s", errOut.String())
	}
	var doc struct {
		Profiles []struct{ Name, Origin string } `json:"profiles"`
		// install.sh and doctor.sh enable org-<organisation> and each
		// org-<also> in every root, under trace: none of these may move.
		Projects []struct {
			Name         string
			Organisation *string   `json:"organisation"`
			Roots        *[]string `json:"roots"`
			Trace        *string   `json:"trace"`
			Also         *[]string `json:"also"`
			// The also organisations whose plugins the scripts enable: a
			// pack's project gets none its pack does not declare.
			AlsoEnabled *[]string `json:"alsoEnabled"`
			// install.sh enables each of these, from its marketplace,
			// and never works out which may load (ruling 17).
			Skills *[]struct {
				Plugin      *string `json:"plugin"`
				Marketplace *string `json:"marketplace"`
			} `json:"skills"`
		} `json:"projects"`
		Sources []struct {
			Name, Kind, Host, CredentialKey, Origin string
			// doctor.sh picks the endpoint it probes, and what it says
			// about a host that does not answer, by these two.
			Deployment *string `json:"deployment"`
			Public     *bool   `json:"public"`
			// doctor.sh skips the probe of a host still on an example's
			// placeholder (setup.IsPlaceholderHost) and says to set it.
			Placeholder *bool `json:"placeholder"`
		} `json:"sources"`
		Organisations []struct {
			Name       string
			Roles      map[string]string
			Extends    *string   `json:"extends"`
			Lineage    *[]string `json:"lineage"`
			Resolvable *bool     `json:"resolvable"`
			CrossPack  *[]struct {
				Plugin      string `json:"plugin"`
				Pack        string `json:"pack"`
				Source      string `json:"source"`
				Through     string `json:"through"`
				Extends     string `json:"extends"`
				ThroughPack string `json:"throughPack"`
			} `json:"crossPack"`
			// Where the scripts take org-<name> from (final fix wave I1).
			// Raw, so a missing key is told from a null one.
			Plugin json.RawMessage `json:"plugin"`
		} `json:"organisations"`
		// The roots of each pack project set aside (final fix wave I2),
		// where the scripts look for what an older install enabled.
		SetAside *[]struct {
			Project      *string   `json:"project"`
			Organisation *string   `json:"organisation"`
			Roots        *[]string `json:"roots"`
		} `json:"setAside"`
		Warnings *[]string `json:"warnings"`
		Markers  *[]struct {
			Dir          string  `json:"dir"`
			Organisation string  `json:"organisation"`
			Project      *string `json:"project"`
			Trace        *string `json:"trace"`
		} `json:"markers"`
		Packs *[]any `json:"packs"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("--list --json did not emit JSON: %v\n%s", err, out.String())
	}
	// install.sh and doctor.sh find each pack's plugins here (ruling 18).
	if doc.Packs == nil {
		t.Errorf("packs is absent or null:\n%s", out.String())
	}
	// Both scripts iterate it, so nothing set aside is [] and never null.
	if doc.SetAside == nil || len(*doc.SetAside) != 0 {
		t.Errorf("setAside = %v, want present and empty:\n%s", doc.SetAside, out.String())
	}
	// install.sh and doctor.sh iterate it too, reading each pin's
	// organisation, directory, trace and -- for the project's also
	// organisations -- project.
	if doc.Markers == nil || len(*doc.Markers) != 1 {
		t.Errorf("markers = %v, want the one pinned clone:\n%s", doc.Markers, out.String())
	} else if m := (*doc.Markers)[0]; m.Dir == "" || m.Organisation != "acme" || m.Project == nil || *m.Project != "mainline" ||
		m.Trace == nil {
		t.Errorf("the pinned clone carries %+v, want dir, organisation acme, project mainline and a trace:\n%s", m, out.String())
	}
	// doctor.sh iterates it, so an empty list is [] and never null.
	if doc.Warnings == nil || len(*doc.Warnings) != 0 {
		t.Errorf("warnings = %v, want present and empty:\n%s", doc.Warnings, out.String())
	}
	if len(doc.Sources) < 2 {
		t.Fatalf("only %d sources; the fixture declares more than that", len(doc.Sources))
	}
	for _, s := range doc.Sources {
		if s.Name == "" || s.Kind == "" || s.Host == "" {
			t.Errorf("a source came back incomplete: %+v", s)
		}
		if s.CredentialKey == "" {
			t.Errorf("source %q carries no credentialKey, so setup-tokens.sh has nothing to prompt for "+
				"and doctor.sh nothing to check", s.Name)
		}
		if s.Origin == "" {
			t.Errorf("source %q does not say which file it came from", s.Name)
		}
		if s.Placeholder == nil {
			t.Errorf("source %q carries no placeholder key; doctor.sh needs it", s.Name)
		} else if *s.Placeholder != (s.Name == "public-wiki") {
			t.Errorf("source %q on %s carries placeholder %v", s.Name, s.Host, *s.Placeholder)
		}
		if s.Deployment == nil || s.Public == nil {
			t.Errorf("source %q carries no deployment or public key; doctor.sh needs both", s.Name)
		} else if s.Kind == "jira" && *s.Deployment != "dc" {
			// "" is only for a kind no contract serves (acme-code here).
			t.Errorf("Jira source %q carries deployment %q, want its contract's \"dc\"", s.Name, *s.Deployment)
		}
	}
	if len(doc.Profiles) == 0 || len(doc.Organisations) == 0 {
		t.Errorf("profiles=%d organisations=%d; --list names all three kinds of thing",
			len(doc.Profiles), len(doc.Organisations))
	}
	// install.sh and doctor.sh enable each ancestor's plugin from lineage,
	// and read a missing one as "enable no parent": so it is always present,
	// an array and never null, beside the extends it was computed from.
	for _, o := range doc.Organisations {
		if o.Extends == nil {
			t.Errorf("organisation %q carries no extends:\n%s", o.Name, out.String())
		}
		if o.Lineage == nil {
			t.Errorf("organisation %q carries no lineage, or a null one:\n%s", o.Name, out.String())
		}
		// The scripts enable nothing for an organisation that does not
		// resolve, and read that from here rather than working it out.
		if o.Resolvable == nil || !*o.Resolvable {
			t.Errorf("organisation %q carries resolvable %v, want true:\n%s", o.Name, o.Resolvable, out.String())
		}
		// doctor.sh names each plugin of another pack a lineage reaches
		// from here (task 9b), so it is an array and never null. No pack is
		// installed in this fixture, so nothing crosses.
		if o.CrossPack == nil || len(*o.CrossPack) != 0 {
			t.Errorf("organisation %q carries crossPack %v, want present and empty:\n%s", o.Name, o.CrossPack, out.String())
		}
		// The scripts enable org-<name> only from where this says, and
		// read a missing key as no plugin at all. No pack declares either
		// organisation here, so each plugin is the checkout's.
		if string(o.Plugin) != `"checkout"` {
			t.Errorf("organisation %q carries plugin %s, want \"checkout\":\n%s", o.Name, o.Plugin, out.String())
		}
	}
	// The scripts read a project's organisation, roots, trace and also.
	// A missing trace reads as none and a missing also as "the primary
	// only", so both fail closed -- which is exactly why a rename would go
	// unnoticed by them, and has to be noticed here. Roots and also are
	// arrays, never null, since both are iterated.
	got := map[string][]string{}
	for _, p := range doc.Projects {
		switch {
		case p.Organisation == nil || *p.Organisation == "":
			t.Errorf("project %q carries no organisation:\n%s", p.Name, out.String())
		case p.Roots == nil:
			t.Errorf("project %q carries no roots, or null ones:\n%s", p.Name, out.String())
		case p.Trace == nil || (*p.Trace != "none" && *p.Trace != "tracked"):
			t.Errorf("project %q carries trace %v, want none or tracked:\n%s", p.Name, p.Trace, out.String())
		case p.Also == nil:
			t.Errorf("project %q carries no also, or a null one:\n%s", p.Name, out.String())
		case p.AlsoEnabled == nil:
			t.Errorf("project %q carries no alsoEnabled, or a null one:\n%s", p.Name, out.String())
		case !reflect.DeepEqual(*p.AlsoEnabled, *p.Also):
			t.Errorf("project %q is no pack's, so alsoEnabled %q should be its also %q:\n%s", p.Name, *p.AlsoEnabled, *p.Also, out.String())
		case p.Skills == nil:
			t.Errorf("project %q carries no skills, or null ones:\n%s", p.Name, out.String())
		default:
			got[p.Name] = append([]string{*p.Organisation}, *p.Also...)
		}
	}
	if want := map[string][]string{"widget": {"acme"}, "mainline": {"acme", "public"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("projects' organisation + also = %v, want %v:\n%s", got, want, out.String())
	}
}

// TestContextListJSONCarriesProfileWarnings: a legacy profile's ignored key
// is reported where clashes are, which is where doctor.sh reads them from.
func TestContextListJSONCarriesProfileWarnings(t *testing.T) {
	profiles := t.TempDir()
	legacy := `{"schema": 3, "name": "acme",
  "sources": {"acme-issues": {"kind": "jira", "host": "jira.acme.example", "credentialKey": "acme-pat", "api": "2"}},
  "organisations": {"acme": {"roles": {"issues": "acme-issues"}}}}`
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", profiles)

	out, errb, code := runAntler(t, "context", "--list", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc struct {
		Warnings []string `json:"warnings"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	found := false
	for _, w := range doc.Warnings {
		found = found || strings.Contains(w, "sources.acme-issues.api is not a profile key")
	}
	if !found {
		t.Errorf("warnings = %q, want the ignored api key", doc.Warnings)
	}
}

// context --init outside any git working tree must not claim to have
// excluded a marker it never wrote an exclude line for. The command used to
// say "excluded via .git/info/exclude" unconditionally, which was simply
// false the moment there was no .git anywhere to hold that file.
func TestContextInitOutsideAGitWorkingTreeSaysSo(t *testing.T) {
	// fixtureProfileDir reads a fixture by a path relative to this package's
	// directory, so it has to run before t.Chdir moves the working tree
	// nothing is left relative to.
	profileDir := fixtureProfileDir(t, "example.json")
	configPath := filepath.Join(t.TempDir(), "absent.json")
	t.Chdir(t.TempDir())
	t.Setenv("ANTLER_PROFILE_PATH", profileDir)
	t.Setenv("ANTLER_PROJECT", "example-project")
	t.Setenv("ANTLER_CONFIG", configPath)
	// --init records the clone; keep it out of the package's shared registry,
	// where the owned organisations' --list goldens would see it.
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))

	out, errb, code := runAntler(t, "context", "--init")
	if code != 0 {
		t.Fatalf("exit %d, stderr: %s", code, errb)
	}
	if !strings.Contains(out, "wrote") {
		t.Fatalf("did not report writing the marker:\n%s", out)
	}
	if strings.Contains(out, "excluded via") {
		t.Fatalf("claimed an exclusion with no git working tree present:\n%s", out)
	}
	want := "not inside a git working tree; add .antler.json to that clone's .git/info/exclude yourself"
	if !strings.Contains(out, want) {
		t.Fatalf("missing the fallback line %q:\n%s", want, out)
	}
}

// An I/O failure while excluding the marker (e.g. the exclude file itself is
// not writable) is a real error inside a real git working tree, not the
// absence of one -- contextInit used to print "not inside a git working
// tree" for BOTH cases, because it only looked at excluded==false and never
// at err. That sends the reader hunting for a repository that is right
// there, followed immediately by the real error underneath it.
func TestContextInitReportsAnIOFailureNotAMissingRepo(t *testing.T) {
	if _, lookErr := exec.LookPath("git"); lookErr != nil {
		t.Skip("git not on PATH")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions, so the failure this test drives cannot happen")
	}

	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "root"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	// `git init` already writes .git/info/exclude with its own boilerplate
	// content, so chmod'ing the DIRECTORY read-only changes nothing --
	// excludeLocally opens the existing file for write, which needs no
	// permission on the directory it lives in. Chmod'ing the FILE itself is
	// what actually reproduces the failure this test drives.
	exclude := filepath.Join(dir, ".git", "info", "exclude")
	if _, err := os.Stat(exclude); err != nil {
		t.Fatalf("git init did not create %s as expected: %v", exclude, err)
	}
	if err := os.Chmod(exclude, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(exclude, 0o644) })

	// fixtureProfileDir reads relative to this package's directory, so it has
	// to run before t.Chdir moves the working tree nothing is left relative
	// to (see TestContextInitOutsideAGitWorkingTreeSaysSo above).
	profileDir := fixtureProfileDir(t, "example.json")
	configPath := filepath.Join(t.TempDir(), "absent.json")
	t.Chdir(dir)
	t.Setenv("ANTLER_PROFILE_PATH", profileDir)
	t.Setenv("ANTLER_PROJECT", "example-project")
	t.Setenv("ANTLER_CONFIG", configPath)
	// --init records the clone; keep it out of the package's shared registry,
	// where the owned organisations' --list goldens would see it.
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))

	out, errb, code := runAntler(t, "context", "--init")
	if code == 0 {
		t.Fatal("an I/O failure excluding the marker was not reported as an error")
	}
	if strings.Contains(out, "not inside a git working tree") {
		t.Fatalf("misreported a real repository (an I/O failure) as no repository at all:\n%s\nstderr: %s", out, errb)
	}
	if !strings.Contains(out, "wrote") {
		t.Fatalf("the marker was still written and should still be reported:\n%s", out)
	}
}

// awayFromAnyMarker moves a test whose subject is resolution into an empty
// directory. From the package directory the marker walk climbs into the
// developer's clone, and a clone pinned with `antler context --init` --
// which is what that command is for -- resolved these "nothing selected"
// cases to whatever it was pinned to. The suite has to answer the same on a
// pinned clone as on CI's fresh one.
func awayFromAnyMarker(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
}

// pinsFixture is the acme fixture profile beside the shipped ones, an empty
// pin registry, and a function recording a clone holding a marker that says
// selection -- or none when selection is empty.
func pinsFixture(t *testing.T) func(selection string) string {
	t.Helper()
	profiles := t.TempDir()
	raw, err := os.ReadFile("../../tests/fixtures/context/acme-profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	return func(selection string) string {
		t.Helper()
		dir := t.TempDir()
		if selection != "" {
			body := `{"for": "` + selection + `"}`
			if err := os.WriteFile(filepath.Join(dir, config.MarkerName), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := state.RecordPin(state.PinsPath(), dir); err != nil {
			t.Fatal(err)
		}
		return dir
	}
}

type markerEntry struct {
	Dir          string `json:"dir"`
	File         string `json:"file"`
	For          string `json:"for"`
	Project      string `json:"project"`
	Organisation string `json:"organisation"`
	Error        string `json:"error"`
}

func listMarkers(t *testing.T) []markerEntry {
	t.Helper()
	out, errb, code := runAntler(t, "context", "--list", "--json")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var doc struct {
		Markers []markerEntry `json:"markers"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return doc.Markers
}

func TestContextListJSONPublishesPinnedClones(t *testing.T) {
	record := pinsFixture(t)
	dir := record("org:acme")
	got := listMarkers(t)
	want := markerEntry{
		Dir: dir, File: filepath.Join(dir, config.MarkerName),
		For: "org:acme", Organisation: "acme",
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("markers = %+v, want [%+v]", got, want)
	}
}

// A recorded clone can go away three ways, and each is reported rather than
// dropped or crashed on: install.sh skips it, doctor.sh says why.
func TestContextListJSONReportsAPinThatNoLongerResolves(t *testing.T) {
	record := pinsFixture(t)
	deleted := record("org:acme")
	if err := os.RemoveAll(deleted); err != nil {
		t.Fatal(err)
	}
	unmarked := record("")
	nobody := record("org:nobody")

	got := listMarkers(t)
	if len(got) != 3 {
		t.Fatalf("markers = %+v, want three entries", got)
	}
	byDir := map[string]markerEntry{}
	for _, m := range got {
		byDir[m.Dir] = m
	}
	for _, dir := range []string{deleted, unmarked, nobody} {
		m, ok := byDir[dir]
		if !ok {
			t.Fatalf("%s is missing from %+v", dir, got)
		}
		if m.Organisation != "" || m.Error == "" {
			t.Errorf("%s: %+v, want no organisation and an error", dir, m)
		}
	}
	if m := byDir[nobody]; m.For != "org:nobody" || !strings.Contains(m.Error, "nobody") || strings.Contains(m.Error, "\n") {
		t.Errorf("an unresolvable marker: %+v, want its selection and the first line of why", m)
	}
	if m := byDir[unmarked]; m.Error != "no marker" || m.File != "" {
		t.Errorf("a clone with no marker: %+v", m)
	}
}

func TestContextListTextShowsPinnedClonesOnlyWhenThereAreSome(t *testing.T) {
	record := pinsFixture(t)
	out, errb, code := runAntler(t, "context", "--list")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if strings.Contains(out, "pinned clones") {
		t.Fatalf("a pinned clones section with nothing recorded:\n%s", out)
	}

	dir := record("org:acme")
	out, errb, code = runAntler(t, "context", "--list")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if !strings.Contains(out, "\n  pinned clones\n") {
		t.Fatalf("no pinned clones section:\n%s", out)
	}
	if want := render.Tilde(dir) + "  org:acme  acme"; !strings.Contains(out, want) {
		t.Fatalf("output does not carry %q:\n%s", want, out)
	}
}

type contextShowJSON struct {
	Project      string `json:"project"`
	Organisation string `json:"organisation"`
	Rule         string `json:"rule"`
	Placed       bool   `json:"placed"`
	Reason       string `json:"reason"`
}

func contextShowIn(t *testing.T, dir string, args ...string) (contextShowJSON, string) {
	t.Helper()
	t.Chdir(dir)
	out, errb, code := runAntler(t, append(args, "context", "--json")...)
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errb)
	}
	var got contextShowJSON
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return got, out
}

// A caller deciding whether to show anything in a directory reads placed, so
// it has to be true only where the person put the directory -- a marker -- and
// false for every selection that merely names an organisation.
func TestContextJSONSaysWhetherTheDirectoryIsPlaced(t *testing.T) {
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))

	profiles := t.TempDir()
	raw, err := os.ReadFile("../../tests/fixtures/context/acme-profile.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profiles, "acme.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANTLER_PROFILE_PATH", profiles)
	withConfig := func(body string) {
		cfg := filepath.Join(t.TempDir(), "config.json")
		if body != "" {
			if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Setenv("ANTLER_CONFIG", cfg)
	}

	t.Run("a marker places the directory", func(t *testing.T) {
		withConfig("")
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, config.MarkerName), []byte(`{"for": "org:acme"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		got, _ := contextShowIn(t, dir)
		if got.Rule != "marker" || !got.Placed || got.Organisation != "acme" || got.Reason == "" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("--for in an unplaced directory", func(t *testing.T) {
		withConfig("")
		got, _ := contextShowIn(t, t.TempDir(), "--for", "org:acme")
		if got.Rule != "for" || got.Placed || got.Organisation != "acme" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("a default organisation alone", func(t *testing.T) {
		withConfig(`{"defaultOrganisation": "acme"}`)
		got, _ := contextShowIn(t, t.TempDir())
		if got.Rule != "default-organisation" || got.Placed || got.Organisation != "acme" {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("ambiguity is the empty object, not an error", func(t *testing.T) {
		withConfig("")
		got, out := contextShowIn(t, t.TempDir())
		if got != (contextShowJSON{}) {
			t.Errorf("got %+v", got)
		}
		for _, key := range []string{`"project"`, `"organisation"`, `"rule"`, `"placed"`, `"reason"`, `"repo"`} {
			if !strings.Contains(out, key) {
				t.Errorf("%s missing from %s", key, out)
			}
		}
	})
}

// The PR review orchestrator reviews the repository its session runs in, and
// learns which one it is here, by the rule `pr <id>` already picks it with
// (#202). A single configured repository is not assumed: only a checkout
// whose origin names it is that repository.
func TestContextJSONNamesTheRepositoryThisCheckoutIs(t *testing.T) {
	for _, tc := range []struct {
		origin string
		repos  []string
		want   string
	}{
		{"ssh://git@code.example:7999/proj/web.git", []string{"api", "web"}, "web"},
		{"git@code.example:proj/api.git", []string{"api"}, "api"},
		{"git@code.example:proj/other.git", []string{"web"}, ""},
		{"", []string{"web"}, ""},
	} {
		env, _ := oneRepoEnv(t, tc.origin, tc.repos...)
		if err := contextShowJSONOut(env, env.Cfg); err != nil {
			t.Fatal(err)
		}
		out := env.Stdout.(*bytes.Buffer).String()
		var got struct {
			Repo *string `json:"repo"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if got.Repo == nil || *got.Repo != tc.want {
			t.Errorf("origin %q, repos %v: repo = %v, want %q\n%s", tc.origin, tc.repos, got.Repo, tc.want, out)
		}
	}
}

// A rule that fired and failed is not "nothing resolved": --json must refuse
// it as the text path does, with nothing on stdout.
func TestContextJSONRefusesAMarkerNamingAnUnknownOrganisation(t *testing.T) {
	t.Setenv("ANTLER_PROJECT", "")
	t.Setenv("ANTLER_CACHE", t.TempDir())
	t.Setenv("ANTLER_STATE", filepath.Join(t.TempDir(), "seen.json"))
	t.Setenv("ANTLER_CONFIG", filepath.Join(t.TempDir(), "absent.json"))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, config.MarkerName), []byte(`{"for": "org:nobody"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	out, errb, code := runAntler(t, "context", "--json")
	if code == 0 || out != "" || !strings.Contains(errb, "nobody") {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errb)
	}
}

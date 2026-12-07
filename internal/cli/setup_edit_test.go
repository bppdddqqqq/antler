package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/setup"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

func examplePath(name string) string {
	return filepath.Join("..", "..", "examples", "profiles", name)
}

func mustAntler(t *testing.T, args ...string) string {
	t.Helper()
	out, errb, code := runAntler(t, args...)
	if code != 0 {
		t.Fatalf("%v: exit %d\n%s%s", args, code, out, errb)
	}
	return out
}

func readProfileDoc(t *testing.T, path string) *config.Document {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	d, err := config.ParseProfile(raw, path)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// A4's flag path: import an example, then replace its placeholders.
func TestSetupEditChangesAnExamplesPlaceholders(t *testing.T) {
	profiles, _, _ := setupHome(t)
	mustAntler(t, "profile", "import", examplePath("atlassian-cloud.json"))
	example := readProfileDoc(t, examplePath("atlassian-cloud.json"))
	mustAntler(t, "setup", "edit", "atlassian", "--jira", "acme.atlassian.net", "--confluence", "acme.atlassian.net",
		"--deployment", "cloud", "--project", "ACME", "--yes")
	path := filepath.Join(profiles, "atlassian.json")
	d := readProfileDoc(t, path)
	for _, n := range []string{"atlassian-jira", "atlassian-confluence"} {
		s := d.Sources[n]
		if s.Host != "acme.atlassian.net" || s.CredentialKey != "atlassian-cloud-token" || s.SharedDomain != "atlassian.net" {
			t.Errorf("%s: %+v", n, s)
		}
	}
	var defaults struct {
		Jira struct{ Project string } `json:"jira"`
	}
	if err := json.Unmarshal(d.Organisations["atlassian"].Defaults, &defaults); err != nil || defaults.Jira.Project != "ACME" {
		t.Errorf("defaults %s", d.Organisations["atlassian"].Defaults)
	}
	if d.Description != example.Description {
		t.Errorf("the description changed:\n%s", d.Description)
	}
	raw, _ := os.ReadFile(path)
	if _, err := setup.Editable(raw); err != nil {
		t.Errorf("not editable after the edit: %v", err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}
}

// Review Focus 4: a profile setup cannot read back without loss is refused,
// with the reason and where to look, and left byte for byte.
func TestSetupEditLeavesAnUneditableProfileAlone(t *testing.T) {
	for _, c := range []struct {
		name, profile, doc string
		viaPath            bool
		want               []string
	}{
		{"two organisations", "two", `{"schema":"3.7","name":"two",
		  "sources":{"two-jira":{"kind":"jira","host":"jira.two.example.invalid","credentialKey":"two-pat"}},
		  "organisations":{"two":{"roles":{"issues":"two-jira"}},"other":{"roles":{"issues":"two-jira"}}}}`, false,
			[]string{"two cannot be edited here: it declares 2 organisations", "antler profile show two", "edit the file by hand"}},
		{"a projects block", "proj", `{"schema":"3.7","name":"proj",
		  "sources":{"proj-jira":{"kind":"jira","host":"jira.proj.example.invalid","credentialKey":"proj-pat"}},
		  "organisations":{"proj":{"roles":{"issues":"proj-jira"}}},
		  "projects":{"p":{"organisation":"proj"}}}`, false,
			[]string{"cannot be edited here: it has a projects block", "antler profile show proj"}},
		// Only the round trip catches this one: every key is one setup keeps,
		// and it would still write the file back without "public": false.
		{"a value setup writes another way", "plain", `{"schema":"3.7","name":"plain",
		  "sources":{"plain-jira":{"kind":"jira","host":"jira.plain.example.invalid","credentialKey":"plain-pat","public":false}},
		  "organisations":{"plain":{"roles":{"issues":"plain-jira"}}}}`, false,
			[]string{"plain cannot be edited here: setup would write it back differently", "antler profile show plain"}},
		{"on ANTLER_PROFILE_PATH", "acme", `{"schema":"3.7","name":"acme",
		  "sources":{"acme-jira":{"kind":"jira","host":"jira.acme.example.invalid","credentialKey":"acme-pat"}},
		  "organisations":{"acme":{"roles":{"issues":"acme-jira"}}}}`, true,
			[]string{"is read from", "not antler's to edit"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			profiles, configPath, _ := setupHome(t)
			var file string
			if c.viaPath {
				dir := t.TempDir()
				file = filepath.Join(dir, c.profile+".json")
				writeProfile(t, dir, c.profile+".json", c.doc)
				t.Setenv("ANTLER_PROFILE_PATH", dir)
			} else {
				src := filepath.Join(t.TempDir(), "in.json")
				if err := os.WriteFile(src, []byte(c.doc), 0o600); err != nil {
					t.Fatal(err)
				}
				mustAntler(t, "profile", "import", src)
				file = filepath.Join(profiles, c.profile+".json")
			}
			before := snapshot(t, filepath.Dir(file), filepath.Dir(configPath))
			_, errb, code := runAntler(t, "setup", "edit", c.profile, "--project", "KEY", "--yes")
			if code == 0 {
				t.Fatal("an uneditable profile was edited")
			}
			for _, w := range c.want {
				if !strings.Contains(errb, w) {
					t.Errorf("stderr lacks %q:\n%s", w, errb)
				}
			}
			sameFiles(t, before, snapshot(t, filepath.Dir(file), filepath.Dir(configPath)))
		})
	}
}

func TestSetupEditDropsAndRefillsRoles(t *testing.T) {
	profiles, _, _ := setupHome(t)
	mustAntler(t, "profile", "import", examplePath("gitlab-com.json"))
	path := filepath.Join(profiles, "gitlab.json")
	original, _ := os.ReadFile(path)
	mustAntler(t, "setup", "edit", "gitlab", "--confluence", "confluence.example.com", "--deployment", "dc", "--yes")
	roles := readProfileDoc(t, path).Organisations["gitlab"].Roles
	if roles[config.RoleWiki] != "gitlab-confluence" || roles[config.RoleIssues] != "gitlab-com" || roles[config.RoleCode] != "gitlab-com" {
		t.Fatalf("after adding Confluence: %v", roles)
	}
	mustAntler(t, "setup", "edit", "gitlab", "--drop", "confluence", "--yes")
	if roles := readProfileDoc(t, path).Organisations["gitlab"].Roles; roles[config.RoleWiki] != "gitlab-com" {
		t.Fatalf("after dropping Confluence: %v", roles)
	}
	now, _ := os.ReadFile(path)
	_, errb, code := runAntler(t, "setup", "edit", "gitlab", "--drop", "gitlab", "--yes")
	if code == 0 || !strings.Contains(errb, "leaves gitlab with no role") || !strings.Contains(errb, "antler setup remove gitlab") {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if after, _ := os.ReadFile(path); string(after) != string(now) {
		t.Error("a refused edit changed the file")
	}
	_ = original
}

func TestSetupEditDryRunShowsTheReplacement(t *testing.T) {
	profiles, _, _ := setupHome(t)
	mustAntler(t, "profile", "import", examplePath("atlassian-cloud.json"))
	path := filepath.Join(profiles, "atlassian.json")
	before, _ := os.ReadFile(path)
	out := mustAntler(t, "setup", "edit", "atlassian", "--jira", "acme.atlassian.net", "--confluence", "acme.atlassian.net",
		"--deployment", "cloud", "--dry-run")
	for _, want := range []string{"SETUP EDIT atlassian", `replaces profile "atlassian"`, "acme.atlassian.net", "[dry-run] nothing was changed."} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("a dry run changed the file")
	}
}

// A source moved to a new host keeps its key, and the token stored for the
// old host is not re-bound: the person is told to store one for the new.
func TestSetupEditSaysWhereTheStoredTokenStays(t *testing.T) {
	_, _, store := setupHome(t)
	mustAntler(t, "profile", "import", examplePath("atlassian-cloud.json"))
	if err := store.Put("atlassian-cloud-token", transport.Credential{Token: "NOTAREALTOKEN", Host: "https://your-site.atlassian.net"}); err != nil {
		t.Fatal(err)
	}
	out := mustAntler(t, "setup", "edit", "atlassian", "--jira", "acme.atlassian.net", "--confluence", "acme.atlassian.net",
		"--deployment", "cloud", "--yes")
	want := `credential "atlassian-cloud-token" is stored for your-site.atlassian.net; once this is written, store one for acme.atlassian.net with antler auth add atlassian-jira`
	if !strings.Contains(out, want) {
		t.Errorf("stdout lacks %q:\n%s", want, out)
	}
	if c, _ := store.Get("atlassian-cloud-token"); c.Host != "https://your-site.atlassian.net" {
		t.Errorf("the credential was re-bound to %s", c.Host)
	}
	// Moving one of two sources that share a key would send it to two
	// hosts: refused.
	_, errb, code := runAntler(t, "setup", "edit", "atlassian", "--jira", "other.atlassian.net", "--deployment", "cloud", "--yes")
	if code == 0 || !strings.Contains(errb, "atlassian-cloud-token") {
		t.Fatalf("exit %d: %s", code, errb)
	}
}

func TestSetupEditNeedsSomethingToChange(t *testing.T) {
	setupHome(t)
	mustAntler(t, "profile", "import", examplePath("github.json"))
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"setup", "edit", "github", "--yes"}, "nothing to change: pass an address, --drop, --project, --no-project, --repo or --jenkins-folder"},
		{[]string{"setup", "edit", "github", "--project", "K", "--no-project", "--yes"}, "not allowed with argument"},
		{[]string{"setup", "edit", "github", "--drop", "travis", "--yes"}, "not a product"},
		{[]string{"setup", "edit", "nosuch", "--project", "K", "--yes"}, `no profile "nosuch" is installed`},
		{[]string{"setup", "edit", "github", "--project", "K", "--yes"}, "would have no Jira"},
	} {
		_, errb, code := runAntler(t, c.args...)
		if code == 0 || !strings.Contains(errb, c.want) {
			t.Errorf("%v: exit %d %s", c.args, code, errb)
		}
	}
	// Repositories replace the list, and --repo '' empties it.
	repos := func() string {
		d, err := config.ParseProfile([]byte(mustAntler(t, "profile", "show", "github")), "github.json")
		if err != nil {
			t.Fatal(err)
		}
		var b bytes.Buffer
		_ = json.Compact(&b, d.Organisations["github"].Defaults)
		return b.String()
	}
	mustAntler(t, "setup", "edit", "github", "--repo", "me/one", "--repo", "me/two", "--yes")
	if got := repos(); got != `{"github":{"repos":["me/one","me/two"]}}` {
		t.Errorf("repos replaced: %s", got)
	}
	mustAntler(t, "setup", "edit", "github", "--repo", "", "--yes")
	if got := repos(); got != "" {
		t.Errorf("repos emptied: %s", got)
	}
	// An edit that changes nothing says so, and writes nothing.
	_, errb, code := runAntler(t, "setup", "edit", "github", "--repo", "", "--yes")
	if code != 0 || !strings.Contains(errb, "nothing to change: github already says so") {
		t.Errorf("exit %d: %s", code, errb)
	}
}

// A source the edit does not touch is not judged as though it were new: a
// token bound elsewhere is said, never re-bound, and the edit the person
// asked for goes ahead. One the edit moves to a third host is refused, as add
// refuses it.
func TestSetupEditJudgesOnlyTheSourcesItTouches(t *testing.T) {
	_, _, store := setupHome(t)
	mustAntler(t, "profile", "import", examplePath("atlassian-cloud.json"))
	// Off the example's placeholder first: a source still on it is told to
	// move (I1), whatever the vault holds.
	mustAntler(t, "setup", "edit", "atlassian", "--jira", "acme.atlassian.net", "--confluence", "acme.atlassian.net",
		"--deployment", "cloud", "--yes")
	if err := store.Put("atlassian-cloud-token", transport.Credential{Token: "NOTAREALTOKEN", Host: "https://elsewhere.example.invalid"}); err != nil {
		t.Fatal(err)
	}
	out := mustAntler(t, "setup", "edit", "atlassian", "--project", "ACME", "--yes")
	want := `credential "atlassian-cloud-token" is stored for elsewhere.example.invalid, not acme.atlassian.net, so antler does not send it there`
	if !strings.Contains(out, want) {
		t.Errorf("stdout lacks %q:\n%s", want, out)
	}
	_, errb, code := runAntler(t, "setup", "edit", "atlassian", "--jira", "other.atlassian.net", "--confluence", "other.atlassian.net",
		"--deployment", "cloud", "--yes")
	if code == 0 || !strings.Contains(errb, `credential "atlassian-cloud-token" is stored for elsewhere.example.invalid, not other.atlassian.net`) {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if c, _ := store.Get("atlassian-cloud-token"); c.Host != "https://elsewhere.example.invalid" {
		t.Errorf("re-bound to %s", c.Host)
	}
}

// An edit refuses the example's placeholder site as an address too, so a
// copy of the example edited with the placeholder still in the flag cannot
// bind a token to somebody else's site.
func TestSetupEditRefusesTheExamplesPlaceholderSite(t *testing.T) {
	profiles, _, _ := setupHome(t)
	mustAntler(t, "profile", "import", examplePath("atlassian-cloud.json"))
	mustAntler(t, "setup", "edit", "atlassian", "--jira", "acme.atlassian.net", "--confluence", "acme.atlassian.net",
		"--deployment", "cloud", "--yes")
	path := filepath.Join(profiles, "atlassian.json")
	before, _ := os.ReadFile(path)
	_, errb, code := runAntler(t, "setup", "edit", "atlassian", "--jira", "your-site.atlassian.net",
		"--deployment", "cloud", "--yes")
	if code == 0 || !strings.Contains(errb, "placeholder") {
		t.Fatalf("exit %d: %s", code, errb)
	}
	if after, _ := os.ReadFile(path); string(after) != string(before) {
		t.Error("the profile changed")
	}
}

func addActionsWorkspace(t *testing.T) (profiles string, env *Env) {
	t.Helper()
	profiles, _, _ = setupHome(t)
	env = workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	if err := runOn(env, setupAddRegistration(), "add", "acme", "--github", "--actions", "--repo", "acme/widgets", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	return profiles, env
}

func TestSetupEditSwitchingCIIsRefused(t *testing.T) {
	profiles, env := addActionsWorkspace(t)
	path := filepath.Join(profiles, "acme.json")
	before, _ := os.ReadFile(path)
	err := runOn(env, setupEditRegistration(), "edit", "acme", "--jenkins", "jenkins.example.com", "--yes")
	if err == nil || !strings.Contains(err.Error(), "not both") {
		t.Fatalf("err = %v", err)
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Errorf("the refused edit changed the file:\n%s", after)
	}
	if err := runOn(env, setupEditRegistration(), "edit", "acme", "--jenkins", "jenkins.example.com", "--drop", "actions", "--yes"); err != nil {
		t.Fatalf("with --drop actions: %v", err)
	}
	d := readProfileDoc(t, path)
	if d.Organisations["acme"].Roles["ci"] != "acme-jenkins" || d.Sources["acme-actions"].Kind != "" {
		t.Errorf("sources %v roles %v", d.Sources, d.Organisations["acme"].Roles)
	}
}

func TestSetupEditKeepsJenkinsReposOnAnUnrelatedChange(t *testing.T) {
	profiles, _, _ := setupHome(t)
	const handRepos = `{"týmový-repo": {"pullRequests": "team/týmový-repo.pullrequests", "branches": "team/týmový-repo.commit.check"}, "other": {"branches": "team/other.branches"}}`
	writeProfile(t, profiles, "acme.json", `{"schema": "3.7", "name": "acme",
  "sources": {
    "acme-jira": {"kind": "jira", "host": "jira.example.com", "credentialKey": "jira-example-com", "contract": "jira-dc-11"},
    "acme-jenkins": {"kind": "jenkins", "host": "jenkins.example.com", "credentialKey": "jenkins-example-com", "contract": "jenkins-2"}
  },
  "organisations": {"acme": {"roles": {"issues": "acme-jira", "ci": "acme-jenkins"},
    "defaults": {"jenkins": {"folders": ["team"], "repos": `+handRepos+`}}}}}`)
	env := workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	if err := runOn(env, setupEditRegistration(), "edit", "acme", "--project", "NEW", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	d := readProfileDoc(t, filepath.Join(profiles, "acme.json"))
	var got struct {
		Jenkins struct {
			Repos json.RawMessage `json:"repos"`
		} `json:"jenkins"`
	}
	if err := json.Unmarshal(d.Organisations["acme"].Defaults, &got); err != nil {
		t.Fatal(err)
	}
	var a, b any
	if json.Unmarshal(got.Jenkins.Repos, &a) != nil || json.Unmarshal([]byte(handRepos), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Errorf("jenkins.repos = %s, want %s", got.Jenkins.Repos, handRepos)
	}
}

func TestSetupEditReplacesAndEmptiesFolders(t *testing.T) {
	profiles, env := addActionsWorkspace(t)
	if err := runOn(env, setupAddRegistration(), "add", "ci", "--jenkins", "jenkins.example.com", "--yes"); err != nil {
		t.Fatal(err)
	}
	folders := func() []string {
		d := readProfileDoc(t, filepath.Join(profiles, "ci.json"))
		var got struct {
			Jenkins struct{ Folders []string } `json:"jenkins"`
		}
		if err := json.Unmarshal(d.Organisations["ci"].Defaults, &got); err != nil {
			t.Fatal(err)
		}
		return got.Jenkins.Folders
	}
	if err := runOn(env, setupEditRegistration(), "edit", "ci", "--jenkins-folder", "a", "--jenkins-folder", "b", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	if got := folders(); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("folders = %v", got)
	}
	if err := runOn(env, setupEditRegistration(), "edit", "ci", "--jenkins-folder", "", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	if got := folders(); len(got) != 0 {
		t.Errorf("folders = %v, want none", got)
	}
}

const jenkinsWithHandRepos = `{"schema": "3.7", "name": "acme",
  "sources": {
    "acme-jira": {"kind": "jira", "host": "jira.example.com", "credentialKey": "jira-example-com", "contract": "jira-dc-11"},
    "acme-jenkins": {"kind": "jenkins", "host": "jenkins.example.com", "credentialKey": "jenkins-example-com", "contract": "jenkins-2"}
  },
  "organisations": {"acme": {"roles": {"issues": "acme-jira", "ci": "acme-jenkins"},
    "defaults": {"jenkins": {"folders": ["team"], "repos": {"one": {"branches": "team/one.branches"}, "two": {"branches": "team/two.branches"}}}}}}}
`

const wantDropNote = "dropping Jenkins removes its folders and the jenkins.repos written by hand (2 repositories); setup cannot restore them"

// Spec C7: dropping Jenkins takes jenkins.repos with it, and the preview says
// so before the one yes, on the flag command's route (the menu's is tested
// beside it).
func TestSetupEditDropJenkinsSaysWhatGoesWithIt(t *testing.T) {
	profiles, _, _ := setupHome(t)
	writeProfile(t, profiles, "acme.json", jenkinsWithHandRepos)
	env := workspaceEnv(t, detectServer(t, fixtureAnswers(t)))
	if err := runOn(env, setupEditRegistration(), "edit", "acme", "--drop", "jenkins", "--dry-run"); err != nil {
		t.Fatalf("%v\n%s", err, stdoutOf(env))
	}
	if out := stdoutOf(env); !strings.Contains(out, wantDropNote) {
		t.Errorf("stdout lacks %q:\n%s", wantDropNote, out)
	}
}

func TestDropNoteWithoutACountOrFolders(t *testing.T) {
	drop := setup.Change{Drop: []setup.Product{setup.Jenkins}}
	w := &setup.Workspace{JenkinsRepos: json.RawMessage(`[]`)}
	if got := jenkinsDropNote(w, drop); got != "dropping Jenkins removes the jenkins.repos written by hand; setup cannot restore them" {
		t.Errorf("note = %q", got)
	}
	if got := jenkinsDropNote(&setup.Workspace{}, drop); got != "" {
		t.Errorf("a Jenkins with nothing to lose: %q", got)
	}
}

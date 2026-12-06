package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// setupEnv is authEnv with both prompt seams answered from slices, in order,
// and a third source on Atlassian Cloud. A prompt asked with its slice empty
// fails the test: a read nobody expected is the finding, not a default.
func setupEnv(t *testing.T, secrets, lines []string) (*Env, *bytes.Buffer) {
	t.Helper()
	env, out := authEnv(t)
	env.Cfg.Catalog.Sources["example-cloud"] = config.Source{
		Name: "example-cloud", Kind: "jira", Host: "example.atlassian.net",
		Contract: "jira-cloud", CredentialKey: "example-cloud-token",
	}
	env.readSecretForTest = func(prompt string) (string, error) {
		if len(secrets) == 0 {
			t.Fatalf("unexpected secret prompt %q", prompt)
		}
		s := secrets[0]
		secrets = secrets[1:]
		return s, nil
	}
	env.readLineForTest = func(prompt string) (string, error) {
		if len(lines) == 0 {
			t.Fatalf("unexpected line prompt %q", prompt)
		}
		l := lines[0]
		lines = lines[1:]
		return l, nil
	}
	return env, out
}

func TestSetupStoresWhatIsTypedThroughTheSeam(t *testing.T) {
	env, out := setupEnv(t, []string{"code-tok", "issues-tok"}, nil)
	delete(env.Cfg.Catalog.Sources, "example-cloud")
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"example-code-pat": "code-tok", "example-jira-pat": "issues-tok"} {
		c, err := env.Store.Get(key)
		if err != nil || c.Token != want {
			t.Fatalf("%s: got %+v, %v; want token %q\n%s", key, c, err, want, out)
		}
	}
	if !strings.Contains(out.String(), "2 stored, 0 kept, 0 skipped.") {
		t.Fatalf("summary missing:\n%s", out)
	}
}

func TestAnEmptyTokenSkipsThatServiceAndTheRunContinues(t *testing.T) {
	env, out := setupEnv(t, []string{"  ", "issues-tok"}, nil)
	delete(env.Cfg.Catalog.Sources, "example-cloud")
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Store.Get("example-code-pat"); err == nil {
		t.Fatal("a skipped service was stored")
	}
	if c, err := env.Store.Get("example-jira-pat"); err != nil || c.Token != "issues-tok" {
		t.Fatalf("the run did not continue past the skip: %+v, %v", c, err)
	}
	for _, want := range []string{"example-code skipped, nothing entered", "1 stored, 0 kept, 1 skipped."} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
}

func TestSetupAbortsWhenTheTokenReadFails(t *testing.T) {
	env, out := setupEnv(t, nil, nil)
	delete(env.Cfg.Catalog.Sources, "example-cloud")
	env.readSecretForTest = func(string) (string, error) { return "", io.EOF }
	err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil)
	if !errors.Is(err, io.EOF) {
		t.Fatalf("got %v, want an error wrapping io.EOF", err)
	}
	if l, _ := env.Store.List(); len(l) != 0 {
		t.Fatalf("stored %v after an aborted read", l)
	}
	if strings.Contains(out.String(), "stored,") {
		t.Fatalf("an aborted run printed a summary:\n%s", out)
	}
}

func TestAuthAddStillRefusesAnEmptyToken(t *testing.T) {
	env, _ := setupEnv(t, []string{""}, nil)
	err := runAuthAdd(env, Spec{}, flagsFor(t, nil), []string{"example-code"})
	if !errors.Is(err, errNothingEntered) {
		t.Fatalf("got %v, want errNothingEntered", err)
	}
}

// cloudOnly leaves the catalogue holding only the given sources.
func cloudOnly(env *Env, keep ...string) {
	want := map[string]bool{}
	for _, k := range keep {
		want[k] = true
	}
	for n := range env.Cfg.Catalog.Sources {
		if !want[n] {
			delete(env.Cfg.Catalog.Sources, n)
		}
	}
}

func TestACloudCredentialAsksForTheEmailFirst(t *testing.T) {
	env, _ := setupEnv(t, nil, []string{"  you@example.invalid "})
	cloudOnly(env, "example-cloud")
	emailAsked := false
	readLine := env.readLineForTest
	env.readLineForTest = func(p string) (string, error) { emailAsked = true; return readLine(p) }
	env.readSecretForTest = func(string) (string, error) {
		if !emailAsked {
			t.Fatal("the token was asked for before the email")
		}
		return "cloud-tok", nil
	}
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	c, err := env.Store.Get("example-cloud-token")
	if err != nil || c.Account != "you@example.invalid" || c.Token != "cloud-tok" {
		t.Fatalf("got %+v, %v", c, err)
	}
}

func TestOnlyABasicSchemeAsksForAnAccount(t *testing.T) {
	env, _ := setupEnv(t, []string{"code-tok", "issues-tok"}, nil)
	delete(env.Cfg.Catalog.Sources, "example-cloud")
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"example-code-pat", "example-jira-pat"} {
		if c, err := env.Store.Get(key); err != nil || c.Account != "" {
			t.Fatalf("%s: %+v, %v", key, c, err)
		}
	}
}

func TestABadEmailIsAskedAgainThenSkipped(t *testing.T) {
	env, out := setupEnv(t, nil, []string{"nope", "a b@c", "@x"})
	cloudOnly(env, "example-cloud")
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := env.Store.Get("example-cloud-token"); err == nil {
		t.Fatal("stored a credential with no usable email")
	}
	for _, want := range []string{"skipped", "no usable email after three tries", "does not look like an email address"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
}

func TestAnEmptyEmailSkipsWithoutAskingForTheToken(t *testing.T) {
	env, out := setupEnv(t, nil, []string{""})
	cloudOnly(env, "example-cloud")
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "0 stored, 0 kept, 1 skipped.") {
		t.Fatalf("not skipped:\n%s", out)
	}
}

func TestForceKeepsTheStoredAccount(t *testing.T) {
	env, _ := setupEnv(t, []string{"new-tok"}, nil)
	cloudOnly(env, "example-cloud")
	if err := env.Store.Put("example-cloud-token", transport.Credential{Token: "old", Account: "kept@example.invalid"}); err != nil {
		t.Fatal(err)
	}
	if err := runAuthSetup(env, Spec{}, flagsFor(t, map[string]any{"force": true}), nil); err != nil {
		t.Fatal(err)
	}
	c, _ := env.Store.Get("example-cloud-token")
	if c.Account != "kept@example.invalid" || c.Token != "new-tok" {
		t.Fatalf("got %+v", c)
	}
}

func TestASharedCloudKeyIsAskedForOnce(t *testing.T) {
	env, _ := setupEnv(t, []string{"cloud-tok"}, []string{"you@example.invalid"})
	cloudOnly(env, "example-cloud")
	env.Cfg.Catalog.Sources["example-wiki"] = config.Source{
		Name: "example-wiki", Kind: "confluence", Host: "example.atlassian.net",
		Contract: "confluence-cloud", CredentialKey: "example-cloud-token",
	}
	// setupEnv fails the test on a second prompt of either kind.
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
}

func TestAuthAddOnCloudAsksWhenNoAccountFlag(t *testing.T) {
	env, _ := setupEnv(t, []string{"tok"}, []string{"asked@example.invalid"})
	if err := runAuthAdd(env, Spec{}, flagsFor(t, nil), []string{"example-cloud"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := env.Store.Get("example-cloud-token"); c.Account != "asked@example.invalid" {
		t.Fatalf("got %+v", c)
	}

	env, _ = setupEnv(t, []string{"tok"}, nil)
	if err := runAuthAdd(env, Spec{}, flagsFor(t, map[string]any{"account": "given@example.invalid"}), []string{"example-cloud"}); err != nil {
		t.Fatal(err)
	}
	if c, _ := env.Store.Get("example-cloud-token"); c.Account != "given@example.invalid" {
		t.Fatalf("got %+v", c)
	}
}

// A mistyped email surfaces as a 401, and the natural next step is
// `auth setup --force` -- which keeps the stored email. So it says which one
// it kept and how to change it, or the bad one survives every retry unseen.
func TestForceSaysWhichAccountItKept(t *testing.T) {
	env, out := setupEnv(t, []string{"new-tok"}, nil)
	cloudOnly(env, "example-cloud")
	if err := env.Store.Put("example-cloud-token", transport.Credential{Token: "old", Account: "typo@example.invalid"}); err != nil {
		t.Fatal(err)
	}
	if err := runAuthSetup(env, Spec{}, flagsFor(t, map[string]any{"force": true}), nil); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"account typo@example.invalid", "antler auth add example-cloud --account"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
}

// The email question has to come under the header naming the credential and
// where its token is issued; on its own it is a question about nothing.
func TestTheHeaderComesBeforeTheEmailQuestion(t *testing.T) {
	for _, run := range []func(*Env) error{
		func(env *Env) error { return runAuthSetup(env, Spec{}, flagsFor(t, nil), nil) },
		func(env *Env) error { return runAuthAdd(env, Spec{}, flagsFor(t, nil), []string{"example-cloud"}) },
	} {
		env, out := setupEnv(t, []string{"tok"}, nil)
		cloudOnly(env, "example-cloud")
		env.readLineForTest = func(string) (string, error) {
			if !strings.Contains(out.String(), "example-cloud (jira)") {
				t.Fatalf("email asked before the header:\n%s", out)
			}
			return "you@example.invalid", nil
		}
		if err := run(env); err != nil {
			t.Fatal(err)
		}
		if n := strings.Count(out.String(), "example-cloud (jira)"); n != 1 {
			t.Fatalf("header printed %d times:\n%s", n, out)
		}
	}
}

// Ctrl-D stops the run; it must not read like Enter's "skipped, nothing
// entered", and it says that what was stored before it stays stored.
func TestClosingTheInputSaysTheRunStopped(t *testing.T) {
	env, out := setupEnv(t, []string{"code-tok"}, nil)
	delete(env.Cfg.Catalog.Sources, "example-cloud")
	secrets := env.readSecretForTest
	calls := 0
	env.readSecretForTest = func(p string) (string, error) {
		calls++
		if calls == 2 {
			return "", fmt.Errorf("input closed: %w", io.EOF)
		}
		return secrets(p)
	}
	err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil)
	if err == nil || !strings.Contains(err.Error(), "input closed; stopped after 1 stored") {
		t.Fatalf("got %v", err)
	}
	if strings.Contains(err.Error(), "nothing was entered") || strings.Contains(out.String(), "example-issues skipped") {
		t.Fatalf("Ctrl-D read like a skip: %v\n%s", err, out)
	}
}

func TestAJenkinsCredentialAsksForTheUserIdAndTakesAUUID(t *testing.T) {
	env, out := setupEnv(t, nil, []string{" 0b1c2d3e-aaaa-bbbb-cccc-0123456789ab "})
	env.Cfg.Catalog.Sources["example-jenkins"] = config.Source{
		Name: "example-jenkins", Kind: "jenkins", Host: "ci.example.invalid",
		Contract: "jenkins-v2", CredentialKey: "example-jenkins-token",
	}
	cloudOnly(env, "example-jenkins")
	var asked string
	line := env.readLineForTest
	env.readLineForTest = func(p string) (string, error) { asked = p; return line(p) }
	env.readSecretForTest = func(string) (string, error) { return "jk-tok", nil }
	if err := runAuthSetup(env, Spec{}, flagsFor(t, nil), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asked, "Jenkins user id") || strings.Contains(asked, "email") {
		t.Errorf("prompt = %q", asked)
	}
	c, err := env.Store.Get("example-jenkins-token")
	if err != nil || c.Account != "0b1c2d3e-aaaa-bbbb-cccc-0123456789ab" || c.Token != "jk-tok" {
		t.Fatalf("got %+v, %v\n%s", c, err, out)
	}
	if !strings.Contains(out.String(), "/me/security") || strings.Contains(out.String(), "--account <email>") {
		t.Errorf("hints not worded for Jenkins:\n%s", out)
	}
}

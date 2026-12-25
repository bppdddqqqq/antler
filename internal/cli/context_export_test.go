package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/bppdddqqqq/antler/internal/secret"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transfer"
)

func exportEnv(t *testing.T, forFlag string, store secret.Store) (*Env, *bytes.Buffer) {
	t.Helper()
	t.Chdir(cliMainlineClone(t))
	cfg, err := config.Assemble(config.ResolveInput{For: forFlag})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ResolutionErr != nil {
		t.Fatal(cfg.ResolutionErr)
	}
	var out bytes.Buffer
	return &Env{Cfg: cfg, Opts: &Options{}, Stdout: &out, Stderr: &out, Store: store, StdinIsTTY: true}, &out
}

// The file is what antler context shows: every organisation the project
// binds, primary first, or only the one --for narrows to.
func TestContextExportCarriesWhatContextShows(t *testing.T) {
	inhouse := transfer.Organisation{Name: "inhouse", Repositories: []string{"inhouse/app", "inhouse/lib"}, Projects: []string{"inhouse/app", "inhouse/lib"}}
	public := transfer.Organisation{Name: "public", Repositories: []string{"public/antler", "public/site"}, Projects: []string{"public/antler", "public/site"}}
	for name, c := range map[string]struct {
		forFlag string
		orgs    []transfer.Organisation
		tokens  map[string]string
	}{
		"the project":              {"", []transfer.Organisation{inhouse, public}, map[string]string{"https://gitlab.inhouse.example": "pat.sample", "https://api.github.public.example": "pat.other"}},
		"one of its organisations": {"public", []transfer.Organisation{public}, map[string]string{"https://api.github.public.example": "pat.other"}},
	} {
		t.Run(name, func(t *testing.T) {
			env, out := exportEnv(t, c.forFlag, secret.Fake{"inhouse-gitlab-pat": "pat.sample", "public-github-pat": "pat.other", "unrelated": "pat.unrelated"})
			path := filepath.Join(t.TempDir(), "widgets.antler")
			if err := contextExport(env, path); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			f, err := transfer.Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(f.Organisations, c.orgs) {
				t.Errorf("organisations %+v", f.Organisations)
			}
			tokens := map[string]string{}
			for _, k := range f.Credentials {
				tokens[k.Host] = k.Token
			}
			if !reflect.DeepEqual(tokens, c.tokens) || strings.Contains(string(raw), "pat.unrelated") {
				t.Error("the file does not hold exactly these organisations' tokens, each bound to its host")
			}
			if strings.Contains(out.String(), "pat.") {
				t.Error("a token was printed")
			}
			if !strings.Contains(out.String(), "NOT encrypted") {
				t.Errorf("the output does not say the file is unencrypted: %s", out)
			}
			if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
				t.Errorf("mode %v", info.Mode())
			}
		})
	}
}

func TestContextExportNeverWritesWithoutAPersonATokenOrANewFile(t *testing.T) {
	has := secret.Fake{"inhouse-gitlab-pat": "pat.sample"}
	for name, c := range map[string]struct {
		store secret.Store
		tty   bool
		there bool
		want  string
	}{
		"no terminal": {has, false, false, "only a person at a terminal"},
		"no token":    {secret.Fake{}, true, false, "no token is stored"},
		"file exists": {has, true, true, "exists"},
	} {
		t.Run(name, func(t *testing.T) {
			env, _ := exportEnv(t, "", c.store)
			env.StdinIsTTY = c.tty
			path := filepath.Join(t.TempDir(), "phone.json")
			if c.there {
				writeTestFile(t, path, "mine")
			}
			err := contextExport(env, path)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v", err)
			}
			raw, _ := os.ReadFile(path)
			if c.there && string(raw) != "mine" || !c.there && raw != nil {
				t.Error("a refused export touched the file")
			}
		})
	}
}

// The whole command, as an agent would run it: refused, and nothing written.
func TestContextExportIsRefusedFromAShellWithNoTerminal(t *testing.T) {
	t.Chdir(cliMainlineClone(t))
	path := filepath.Join(t.TempDir(), "phone.json")
	for _, argv := range [][]string{{"context", "--export", path}, {"context", "--json", "--export", path}, {"context", "--list", "--export", path}} {
		if _, stderr, code := runAntler(t, argv...); code == 0 {
			t.Errorf("%v succeeded: %s", argv, stderr)
		}
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("%v wrote the file", argv)
		}
	}
}

package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/bppdddqqqq/antler/internal/secret"
	pkgclient "github.com/bppdddqqqq/antler/pkg/client"
	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/bppdddqqqq/antler/pkg/transfer"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// contextExport writes what antler context shows -- the project's
// organisations, their servers and repositories -- with the tokens in the
// clear, to a file another device opens (pkg/transfer).
//
// It is the one place antler writes a credential unencrypted, and it is that
// on purpose: a transfer should need nothing typed on the other side, and
// keeping the file safe on the way is the person's to do. What is kept is that
// only a person can ask for it. It refuses without a terminal, so an agent
// cannot turn the vault into a file it can read; it never prints a token; and
// it takes only the tokens this project uses, never the whole vault.
func contextExport(env *Env, path string) error {
	if !env.StdinIsTTY {
		return errors.New("context --export writes tokens unencrypted, so only a person at a terminal may run it")
	}
	// Every bound organisation, or the one --for narrowed to. Declared, so one
	// that does not resolve is said rather than dropped unsaid.
	r := env.Cfg.Resolution
	names := contextDeclared(r)
	if r.Narrowed {
		names = []string{r.Org}
	}
	f := transfer.File{Version: transfer.Version, Project: r.Project}
	var sources []config.Source
	var notes []string
	for _, o := range names {
		c := env.Cfg
		if o != r.Org {
			bound, err := env.Cfg.ForBound(o)
			if err == nil {
				err = bound.ResolutionErr
			}
			if err != nil {
				notes = append(notes, fmt.Sprintf("%s does not resolve, so it is not in it", config.ShowValue(o)))
				continue
			}
			c = bound
		}
		scoped := *env
		scoped.Cfg = c
		f.Organisations = append(f.Organisations, transfer.Organisation{Name: o, Repositories: exportRepositories(&scoped), Projects: exportProjects(&scoped)})
		for _, role := range config.AllRoles {
			if s, ok := c.Resolution.Roles[role]; ok {
				sources = append(sources, s)
			}
		}
	}
	var err error
	if f.Profiles, err = exportProfiles(env.Cfg.Catalog, f.Organisations, sources); err != nil {
		return err
	}
	store, seen := secret.Credentials(env.Store), map[string]bool{}
	var held []string
	for _, s := range sources {
		if s.CredentialKey == "" || seen[s.CredentialKey] {
			continue
		}
		seen[s.CredentialKey] = true
		cred, err := store.Credential(s.CredentialKey, transport.Origin(s.Host))
		if err != nil {
			notes = append(notes, fmt.Sprintf("no usable token for %s, so that one is not in it", config.ShowValue(s.Name)))
			continue
		}
		f.Credentials = append(f.Credentials, transfer.Credential{
			Key: s.CredentialKey, Host: cred.Host, Account: cred.Account, Kind: cred.Kind, Token: cred.Token})
		held = append(held, s.Name)
	}
	if len(held) == 0 {
		return fmt.Errorf("no token is stored for %s, so there is nothing to transfer; store one with antler auth setup", config.ShowValue(r.Org))
	}
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	// Read back as the other device will, so a file it would refuse is never
	// left behind with tokens in it.
	if _, err := transfer.Parse(raw); err != nil {
		return err
	}
	// O_EXCL: a file already there may be readable by others, or be a link.
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = out.Write(append(raw, '\n'))
	if err = errors.Join(err, out.Close()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	fmt.Fprintf(env.Stdout, "\nwrote %s\n", config.ShowValue(path))
	for _, o := range f.Organisations {
		fmt.Fprintf(env.Stdout, "  %s: %s\n", config.ShowValue(o.Name), config.ShowValue(orNone(strings.Join(o.Repositories, ", "), "no repositories configured")))
	}
	fmt.Fprintf(env.Stdout, "  tokens for %s\n", config.ShowValue(strings.Join(held, ", ")))
	for _, n := range notes {
		fmt.Fprintf(env.Stdout, "  %s\n", n)
	}
	fmt.Fprintf(env.Stdout, "  the tokens are NOT encrypted: anyone with this file can use them. Delete it once it is imported.\n")
	return nil
}

func orNone(s, none string) string {
	if s == "" {
		return none
	}
	return s
}

// exportRepositories is the code host's configured list, a Bitbucket slug
// carrying its project so the other side needs no second setting.
func exportRepositories(env *Env) []string {
	repos := []string{}
	if _, ok := env.Cfg.Resolution.Roles[config.RoleCode]; !ok {
		return repos
	}
	section := env.settingSection(config.RoleCode)
	project := env.Cfg.Eff.String(section, "project")
	for _, r := range env.Cfg.Eff.Strings(section, "repos") {
		if section == "bitbucket" && project != "" && !strings.Contains(r, "/") {
			r = project + "/" + r
		}
		repos = append(repos, r)
	}
	return repos
}

// exportProjects is what a listing of issues naming no project covers.
func exportProjects(env *Env) []string {
	s, ok := env.Cfg.Resolution.Roles[config.RoleIssues]
	if !ok {
		return nil
	}
	if s.Kind != "jira" {
		return pkgclient.Projects(env.Cfg.Eff, s)
	}
	return env.jiraProjects("")
}

// exportProfiles is every document the organisations are made of: their own,
// the ones they extend, and the ones declaring their sources.
func exportProfiles(c *config.Catalog, orgs []transfer.Organisation, sources []config.Source) ([]json.RawMessage, error) {
	var names []string
	for _, o := range orgs {
		names = append(append(names, o.Name), c.Organisations[o.Name].Lineage...)
	}
	var out []json.RawMessage
	for _, d := range c.Docs {
		needed := slices.ContainsFunc(names, func(o string) bool { _, ok := d.Organisations[o]; return ok }) ||
			slices.ContainsFunc(sources, func(s config.Source) bool { _, ok := d.Sources[s.Name]; return ok })
		if !needed || d.Unloaded {
			continue
		}
		raw, err := os.ReadFile(d.Origin)
		if err != nil {
			return nil, err
		}
		out = append(out, raw)
	}
	return out, nil
}

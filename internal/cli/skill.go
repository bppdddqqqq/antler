// `antler skill emit` writes an organisation's SKILL.md from its profile.
//
// The organisation tier is facts -- hosts, credential services, project keys,
// repositories, what must never reach a shared server -- and every one of them
// is already in the profile. Writing them twice is how they drift, and a
// drifted organisation skill is worse than none: an agent reads a host that
// moved six months ago and reports a VPN problem.
//
// The tool tier (`skills/antler/`) and the process tiers stay HAND-WRITTEN, which
// is the other half of the same decision. A process copied per organisation is
// a process that drifts, and standardising it was the whole point of splitting
// the skills in the first place. See D7.
package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/bppdddqqqq/antler/pkg/config"
	"github.com/spf13/cobra"
)

func skillRegistration() registration {
	return groupRegistration("skill", "generate the organisation-tier skill from a profile")
}

func skillEmitRegistration() registration {
	blurb := "write an organisation's SKILL.md from its profile"
	return registration{
		spec: Spec{
			Name: "emit",
			Flags: []Flag{
				{Long: "--org", Kind: String, Help: "organisation to describe (default: the resolved one)"},
				{Long: "--output", Short: "-o", Kind: String, Help: "write to a file instead of stdout"},
			},
		},
		help: blurb,
		// Local, and only with -o: without it this prints and changes nothing.
		// Scoped like `fields export` for the same reason -- a consumer that
		// gates local writes may reasonably want to gate a file being written
		// under skills/, which changes what every later agent reads.
		writes:         scopeLocal,
		writesOnlyWith: "--output",
		group:          "skill",
		build: func(env *Env, spec Spec) *cobra.Command {
			return newSubcommand(env, spec, blurb, runSkillEmit)
		},
	}
}

func runSkillEmit(env *Env, spec Spec, flags flagLookup, args []string) error {
	// With no profile at all there is nothing to describe, named or not,
	// and the way out is the one every other command gives.
	if noProfiles(env.Cfg) {
		return resolutionFailure(env.Cfg)
	}
	org := flags.String("org")
	if org == "" {
		if env.Cfg.Resolution == nil {
			return fmt.Errorf("no organisation was named and none resolved.\n" +
				"  name one with:  antler skill emit --org <name>")
		}
		org = env.Cfg.Resolution.Org
	}
	if env.Cfg.Catalog == nil {
		return fmt.Errorf("no profiles were discovered, so there is nothing to describe")
	}
	o, ok := env.Cfg.Catalog.Organisations[org]
	if !ok {
		var names []string
		for n := range env.Cfg.Catalog.Organisations {
			names = append(names, n)
		}
		sort.Strings(names)
		return fmt.Errorf("no organisation %q was discovered.\n  known: %s", org, strings.Join(names, ", "))
	}
	doc := emitOrgSkill(env.Cfg.Catalog, org, o)

	out := flags.String("output")
	if out == "" {
		fmt.Fprint(env.Stdout, doc)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, []byte(doc), 0o644); err != nil {
		return err
	}
	fmt.Fprintf(env.Stdout, "wrote %s\n", out)
	// The boundary scanner reads every file under skills/, and this document
	// is nothing BUT organisation values: its place is the organisation's own
	// plugin (#167). Say so now rather than leaving somebody to decode the
	// scanner's failure on the next test run.
	if slash := filepath.ToSlash(out); strings.Contains(slash, "skills/") && !inOrganisationTier(slash) {
		fmt.Fprintf(env.Stderr,
			"note: an organisation skill lives under plugins/org-%s/skills/;\n"+
				"      anywhere else under skills/ the boundary scanner reports every host and key in it.\n",
			org)
	}
	return nil
}

// inOrganisationTier reports whether a slash-separated path is inside some
// plugins/org-<name>/skills/ directory, wherever that tree is rooted.
func inOrganisationTier(slash string) bool {
	parts := strings.Split(slash, "/")
	for i := 0; i+2 < len(parts); i++ {
		if parts[i] == "plugins" && strings.HasPrefix(parts[i+1], "org-") && parts[i+2] == "skills" {
			return true
		}
	}
	return false
}

// emitOrgSkill renders the document. Separated from the command so a test can
// grade the text without a filesystem.
func emitOrgSkill(cat *config.Catalog, org string, o config.Organisation) string {
	var b strings.Builder

	// Roles in a fixed order: Go randomises map iteration, and this reaches a
	// file somebody diffs.
	type row struct{ role, kind, host, key string }
	var rows []row
	for _, role := range config.AllRoles {
		name, ok := o.Roles[role]
		if !ok {
			continue
		}
		s, ok := cat.Sources[name]
		if !ok {
			continue
		}
		rows = append(rows, row{string(role), s.Kind, s.Host, s.CredentialKey})
	}

	var kinds []string
	seen := map[string]bool{}
	for _, r := range rows {
		if !seen[r.kind] {
			seen[r.kind] = true
			kinds = append(kinds, r.kind)
		}
	}

	fmt.Fprintf(&b, "---\nname: org-%s\ndescription: %s\n---\n\n", org, orgDescription(org, kinds))
	fmt.Fprintf(&b, "# %s — the facts\n\n", org)
	b.WriteString("This is the **organisation tier**: what is true of this place. How the tool\n" +
		"works is `skills/antler/`; how this team reviews, responds and verifies is in the\n" +
		"process skills. Nothing here explains a method — only a fact you could not guess.\n\n")
	b.WriteString("**Generated by `antler skill emit`.** Edit the profile, not this file: every\n" +
		"host, credential service, project key and repository below is read from it, and\n" +
		"a hand-edit here is a fact that drifts from the one the tool actually uses.\n\n")

	b.WriteString("## The systems\n\n| Role | Kind | Host | Credential |\n|---|---|---|---|\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "| %s | %s | `%s` | `%s` |\n", r.role, r.kind, r.host, r.key)
	}
	b.WriteString("\n`antler context` prints which of these resolved and why; `antler context --list`\n" +
		"shows every source and the file it came from.\n\n")

	b.WriteString("## Keys, projects and repositories\n\n")
	defaults := decodeDefaults(o)
	wrote := false
	for _, kind := range kinds {
		section := defaults[kind]
		if p, _ := section["project"].(string); p != "" {
			fmt.Fprintf(&b, "- **%s project**: `%s`\n", kind, p)
			wrote = true
		}
		if repos := stringsOf(section["repos"]); len(repos) > 0 {
			fmt.Fprintf(&b, "- **%s repositories**: %s\n", kind, backticked(repos))
			wrote = true
		}
	}
	if len(o.AlwaysShowFields) > 0 {
		fmt.Fprintf(&b, "- **always shown on an issue**: %s\n", backticked(o.AlwaysShowFields))
		wrote = true
	}
	if !wrote {
		b.WriteString("This organisation declares no default project or repositories.\n")
	}

	var projects []string
	for name, p := range cat.Projects {
		if p.Organisation == org {
			projects = append(projects, name)
		}
	}
	sort.Strings(projects)
	if len(projects) > 0 {
		b.WriteString("\n### Checkouts\n\n")
		for _, name := range projects {
			p := cat.Projects[name]
			fmt.Fprintf(&b, "- `%s` — %s\n", name, strings.Join(p.Roots, ", "))
		}
	}

	b.WriteString("\n## What must never reach a shared server\n\n")
	b.WriteString("This toolchain is internal. Never reference, mention, link or commit it from\n" +
		"a repository, ticket or pull request belonging to this organisation — that\n" +
		"includes commit messages, PR titles and descriptions, and code comments.\n\n" +
		"Never copy ticket or wiki text into a work repository.\n\n")

	b.WriteString("## The other skills for this organisation\n\n")
	b.WriteString("Generated from the profile, this file carries facts only. Anything that is a\n" +
		"method — how to branch, how to review, how to verify — lives in a process skill\n" +
		"and is deliberately NOT duplicated per organisation: a process copied per\n" +
		"organisation is a process that drifts.\n")
	return b.String()
}

// decodeDefaults reads the organisation's defaults, plus any overlay a later
// profile added. Raw JSON rather than a typed accessor because `antler config`
// prints this verbatim and decoding to a map would sort it -- so the shape is
// read here rather than being changed for one caller's convenience.
func decodeDefaults(o config.Organisation) map[string]map[string]any {
	out := map[string]map[string]any{}
	merge := func(raw json.RawMessage) {
		if len(raw) == 0 {
			return
		}
		var d map[string]map[string]any
		if err := json.Unmarshal(raw, &d); err != nil {
			return
		}
		for section, kv := range d {
			if out[section] == nil {
				out[section] = map[string]any{}
			}
			for k, v := range kv {
				out[section][k] = v
			}
		}
	}
	merge(o.Defaults)
	for _, ov := range o.Overlays {
		merge(ov)
	}
	return out
}

func stringsOf(v any) []string {
	items, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if s, ok := it.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// orgDescription is the frontmatter line an agent matches on. It names the
// organisation and its systems, because that is what a request mentions.
func orgDescription(org string, kinds []string) string {
	return fmt.Sprintf(
		"The %s facts the generic tooling and process skills cannot know - which %s instances exist, "+
			"their credential services, the project keys and repositories in scope, and what must never "+
			"reach a commit or a shared server. Use before the first read or write against a %s system, "+
			"and whenever `antler context` resolves to the %s organisation.",
		org, strings.Join(kinds, ", "), org, org)
}

func backticked(v []string) string {
	out := make([]string, len(v))
	for i, s := range v {
		out[i] = "`" + s + "`"
	}
	return strings.Join(out, ", ")
}

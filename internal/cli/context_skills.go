package cli

import (
	"errors"
	"fmt"
	"slices"

	"github.com/bppdddqqqq/antler/pkg/config"
)

// projectSkillJSON is one skill plugin install.sh enables in a project's
// clones, and the marketplace -- the installed pack -- it comes from.
type projectSkillJSON struct {
	Plugin      string `json:"plugin"`
	Marketplace string `json:"marketplace"`
}

// projectSkills is which of a project's declared skills may be enabled in its
// clones, each with the pack it comes from, and a warning for each that may
// not (follow-up ruling 17). A skill comes only from an installed pack that
// ships the plugin AND declares the project's primary organisation: that pack
// reached this machine through pack add's gate, which listed the plugin, and
// an organisation's own pack is the one entitled to say what loads in its
// clones. At most one pack can qualify -- the owner rule below, and two packs
// may not declare one name -- so there is no choice to make. Never nil, so
// --json says [].
//
// The project config must be the person's own or that same pack's. A pack's
// project config may name any installed organisation as its primary, so
// without this a second pack could aim the primary's pack's skill at roots
// the second pack chose (fix round 1).
func projectSkills(cat *config.Catalog, name string, p config.Project, packs []packRow) ([]projectSkillJSON, []string) {
	out := []projectSkillJSON{}
	var warnings []string
	owner := config.ProjectPackOf(p.Origin)
	not := func(s, why string, a ...any) {
		warnings = append(warnings, fmt.Sprintf("project %s: skill plugin %s is not enabled: ", config.ShowValue(name), config.ShowValue(s))+fmt.Sprintf(why, a...))
	}
	// Defence in depth: install.sh enables no organisation plugin in the
	// clones of an organisation that does not resolve, and a project's own
	// skills must not load where its primary's do not. The scripts read this
	// list and nothing else, so it says so itself. Only an organisation that
	// is declared and cannot be built is caught here: one nobody declares is
	// declared by no pack either, so the loop below already names no pack
	// for it, and says that.
	var broken *config.UnresolvableError
	if err := cat.Resolvable(p.Organisation); errors.As(err, &broken) {
		for _, s := range p.Skills {
			not(s, "%s", err)
		}
		return out, warnings
	}
	for _, s := range p.Skills {
		from, elsewhere := "", ""
		var unreadable []string
		for _, r := range packs {
			if r.Error != "" && (cat.PackDeclares(r.Name, p.Organisation) || !packLoaded(cat, r.Name)) {
				unreadable = append(unreadable, r.Name)
			}
			if !packQualifies(r) || !slices.Contains(r.Plugins, s) || !cat.PackDeclares(r.Name, p.Organisation) {
				continue
			}
			if owner != "" && owner != r.Name {
				if elsewhere == "" {
					elsewhere = r.Name
				}
				continue
			}
			from = r.Marketplace
			break
		}
		switch {
		case from != "":
			out = append(out, projectSkillJSON{Plugin: s, Marketplace: from})
		case elsewhere != "":
			not(s, "pack %s provides it, but the project is defined by pack %s, and a pack's skill loads only in a project that pack or you define",
				config.ShowValue(elsewhere), config.ShowValue(owner))
		case len(unreadable) > 0:
			noun := "pack"
			if len(unreadable) > 1 {
				noun = "packs"
			}
			not(s, "%s %s cannot be read now (antler pack list says why), and nothing else declaring organisation %s provides it",
				noun, shownList(unreadable), config.ShowValue(p.Organisation))
		default:
			not(s, "no installed pack declaring organisation %s provides it", config.ShowValue(p.Organisation))
		}
	}
	return out, warnings
}

// packQualifies is whether a pack row may supply a skill at all: an
// installed pack, read whole, with a marketplace. A path directory came
// through no gate, and a broken or interrupted pack is not what the gate
// listed.
func packQualifies(r packRow) bool {
	return (r.Source == "git" || r.Source == "file") && r.Error == "" && r.Marketplace != ""
}

// packLoaded is whether any document the catalog read came from pack. One
// that contributed nothing -- interrupted, or skipped -- might be the
// primary's, which nothing else can say.
func packLoaded(cat *config.Catalog, pack string) bool {
	for _, d := range cat.Docs {
		if config.PackOf(d.Origin) == pack {
			return true
		}
	}
	return false
}

// shownSkills is a project line's "skills" list as plugin@marketplace, the
// way Claude Code names an installed plugin.
func shownSkills(skills []projectSkillJSON) string {
	ids := make([]string, len(skills))
	for i, k := range skills {
		ids[i] = k.Plugin + "@" + k.Marketplace
	}
	return shownList(ids)
}

// alsoEnabled is the part of a project's "also" whose organisation plugins
// may be enabled in its clones, and a warning for each that may not (fix
// round 2). A pack's project may bind another pack's organisation, for
// reads; but an organisation's own pack decides what loads in its clones, so
// only one the project's own pack declares is enabled there. The person's
// own project config binds what they chose. Never nil, so --json says [].
func alsoEnabled(cat *config.Catalog, name string, p config.Project) ([]string, []string) {
	out := []string{}
	var warnings []string
	owner := config.ProjectPackOf(p.Origin)
	for _, o := range p.Also {
		if owner == "" || cat.PackDeclares(owner, o) {
			out = append(out, o)
			continue
		}
		warnings = append(warnings, fmt.Sprintf("project %s binds organisation %s, which its pack %s does not declare; "+
			"it is read for the project, but ./install.sh enables none of its plugins in the project's clones: an organisation's own pack decides what loads in its clones",
			config.ShowValue(name), config.ShowValue(o), config.ShowValue(owner)))
	}
	return out, warnings
}

// crossPack is each organisation plugin from outside org's pack on org's
// lineage that install.sh enables in org's clones (task 9b), nearest first:
// another installed pack's, or the checkout's for an ancestor no pack
// declares -- the same answer orgPlugin gives each ancestor. Never nil, so
// --json says [].
func crossPack(cat *config.Catalog, org string, packs []packRow) []crossPackJSON {
	out := []crossPackJSON{}
	ships := func(p, o string) bool { return shippingRow(packs, p, o) != nil }
	for _, x := range cat.Crossings(org, cat.DeclaringPack, ships) {
		out = append(out, crossPackJSON{Plugin: "org-" + x.Org, Pack: x.Pack, Source: x.Source, Through: x.Child, Extends: x.Parent, ThroughPack: x.From})
	}
	return out
}

// shippingRow is the row of pack p when it may supply org-<org> to the
// scripts -- it qualifies and lists the plugin -- and nil otherwise.
func shippingRow(packs []packRow, p, org string) *packRow {
	for i, r := range packs {
		if r.Name == p && packQualifies(r) && slices.Contains(r.Plugins, "org-"+org) {
			return &packs[i]
		}
	}
	return nil
}

// orgPluginFromPack is organisations[].plugin for a pack's organisation
// whose pack ships its plugin.
type orgPluginFromPack struct {
	Marketplace string `json:"marketplace"`
}

// orgPluginFromCheckout is organisations[].plugin for an organisation no
// pack declares: its plugin, if any, is the checkout's plugins/org-<org>.
const orgPluginFromCheckout = "checkout"

// orgPlugin is where install.sh and doctor.sh take org-<org> from (final fix
// wave I1): {marketplace} of the pack declaring org when that pack ships it,
// "checkout" only when no pack declares org, and nil -- no plugin at all --
// for a pack's organisation whose pack ships none or cannot be read now.
// The scripts used to fall back to the checkout's plugins/org-<org> whoever
// declared org, so a pack declaring a checkout organisation's name, or
// extending one a pack ships nothing for, had the checkout's confidential
// skills load in roots the pack chose with nothing said. This answer is the
// whole decision; the scripts never work it out again.
func orgPlugin(cat *config.Catalog, org string, packs []packRow) any {
	p := cat.DeclaringPack(org)
	if p == "" {
		return orgPluginFromCheckout
	}
	if r := shippingRow(packs, p, org); r != nil {
		return orgPluginFromPack{Marketplace: r.Marketplace}
	}
	return nil
}

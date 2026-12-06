package config

import (
	"os"
	"path/filepath"
	"strings"
)

// Crossing is one ancestor's organisation plugin, from outside a pack, that
// an organisation of that pack reaches through an extends leaving it (task
// 9b). install.sh enables every ancestor's plugin in an organisation's
// clones, so a pack organisation extending an organisation it does not
// declare makes that organisation's plugin load in roots the pack chose:
// another pack's, or -- for an organisation no pack declares, whose plugin is
// the checkout's plugins/org-<o> (organisations[].plugin "checkout") -- the
// plugin of an organisation the person's own profiles or
// $ANTLER_PROFILE_PATH declare. That stays legal -- a team pack extending a
// company pack still gets the company's skills -- but it is said: by pack
// add and pack update's gate, and by doctor.sh.
type Crossing struct {
	Org string // the ancestor; its plugin is org-<Org>
	// Pack is the pack declaring the ancestor, which ships that plugin; ""
	// when no pack declares it, and Source says where it is declared.
	Pack string
	// Source is CrossingFromPack, CrossingFromProfiles (the person's
	// profiles directory, where install.sh imports a checkout's profiles)
	// or CrossingFromProfilePath (anywhere else: $ANTLER_PROFILE_PATH).
	Source string
	From   string // the pack declaring the organisation whose lineage this is
	Child  string // the organisation whose extends leaves From
	Parent string // the organisation Child extends
}

// Where a crossed ancestor is declared.
const (
	CrossingFromPack        = "pack"
	CrossingFromProfiles    = "profiles"
	CrossingFromProfilePath = "profile-path"
)

// Crossings is each organisation plugin on org's lineage that comes from
// outside org's own pack, nearest first. packOf names the pack declaring an
// organisation, "" for none (Catalog.DeclaringPack); ships is whether a pack
// ships org-<organisation>, asked only of a pack. An ancestor another pack
// declares crosses only when that pack ships its plugin: the scripts never
// take the checkout's for a pack's organisation (final fix wave I1), so one
// that ships none enables nothing. An ancestor no pack declares is counted
// whatever antler can see: its plugin, if any, is the checkout's, which
// install.sh finds and antler cannot, so the answer errs toward saying more. An organisation no pack declares crosses nothing: the
// person, not a pack, chose its extends. A chain that does not resolve has
// no lineage, so it crosses nothing too, and neither do the scripts enable
// anything for it.
func (c *Catalog) Crossings(org string, packOf func(string) string, ships func(pack, org string) bool) []Crossing {
	from := packOf(org)
	o, ok := c.Organisations[org]
	if from == "" || !ok {
		return nil
	}
	var out []Crossing
	prev, child, parent := org, "", ""
	for _, a := range o.Lineage {
		pa := packOf(a)
		if packOf(prev) == from && pa != from {
			child, parent = prev, a
		}
		switch {
		case pa == from:
		case pa != "":
			if ships(pa, a) {
				out = append(out, Crossing{Org: a, Pack: pa, Source: CrossingFromPack, From: from, Child: child, Parent: parent})
			}
		default:
			out = append(out, Crossing{Org: a, Source: c.declaredIn(a), From: from, Child: child, Parent: parent})
		}
		prev = a
	}
	return out
}

// declaredIn is where a document no pack holds declares org: the person's
// profiles directory, or anywhere else on the search path.
func (c *Catalog) declaredIn(org string) string {
	if dir := UserProfileDir(); dir != "" && filepath.Dir(c.Origin("organisation", org)) == dir {
		return CrossingFromProfiles
	}
	return CrossingFromProfilePath
}

// CrossingSource is a crossing's origin as a sentence says it: "pack <p>",
// "your profiles" or "$ANTLER_PROFILE_PATH", each value shown escaped.
func CrossingSource(x Crossing) string {
	switch x.Source {
	case CrossingFromPack:
		return "pack " + ShowValue(x.Pack)
	case CrossingFromProfiles:
		return "your profiles"
	}
	return "$ANTLER_PROFILE_PATH"
}

// PackShipsOrgPlugin is whether the installed pack named pack carries a
// plugins/org-<org> directory: what pack validation lets only the pack
// declaring org ship, and what install.sh registers under its marketplace.
func PackShipsOrgPlugin(pack, org string) bool {
	root := PacksDir()
	// An organisation name is a profile's text: one that is not a single
	// path element names no plugin directory.
	if root == "" || !isPackName(pack) || org == "" || strings.ContainsAny(org, `/\`) || org == "." || org == ".." {
		return false
	}
	fi, err := os.Stat(filepath.Join(root, pack, "plugins", "org-"+org))
	return err == nil && fi.IsDir()
}

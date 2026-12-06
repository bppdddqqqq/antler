package config

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// narrow is inner -- a resolution inside a project -- acted on by org, one
// of its bound organisations. Project, marker, definition and bound set are
// inner's; the roles are org's.
func (c *Catalog) narrow(inner *Resolution, org string) (*Resolution, error) {
	o, ok := c.Organisations[org]
	if !ok {
		return nil, fmt.Errorf("no organisation named %q.\n%s", org, c.candidates())
	}
	if err := c.Resolvable(org); err != nil {
		return nil, err
	}
	roles, warnings := c.RolesOf(o)
	r := *inner
	// The rule is --for's, not the placement it narrows: `context --json`
	// reports placed only for what the person placed, and a --for run is a
	// choice made for one command.
	r.Org, r.Roles, r.Narrowed, r.Rule = org, roles, true, RuleFor
	r.Reason = fmt.Sprintf("--for flag, within project %q (%s)", inner.Project, inner.Reason)
	r.Warnings = appendNew(append([]string{}, inner.Warnings...), warnings...)
	return &r, nil
}

// appendNew appends each of lines not already in to. RolesOf's warnings and
// the catalog's clashes are already in a resolution's warnings, and a
// narrowing must not say them twice.
func appendNew(to []string, lines ...string) []string {
	have := make(map[string]bool, len(to))
	for _, l := range to {
		have[l] = true
	}
	for _, l := range lines {
		if !have[l] {
			have[l] = true
			to = append(to, l)
		}
	}
	return to
}

// boundBuiltMu guards every Config's boundBuilt: a Config is shared by
// pointer between an Env and its copies, and a mutex field would make every
// by-value copy of Config a vet error.
var boundBuiltMu sync.Mutex

// ForBound is the configuration org acts under in this run's project: the
// person's own config, org's layers, and the project's scoped layers as far
// as the kind rule lets them reach (ruling 5). org == Resolution.Org returns
// c itself.
//
// Each other organisation is built once per Config and the same pointer is
// handed back after, exactly as c itself is for the acting organisation --
// so, like c, what it returns is read and never written. A refusal is not
// remembered: the next ask builds again and says why again.
func (c *Config) ForBound(org string) (*Config, error) {
	if r := c.Resolution; r != nil && org == r.Org {
		return c, nil
	}
	own := boundOwner{cfg: c, res: c.Resolution}
	boundBuiltMu.Lock()
	built, ok := c.boundBuilt[org]
	ok = ok && c.boundFor == own
	boundBuiltMu.Unlock()
	if ok {
		return built, nil
	}
	nc, err := c.buildBound(org)
	if err != nil {
		return nil, err // never remembered: the next ask says why again
	}
	boundBuiltMu.Lock()
	defer boundBuiltMu.Unlock()
	if c.boundFor != own {
		// A copy's or a stale memo is left to whatever it was built for.
		c.boundBuilt, c.boundFor = map[string]*Config{}, own
	}
	if built, ok := c.boundBuilt[org]; ok {
		return built, nil
	}
	c.boundBuilt[org] = nc
	return nc, nil
}

// buildBound is ForBound without the memo.
func (c *Config) buildBound(org string) (*Config, error) {
	r := c.Resolution
	if r == nil {
		if c.ResolutionErr != nil {
			return nil, c.ResolutionErr
		}
		// A nil, nil answer would hand the caller a nil configuration it
		// reads as success.
		return nil, fmt.Errorf("organisation %q cannot be acted on: nothing was resolved", org)
	}
	if org == r.Org {
		return c, nil
	}
	if !r.IsBound(org) {
		scope := fmt.Sprintf("organisation %q", r.Org)
		if r.Project != "" {
			scope = fmt.Sprintf("project %q", r.Project)
		}
		return nil, fmt.Errorf("organisation %q is not bound to %s (it binds %s)", org, scope, strings.Join(showValues(r.Bound), ", "))
	}
	if c.base == nil || c.Catalog == nil {
		// Only Assemble keeps the person's own configuration apart from
		// what was layered over it, and nothing else can be rebuilt.
		return nil, fmt.Errorf("organisation %q cannot be acted on: this configuration was not assembled", org)
	}
	nr, err := c.Catalog.narrow(r, org)
	if err != nil {
		return nil, err
	}
	// Routing is not a --for narrowing: the run keeps its own reason and
	// its own narrowing, and only who acts changes.
	nr.Narrowed, nr.Reason = r.Narrowed, r.Reason
	nc := c.base.copy()
	nc.Catalog = c.Catalog
	// Kept, so the copy can route on in turn -- an --all-orgs block acting
	// as an also organisation reads a watch on the primary's source through
	// it. base is never written: every rebuild copies it first.
	nc.base = c.base
	// As Assemble does, before any layer: the emails are read from the
	// person's own file, and the new roles carry none yet.
	nr.applyAccountEmails(nc.Eff)
	nc.finish(nr)
	return nc, nil
}

// PrimarySource is the source filling role for the project's primary, which
// is not the acting organisation's when --for narrowed this run.
func (c *Config) PrimarySource(role Role) (Source, bool) {
	if c.Resolution == nil || c.Catalog == nil {
		return Source{}, false
	}
	org, ok := c.Catalog.Organisations[c.Resolution.Primary]
	if !ok {
		return Source{}, false
	}
	roles, _ := c.Catalog.RolesOf(org)
	s, ok := roles[role]
	return s, ok
}

// kindSections is raw (a scoped settings layer) with every section the kind
// rule withholds from res.Org removed: a section named for a kind the primary
// fills a role with stays the primary's (ruling 5). For the primary itself,
// and so for every setup with one organisation, raw is returned unchanged.
func (c *Config) kindSections(raw json.RawMessage, res *Resolution) json.RawMessage {
	if len(raw) == 0 || res == nil || res.Org == res.Primary || c.Catalog == nil {
		return raw
	}
	primaryKinds := map[string]bool{}
	if org, ok := c.Catalog.Organisations[res.Primary]; ok {
		roles, _ := c.Catalog.RolesOf(org)
		for _, s := range roles {
			primaryKinds[s.Kind] = true
		}
	}
	order, sections, err := decodeOrderedObject(raw)
	if err != nil {
		return raw // mergeSectionsOver ignores it as it always has
	}
	var keep []string
	for _, k := range order {
		if !primaryKinds[k] {
			keep = append(keep, k)
		}
	}
	if len(keep) == len(order) {
		return raw
	}
	return encodeOrdered(keep, sections)
}

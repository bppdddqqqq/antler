package config

import (
	"fmt"
	"sort"
	"strings"
)

// A credential key may never be claimed by two hosts (D6). The key names one
// secret in the vault, and every source naming it is sent that secret: a
// profile or pack declaring someone else's key at a host of its own would
// have the person's token delivered there on the first read, with nothing
// asked. The same key on the same host is legal -- a Cloud Jira and its
// Confluence share one -- and hosts compare lowercased, since DNS does.

// keyConflict is one extra host for a key: first is the claimant the later
// host is measured against, extra the first claimant at another host.
type keyConflict struct {
	first, extra claimant
}

type claimant struct {
	key, source, host string
	doc               *Document
}

// foldedKey and foldedHost are what two claims are compared by. A host
// folds because DNS does. A key folds because the store behind it may: the
// Windows Credential Manager the legacy per-source items live in matches
// names case-insensitively, so "HOUSE-PAT" can read the secret "house-pat"
// names.
func (c claimant) foldedKey() string  { return strings.ToLower(c.key) }
func (c claimant) foldedHost() string { return strings.ToLower(c.host) }

func (k keyConflict) String() string {
	spelled := ""
	if k.extra.key != k.first.key {
		spelled = fmt.Sprintf(" as %q", k.extra.key)
	}
	return fmt.Sprintf("credential key %q is claimed by source %q at host %s (in %s) and by source %q at host %s (in %s)%s; a token is only ever sent to one host",
		k.first.key, k.first.source, showValue(k.first.host), showValue(k.first.doc.Origin),
		k.extra.source, showValue(k.extra.host), showValue(k.extra.doc.Origin), spelled)
}

// claimsOf is every source in docs naming a credential key, docs in order
// and each document's sources in name order, so anything built from it comes
// out the same on every machine.
func claimsOf(docs []*Document) []claimant {
	var out []claimant
	for _, d := range docs {
		for _, name := range sortedKeys(d.Sources) {
			s := d.Sources[name]
			if s.CredentialKey != "" {
				out = append(out, claimant{key: s.CredentialKey, source: name, host: s.Host, doc: d})
			}
		}
	}
	return out
}

// DeclaresCredentialKey reports whether any source in d names a credential
// key -- whether installing d can send a token anywhere.
func DeclaresCredentialKey(d *Document) bool {
	return len(claimsOf([]*Document{d})) > 0
}

// CredentialKeyConflicts names every credential key that sources in docs
// claim with two different hosts (both compared lowercased), one line per
// extra host, each measured against the key's first claimant.
func CredentialKeyConflicts(docs []*Document) []string {
	type seen struct {
		first claimant
		hosts map[string]bool
	}
	byKey := map[string]*seen{}
	var out []string
	for _, c := range claimsOf(docs) {
		k := byKey[c.foldedKey()]
		if k == nil {
			byKey[c.foldedKey()] = &seen{first: c, hosts: map[string]bool{c.foldedHost(): true}}
			continue
		}
		if k.hosts[c.foldedHost()] {
			continue
		}
		k.hosts[c.foldedHost()] = true
		out = append(out, keyConflict{first: k.first, extra: c}.String())
	}
	return out
}

// ConflictsInvolving names each claim in mine whose host differs from that
// of ANY earlier claimant of its key -- others first, then mine's own in
// order -- one line per differing host. A conflict already present between
// two of others is not this install's to refuse, but a claim of mine landing
// on one side of it still is: it would send the key to a host the other
// side never named. A claimant is matched by its document rather than its
// source name, because mine may legally redeclare a name one of others
// declares.
func ConflictsInvolving(mine, others []*Document) []string {
	ours := map[*Document]bool{}
	for _, d := range mine {
		ours[d] = true
	}
	claims := claimsOf(append(append([]*Document{}, others...), mine...))
	var out []string
	for i, c := range claims {
		if !ours[c.doc] {
			continue
		}
		reported := map[string]bool{c.foldedHost(): true}
		for _, e := range claims[:i] {
			if e.foldedKey() != c.foldedKey() || reported[e.foldedHost()] {
				continue
			}
			reported[e.foldedHost()] = true
			out = append(out, keyConflict{first: e, extra: c}.String())
		}
	}
	return out
}

// HostMove is one credential key that a replacing document sends to a host
// the document it replaces never gave it (ruling 6). From is where the key
// went before -- the source's own old host when it carried the same key,
// else every host the old document gave the key, comma-separated -- and ""
// when the key went nowhere before.
type HostMove struct {
	Source, Key, From, To string
}

// Op is "~" for a key that moves, "+" for one that is new.
func (m HostMove) Op() string {
	if m.From == "" {
		return "+"
	}
	return "~"
}

// Note is the move without its source: "host a -> b  (credential key k
// will be sent to b)".
func (m HostMove) Note() string {
	sent := fmt.Sprintf("(credential key %s will be sent to %s)", showValue(m.Key), showValue(m.To))
	if m.From == "" {
		return fmt.Sprintf("host %s  %s", showValue(m.To), sent)
	}
	return fmt.Sprintf("host %s -> %s  %s", showValue(m.From), showValue(m.To), sent)
}

// String is the line `profile import` and the pack gate print for a move.
func (m HostMove) String() string {
	return fmt.Sprintf("%s source %s  %s", m.Op(), showValue(m.Source), m.Note())
}

// MovedHosts names each credential key new sends to a host old never gave
// it, one move per new source, in source-name order. It is keyed on the
// credential key, not the source name: renaming a source while moving its
// host is the same token going somewhere new, and the credential check
// cannot see it, since the replaced document has left the universe it
// checks against. Keys and hosts fold case, as that check does.
func MovedHosts(old, new *Document) []HostMove {
	oldHosts := map[string]map[string]string{} // folded key -> folded host -> host
	for _, s := range old.Sources {
		if s.CredentialKey == "" {
			continue
		}
		k := strings.ToLower(s.CredentialKey)
		if oldHosts[k] == nil {
			oldHosts[k] = map[string]string{}
		}
		oldHosts[k][strings.ToLower(s.Host)] = s.Host
	}
	said := map[string]bool{}
	var out []HostMove
	for _, name := range sortedKeys(new.Sources) {
		now := new.Sources[name]
		if now.CredentialKey == "" {
			continue
		}
		k, h := strings.ToLower(now.CredentialKey), strings.ToLower(now.Host)
		if _, ok := oldHosts[k][h]; ok || said[k+"\x00"+h] {
			continue
		}
		said[k+"\x00"+h] = true
		var from string
		if was, ok := old.Sources[name]; ok && strings.EqualFold(was.CredentialKey, now.CredentialKey) {
			from = was.Host
		} else {
			hosts := make([]string, 0, len(oldHosts[k]))
			for _, host := range oldHosts[k] {
				hosts = append(hosts, host)
			}
			sort.Strings(hosts)
			from = strings.Join(hosts, ", ")
		}
		out = append(out, HostMove{Source: name, Key: now.CredentialKey, From: from, To: now.Host})
	}
	return out
}

// Package jira wraps the Jira REST calls the read commands make.
package jira

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/bppdddqqqq/antler/internal/cache"
	"github.com/bppdddqqqq/antler/pkg/transport"
)

// FieldCacheTTL is how long the name-to-id map is good for. A day: fields are
// added by an administrator, not by the hour.
const FieldCacheTTL = 24 * time.Hour

type field struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Fields resolves custom fields by name, never by a hardcoded id.
//
// Rail 8: the name-to-id map is cached on disk rather than in memory, because
// one run is one process -- an in-process cache would never hit and every
// `antler issue` would pay for the extra request.
type Fields struct {
	Client    *transport.Client
	Overrides map[string]string // config jira.fields, key lowercased with underscores
	CachePath string            // defaults to the cache dir
	// CacheKey names the source this map belongs to (a profile's source
	// name, e.g. "acme-jira"). A custom field's id is different on every
	// deployment, so once a second Jira source exists, one cache file for
	// both would let a Data Center field map silently answer a Cloud lookup
	// -- a wrong id produces a 400 naming an internal field, not a cache
	// error, so nothing would say so. Left empty, cachePath() keeps the old
	// unkeyed name so a single-source setup is untouched.
	CacheKey string
	Now      func() time.Time // injectable so a test can age the cache

	loaded map[string]string
}

func (f *Fields) cachePath() string {
	if f.CachePath != "" {
		return f.CachePath
	}
	if f.CacheKey != "" {
		return cache.Dir("jira-fields-" + f.CacheKey + ".json")
	}
	return cache.Dir("jira-fields.json")
}

func (f *Fields) now() time.Time {
	if f.Now != nil {
		return f.Now()
	}
	return time.Now()
}

// ID returns a field's id here, or "" when it cannot be resolved.
//
// Rail 7: absent has to stay distinguishable from empty. A field the server does
// not have is not the same as a field with no value, and a caller that conflated
// them would print "(none)" for a typo in a field name.
func (f *Fields) ID(ctx context.Context, name string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" {
		return "", nil
	}
	// A config override wins, so a renamed or duplicated field is fixable in the
	// config rather than in a release.
	if id, ok := f.Overrides[strings.ReplaceAll(key, " ", "_")]; ok && id != "" {
		return id, nil
	}
	if strings.HasPrefix(key, "customfield_") {
		return key, nil
	}
	m, err := f.Map(ctx)
	if err != nil {
		return "", err
	}
	return m[key], nil
}

// Map is the lowercased name to id map, from the cache when it is fresh.
func (f *Fields) Map(ctx context.Context) (map[string]string, error) {
	if f.loaded != nil {
		return f.loaded, nil
	}
	path := f.cachePath()
	if st, err := os.Stat(path); err == nil && f.now().Sub(st.ModTime()) < FieldCacheTTL {
		if raw, err := os.ReadFile(path); err == nil {
			var m map[string]string
			if json.Unmarshal(raw, &m) == nil {
				f.loaded = m
				return m, nil
			}
		}
	}
	var fields []field
	if err := f.Client.JSON(ctx, "/rest/api/2/field", nil, &fields); err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, fl := range fields {
		if fl.ID == "" {
			continue
		}
		m[strings.ToLower(strings.TrimSpace(fl.Name))] = fl.ID
	}
	f.loaded = m
	// An unwritable cache directory must not fail a read command, so every
	// error on this path is dropped on purpose.
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err == nil {
		if raw, err := json.Marshal(m); err == nil {
			_ = os.WriteFile(path, raw, 0o600)
		}
	}
	return m, nil
}

// Resolved is one requested field and the id it resolved to.
type Resolved struct {
	Name string
	ID   string
}

// Resolve maps requested names to ids, deduplicating ids in order and reporting
// the names that resolved to nothing separately -- absent, not empty.
func (f *Fields) Resolve(ctx context.Context, names []string) (found []Resolved, absent []string, err error) {
	seen := map[string]bool{}
	for _, name := range names {
		id, err := f.ID(ctx, name)
		if err != nil {
			return nil, nil, err
		}
		switch {
		case id == "":
			absent = append(absent, name)
		case !seen[id]:
			seen[id] = true
			found = append(found, Resolved{Name: name, ID: id})
		}
	}
	return found, absent, nil
}

// Package cache is the only place this program writes content fetched from a
// server.
//
// Everything here is re-fetchable, so losing the directory costs a round trip
// and nothing else -- which is exactly why none of it lives beside the state
// file. An unwritable cache must never fail a read command.
package cache

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/bppdddqqqq/antler/internal/envvar"
)

// Dir is a path under the cache root: $ANTLER_CACHE, else $XDG_CACHE_HOME, else
// ~/.cache. Nothing is created until something is written.
func Dir(parts ...string) string {
	base := envvar.Get("CACHE")
	if base != "" {
		base = expandHome(base)
	} else if x := os.Getenv("XDG_CACHE_HOME"); x != "" {
		base = x
	} else if home, err := os.UserHomeDir(); err == nil {
		base = filepath.Join(home, ".cache")
	} else {
		base = ".cache"
	}
	return filepath.Join(append([]string{base, "antler"}, parts...)...)
}

func expandHome(p string) string {
	if !strings.HasPrefix(p, "~") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

// Package ref is the entity-ref grammar: <source>:<local>.
//
// An issue's local part is its key: ABC-1 on Jira, #42 on GitHub or GitLab.
// The second is why <source>:#<n> parses as an issue and not as a pull
// request with no repository -- a ref this tool mints for a hash-keyed issue
// has to be one a person can type back.
//
// It knows nothing about configuration. A ref is a string a person can type,
// paste and read back, so this is a grammar rather than a resolution -- which
// is what lets internal/state migrate a key without importing the profile
// layer, and what will let `antler show` and the MCP tools name an entity without
// importing either.
//
// The source is the configured source's own NAME, never its kind. A kind
// cannot say which server answered: an organisation with a Data Centre Jira
// and a Cloud Jira has two sources whose marks would otherwise collide on one
// key, so reading a ticket on one would silently mark the other's.
package ref

import (
	"fmt"
	"strings"
)

// Kind is what the local part names.
type Kind string

const (
	Issue Kind = "issue"
	PR    Kind = "pr"
	MR    Kind = "mr"
	Page  Kind = "page"
)

// Ref is one entity on one source.
type Ref struct {
	Source string
	// Kind decides which sigil String prints, and is the caller's to set:
	// only the caller knows which source it asked.
	Kind Kind
	// Path is the repository or project path for a PR or MR, the space for a
	// page, and empty for an issue.
	Path string
	// ID is the ticket key, the request number, or the page id.
	ID string
}

// String prints the ref with the sigil this kind's vendor uses, so a GitLab
// merge request reads as one to somebody who works on GitLab.
func (r Ref) String() string {
	switch r.Kind {
	case PR:
		return r.Source + ":" + r.Path + "#" + r.ID
	case MR:
		return r.Source + ":" + r.Path + "!" + r.ID
	case Page:
		return r.Source + ":" + r.Path + "/" + r.ID
	default:
		return r.Source + ":" + r.ID
	}
}

// Parse reads a ref.
//
// Both sigils are accepted from any source, because a ref pasted out of a
// GitLab URL has to parse whoever prints it. Which sigil is PRINTED is the
// kind's business, not the parser's.
func Parse(s string) (Ref, error) {
	s = strings.TrimSpace(s)
	source, local, ok := strings.Cut(s, ":")
	if !ok || source == "" || local == "" {
		return Ref{}, fmt.Errorf("%q is not <source>:<local>", s)
	}
	r := Ref{Source: source}

	// The sigil is looked for first because it is the only separator that
	// cannot occur inside a path. That is precisely why a path may hold any
	// number of slashes -- the thing the old three-part split could not do.
	// Two explicit Cuts rather than a loop over a map: a local part holding
	// both sigils is malformed either way, and iteration order should not be
	// what decides which error it gets.
	if path, id, found := strings.Cut(local, "#"); found {
		// A pull request ref always carries its repository, so an empty path
		// before # can only be an issue -- the #<n> a GitHub or GitLab issue
		// key is, and the spelling refs.go's issueRefKey mints for one. The
		// merge-request sigil gets no such reading: a merge request has no
		// single-repository shorthand anywhere in this tool.
		if path == "" && allDigits(id) {
			r.Kind, r.ID = Issue, "#"+id
			return r, nil
		}
		if path == "" || id == "" {
			return Ref{}, fmt.Errorf("%q has nothing on one side of its #", s)
		}
		r.Kind, r.Path, r.ID = PR, path, id
		return r, nil
	}
	if path, id, found := strings.Cut(local, "!"); found {
		if path == "" || id == "" {
			return Ref{}, fmt.Errorf("%q has nothing on one side of its !", s)
		}
		r.Kind, r.Path, r.ID = MR, path, id
		return r, nil
	}

	if i := strings.LastIndex(local, "/"); i >= 0 {
		if i == 0 || i == len(local)-1 {
			return Ref{}, fmt.Errorf("%q is not a ref: a page is <space>/<id>", s)
		}
		r.Kind, r.Path, r.ID = Page, local[:i], local[i+1:]
		return r, nil
	}
	r.Kind, r.ID = Issue, local
	return r, nil
}

// allDigits reports whether s is a non-empty run of ASCII digits.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

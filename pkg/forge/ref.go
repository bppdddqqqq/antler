// Package forge is the boundary between the commands and whatever code host
// answers them.
//
// Nothing in internal/cli builds a request or reads a server's JSON key by
// key. It calls an interface here and gets a domain type back, so adding a
// second host is an adapter rather than a second set of renderers.
package forge

import "strings"

// RepoRef identifies one repository, opaquely.
//
// It is deliberately NOT {Project, Repo}. Bitbucket addresses a repository as
// /projects/{project}/repos/{repo} -- flat, and exactly two levels. GitLab
// addresses /projects/{id} where id is the URL-encoded namespace/path, and
// namespaces nest arbitrarily. Two fixed fields make a GitLab subgroup
// unrepresentable, so the adapter parses and formats, and the CLI carries
// whatever string the user wrote.
type RepoRef struct {
	raw string
}

// ParseRepoRef takes the user's string as written.
func ParseRepoRef(s string) RepoRef { return RepoRef{raw: strings.TrimSpace(s)} }

// String gives it back unchanged, so an error message quotes what was typed.
func (r RepoRef) String() string { return r.raw }

// Segments splits on "/" for an adapter that needs the parts.
func (r RepoRef) Segments() []string {
	if r.raw == "" {
		return nil
	}
	return strings.Split(r.raw, "/")
}

// Slug is the repository's own name: the last segment of the path.
//
// It is what a human column shows when the surrounding context already says
// which project or group -- "repo-one", not "PROJ/repo-one". Defined here
// rather than in a caller because "the last segment" is true of both hosts:
// Bitbucket's is the repo in /projects/{p}/repos/{r}, GitLab's is the project
// at the end of a nested namespace.
func (r RepoRef) Slug() string {
	segs := r.Segments()
	if len(segs) == 0 {
		return ""
	}
	return segs[len(segs)-1]
}

// IsZero reports the absent ref, which has to stay distinguishable from a
// repository somebody named with an empty string in a config file.
func (r RepoRef) IsZero() bool { return r.raw == "" }

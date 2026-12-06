package cli

import (
	"bytes"
	"context"
	"errors"

	"github.com/bppdddqqqq/antler/internal/ci"
	"github.com/bppdddqqqq/antler/internal/tui"
	"github.com/bppdddqqqq/antler/pkg/config"
)

// tuiCISeams is what e's organisation hands antler tui's CI tab: the builds
// `antler ci builds` would read for every covered repo, with the cells it
// prints, and one build's `antler ci build` text. Both are that command's own
// code, so the tab can never become a second `antler ci`.
//
// It never refuses: a CI source that fails costs the CI tab and nothing
// else, and note says why for `?`. An organisation with no ci role, or no
// repository mapped to a job, has no tab and nothing to say about it -- that
// is a configuration with no CI here, not a fault.
//
// Deciding costs no request: the role, the repositories and the client are
// all configuration. Jenkins is shared company-wide, so the closures read
// exactly what `antler ci builds --commit` reads for the same repositories --
// one request a project -- and nothing more.
func (e *Env) tuiCISeams() (builds func(context.Context, int) ([]tui.CIBuild, error), build func(context.Context, ci.JobPath, int) (tui.CIBuildView, error), note string) {
	src, note := e.openTUICI()
	if src == nil {
		return nil, nil, note
	}
	builds, build = e.tuiCISeamsFrom(src)
	return builds, build, ""
}

// tuiCISource is an organisation's CI client, opened once for antler tui and
// shared by the CI tab and the Overview's CI widget, so the ci credential is
// read once per organisation however many readers it has. repos is the
// covered repositories, as ciCoveredRepos names them, and rb is c's
// ci.RepoBuilds, through which every reader finds a repository's builds.
type tuiCISource struct {
	c     ci.CI
	rb    ci.RepoBuilds
	repos []string
}

// tuiCINoRepoBuilds is the note for a CI source that cannot look builds up
// by repository at a bounded cost (ci.RepoBuilds): the tab is one request per
// project on Jenkins, and a source that could only answer per child job would
// multiply that.
const tuiCINoRepoBuilds = "a CI source that can list a project's builds in one request, and this one cannot"

// openTUICI is the opening half of tuiCISeams: (nil, "") for an organisation
// with no ci role or no repository joined to a job, and (nil, note) for a
// source that cannot be opened or cannot look builds up by repository.
// Deciding costs no request, and no credential is read for an organisation
// whose repositories the source joins to nothing (Env.ciJoin).
func (e *Env) openTUICI() (*tuiCISource, string) {
	if !e.fills(config.RoleCI) {
		return nil, ""
	}
	join, err := e.ciJoin()
	switch {
	case errors.Is(err, errNoRepoBuilds):
		return nil, tuiCINoRepoBuilds
	case err != nil:
		return nil, "the ci role's source cannot be opened: " + err.Error()
	}
	repos, err := e.ciCoveredRepos(join, flagLookup{})
	if err != nil {
		return nil, ""
	}
	var c ci.CI
	if e.tuiCI != nil {
		c, err = e.tuiCI(e.Cfg.Resolution.Org)
	} else {
		c, _, err = e.ciFor(config.RoleCI)
	}
	if err != nil {
		return nil, "the ci role's source cannot be opened: " + err.Error()
	}
	rb, ok := c.(ci.RepoBuilds)
	if !ok {
		return nil, tuiCINoRepoBuilds
	}
	return &tuiCISource{c: c, rb: rb, repos: repos}, ""
}

// tuiCISeamsFrom is the CI tab's two seams over an opened source.
func (e *Env) tuiCISeamsFrom(src *tuiCISource) (builds func(context.Context, int) ([]tui.CIBuild, error), build func(context.Context, ci.JobPath, int) (tui.CIBuildView, error)) {
	c, rb, repos := src.c, src.rb, src.repos
	builds = func(ctx context.Context, limit int) ([]tui.CIBuild, error) {
		if limit <= 0 {
			limit = ciBuildsLimit
		}
		bs, err := ciRecentBuilds(ctx, rb, repos, limit)
		if err != nil {
			return nil, err
		}
		out := make([]tui.CIBuild, len(bs))
		for i, b := range bs {
			status, _, commit, job := ciBuildCells(b)
			out[i] = tui.CIBuild{Build: b, Status: status, Commit: commit, Job: job}
		}
		return out, nil
	}
	build = func(ctx context.Context, p ci.JobPath, n int) (tui.CIBuildView, error) {
		d, err := ciBuildDetailFor(ctx, c, p, n)
		if err != nil {
			return tui.CIBuildView{}, err
		}
		var buf bytes.Buffer
		writeCIBuild(&buf, p, d)
		return tui.CIBuildView{Running: d.Build.Running, Text: buf.String()}, nil
	}
	return builds, build
}
